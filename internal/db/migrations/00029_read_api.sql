-- +goose Up

-- Tokens for programs that read a person's data. Device tokens stay in credential, so an
-- upload address never accepts one of these, and the read addresses accept nothing else.
CREATE TABLE app_token (
    tenant_id    uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    id           uuid NOT NULL DEFAULT uuidv7(),
    name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    scope        text NOT NULL DEFAULT 'read' CHECK (scope = 'read'),
    token_hash   bytea NOT NULL UNIQUE CHECK (length(token_hash) = 32),
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz,
    expires_at   timestamptz,
    revoked_at   timestamptz,
    PRIMARY KEY (tenant_id, id)
);

-- When the combined view of a metric and local day last changed, as the id of the
-- transaction that changed it. A reader keeps the snapshot of its last pull and next asks
-- for the days whose transaction that snapshot did not see, so it misses none.
CREATE TABLE changed_day (
    tenant_id   uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    metric_id   smallint NOT NULL REFERENCES metric,
    day         date NOT NULL,
    changed_xid xid8 NOT NULL DEFAULT pg_current_xact_id(),
    PRIMARY KEY (tenant_id, metric_id, day)
);

SELECT protect(t) FROM unnest(ARRAY['app_token', 'changed_day']::regclass[]) t;

-- The person creates tokens in the web app. Changing one is left to the functions below.
GRANT SELECT, INSERT (tenant_id, name, scope, token_hash, expires_at) ON app_token TO vitalsink_app;
GRANT SELECT ON app_token TO vitalsink_admin;
-- The summary job and a new order of sources write it, the latter also from the command.
GRANT SELECT, INSERT, UPDATE (changed_xid) ON changed_day TO vitalsink_app, vitalsink_admin;

GRANT SELECT, UPDATE (last_used_at, revoked_at) ON app_token TO vitalsink_identity;
CREATE POLICY identity ON app_token TO vitalsink_identity USING (true);

-- Returns no row for a token that is unknown, ended or revoked. The last use is written at
-- most once a minute, because a long pull asks many times.
-- +goose StatementBegin
CREATE FUNCTION authenticate_app(p_token_hash bytea) RETURNS TABLE (app_id uuid, app_tenant_id uuid)
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    RETURN QUERY
        UPDATE public.app_token a SET last_used_at = now()
        WHERE a.token_hash = p_token_hash AND a.revoked_at IS NULL AND (a.expires_at IS NULL OR a.expires_at > now())
            AND (a.last_used_at IS NULL OR a.last_used_at < now() - interval '1 minute')
        RETURNING a.id, a.tenant_id;
    IF NOT FOUND THEN
        RETURN QUERY
            SELECT a.id, a.tenant_id FROM public.app_token a
            WHERE a.token_hash = p_token_hash AND a.revoked_at IS NULL AND (a.expires_at IS NULL OR a.expires_at > now());
    END IF;
END $$;

-- As web_revoke_device: the service cannot bring a revoked token back, so it has no right
-- to change the table, and this needs the session of the person.
CREATE FUNCTION web_revoke_app(p_session bytea, p_app text) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    UPDATE public.app_token a SET revoked_at = coalesce(a.revoked_at, now())
    FROM public.web_visitor(p_session) v WHERE a.tenant_id = v.person_id AND a.id::text = lower(p_app);
    RETURN FOUND;
END $$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION authenticate_app(bytea), web_revoke_app(bytea, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION authenticate_app(bytea), web_revoke_app(bytea, text) TO vitalsink_app;
GRANT CREATE ON SCHEMA public TO vitalsink_identity;
ALTER FUNCTION authenticate_app(bytea) OWNER TO vitalsink_identity;
ALTER FUNCTION web_revoke_app(bytea, text) OWNER TO vitalsink_identity;
REVOKE CREATE ON SCHEMA public FROM vitalsink_identity;
