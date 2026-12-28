-- +goose Up

-- One login per person for the web app. The name is the tenant name.
CREATE TABLE web_login (
    tenant_id  uuid PRIMARY KEY REFERENCES tenant ON DELETE CASCADE,
    password   text, -- a salted slow hash. NULL: only single sign-on works
    admin      boolean NOT NULL DEFAULT false,
    changed_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE web_session (
    tenant_id  uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    token_hash bytea PRIMARY KEY CHECK (length(token_hash) = 32),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);
CREATE INDEX ON web_session (tenant_id);

SELECT protect(t) FROM unnest(ARRAY['web_login', 'web_session']::regclass[]) t;

GRANT SELECT, UPDATE (password, changed_at) ON web_login TO vitalsink_app;
GRANT SELECT, INSERT, DELETE ON web_session TO vitalsink_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON web_login TO vitalsink_admin;
GRANT SELECT, DELETE ON web_session TO vitalsink_admin;

-- People change their own settings in the web app. The policy "own" limits each statement to
-- the tenant of the session, like all other work of the service.
GRANT INSERT, DELETE ON pairing_code TO vitalsink_app;
GRANT INSERT, UPDATE, DELETE ON metric_setting, source_priority, insight_setting TO vitalsink_app;
GRANT INSERT, UPDATE (key_expires_at), DELETE ON garmin_account TO vitalsink_app;
GRANT INSERT, UPDATE ON garmin_key TO vitalsink_app;

-- What has to work before the tenant is known, or for more than one tenant. As in 00003,
-- the functions run as a role that can touch only the columns granted here.
GRANT SELECT, INSERT, UPDATE ON web_login TO vitalsink_identity;
GRANT SELECT, DELETE ON web_session TO vitalsink_identity;
GRANT UPDATE (revoked_at) ON credential TO vitalsink_identity;
GRANT INSERT, UPDATE, DELETE, SELECT ON retention TO vitalsink_identity;
CREATE POLICY web ON retention TO vitalsink_identity USING (true);
GRANT SELECT (id, name, time_zone, created_at), INSERT (name, time_zone) ON tenant TO vitalsink_identity;
CREATE POLICY identity ON web_login TO vitalsink_identity USING (true);
CREATE POLICY identity ON web_session TO vitalsink_identity USING (true);
CREATE POLICY people ON tenant FOR INSERT TO vitalsink_identity WITH CHECK (true);

-- The service compares the password itself, because PostgreSQL has no slow hash built in.
-- +goose StatementBegin
CREATE FUNCTION web_password(p_name text) RETURNS TABLE (person_id uuid, person_password text)
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT t.id, l.password FROM public.tenant t JOIN public.web_login l ON l.tenant_id = t.id
    WHERE t.name = p_name AND l.password IS NOT NULL
$$;

-- Returns no row for a session that is unknown or has ended.
CREATE FUNCTION web_visitor(p_session bytea)
    RETURNS TABLE (person_id uuid, person_name text, person_time_zone text, person_admin boolean)
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT t.id, t.name, t.time_zone, coalesce(l.admin, false)
    FROM public.web_session s JOIN public.tenant t ON t.id = s.tenant_id
    LEFT JOIN public.web_login l ON l.tenant_id = t.id
    WHERE s.token_hash = p_session AND s.expires_at > now()
$$;

-- Bringing back a lost device and starting to delete data must not be possible by a mistake
-- in other parts of the service. So it has no right to change either table, and these two
-- need the session of the person.
CREATE FUNCTION web_revoke_device(p_session bytea, p_device text) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    UPDATE public.credential c SET revoked_at = coalesce(c.revoked_at, now())
    FROM public.web_visitor(p_session) v WHERE c.tenant_id = v.person_id AND c.id::text = lower(p_device);
    RETURN FOUND;
END $$;

-- NULL means forever. Returns false without a session.
CREATE FUNCTION web_set_retention(p_session bytea, p_original_days integer, p_reading_days integer) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    person uuid;
BEGIN
    SELECT person_id INTO person FROM public.web_visitor(p_session);
    IF NOT FOUND THEN
        RETURN false;
    END IF;
    -- The functions that delete hold this lock and read the policy after taking it.
    PERFORM pg_advisory_xact_lock(hashtextextended('vitalsink ingest ' || person, 0));
    IF p_original_days IS NULL AND p_reading_days IS NULL THEN
        DELETE FROM public.retention WHERE tenant_id = person;
    ELSE
        INSERT INTO public.retention (tenant_id, original_days, reading_days) VALUES (person, p_original_days, p_reading_days)
            ON CONFLICT (tenant_id) DO UPDATE SET original_days = excluded.original_days, reading_days = excluded.reading_days;
    END IF;
    RETURN true;
END $$;

-- The functions below check the administrator themselves, so that a mistake in a page cannot
-- open them to everybody.
CREATE FUNCTION web_require_admin(p_session bytea) RETURNS void
    LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF NOT EXISTS (SELECT FROM public.web_visitor(p_session) WHERE person_admin) THEN
        RAISE EXCEPTION 'not an administrator' USING ERRCODE = '42501';
    END IF;
END $$;

CREATE FUNCTION web_people(p_session bytea)
    RETURNS TABLE (person_name text, person_time_zone text, person_admin boolean, person_password boolean, person_since timestamptz)
    LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    PERFORM public.web_require_admin(p_session);
    RETURN QUERY SELECT t.name, t.time_zone, coalesce(l.admin, false), l.password IS NOT NULL, t.created_at
        FROM public.tenant t LEFT JOIN public.web_login l ON l.tenant_id = t.id ORDER BY t.name;
END $$;

CREATE FUNCTION web_add_person(p_session bytea, p_name text, p_time_zone text, p_password text) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    PERFORM public.web_require_admin(p_session);
    WITH t AS (INSERT INTO public.tenant (name, time_zone) VALUES (p_name, p_time_zone) RETURNING id)
    INSERT INTO public.web_login (tenant_id, password) SELECT id, p_password FROM t;
END $$;

-- Ends all sessions of that person. Returns false if there is no such person.
CREATE FUNCTION web_set_password(p_session bytea, p_name text, p_password text) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    person uuid;
BEGIN
    PERFORM public.web_require_admin(p_session);
    SELECT id INTO person FROM public.tenant WHERE name = p_name;
    IF NOT FOUND THEN
        RETURN false;
    END IF;
    INSERT INTO public.web_login (tenant_id, password) VALUES (person, p_password)
        ON CONFLICT (tenant_id) DO UPDATE SET password = p_password, changed_at = now();
    DELETE FROM public.web_session WHERE tenant_id = person;
    RETURN true;
END $$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION web_password(text), web_visitor(bytea), web_require_admin(bytea), web_people(bytea),
    web_revoke_device(bytea, text), web_set_retention(bytea, integer, integer),
    web_add_person(bytea, text, text, text), web_set_password(bytea, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION web_password(text), web_visitor(bytea), web_people(bytea),
    web_revoke_device(bytea, text), web_set_retention(bytea, integer, integer),
    web_add_person(bytea, text, text, text), web_set_password(bytea, text, text) TO vitalsink_app;
GRANT CREATE ON SCHEMA public TO vitalsink_identity;
ALTER FUNCTION web_password(text) OWNER TO vitalsink_identity;
ALTER FUNCTION web_visitor(bytea) OWNER TO vitalsink_identity;
ALTER FUNCTION web_revoke_device(bytea, text) OWNER TO vitalsink_identity;
ALTER FUNCTION web_set_retention(bytea, integer, integer) OWNER TO vitalsink_identity;
ALTER FUNCTION web_require_admin(bytea) OWNER TO vitalsink_identity;
ALTER FUNCTION web_people(bytea) OWNER TO vitalsink_identity;
ALTER FUNCTION web_add_person(bytea, text, text, text) OWNER TO vitalsink_identity;
ALTER FUNCTION web_set_password(bytea, text, text) OWNER TO vitalsink_identity;
REVOKE CREATE ON SCHEMA public FROM vitalsink_identity;
