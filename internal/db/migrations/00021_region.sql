-- +goose Up

-- How a person wants to read dates, times and values. No row means the defaults. Nothing that
-- is stored depends on it. The time zone is not here, because it decides what a day is.
CREATE TABLE region_setting (
    tenant_id  uuid PRIMARY KEY REFERENCES tenant ON DELETE CASCADE,
    date_style text NOT NULL DEFAULT 'words' CHECK (date_style IN ('words', 'dots', 'slashes', 'iso')),
    clock      smallint NOT NULL DEFAULT 24 CHECK (clock IN (12, 24)),
    week_start smallint NOT NULL DEFAULT 1 CHECK (week_start IN (0, 1)), -- 0 is Sunday
    units      text NOT NULL DEFAULT 'metric' CHECK (units IN ('metric', 'us'))
);
SELECT protect('region_setting');
GRANT SELECT, INSERT, UPDATE ON region_setting TO vitalsink_app;
GRANT SELECT ON region_setting TO vitalsink_identity;
CREATE POLICY identity ON region_setting FOR SELECT TO vitalsink_identity USING (true);

-- Every page needs the settings, so they come with the session.
DROP FUNCTION web_visitor(bytea);
-- +goose StatementBegin
CREATE FUNCTION web_visitor(p_session bytea)
    RETURNS TABLE (person_id uuid, person_name text, person_time_zone text, person_admin boolean,
        person_date_style text, person_clock smallint, person_week_start smallint, person_units text)
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT t.id, t.name, t.time_zone, coalesce(l.admin, false),
        coalesce(r.date_style, 'words'), coalesce(r.clock, 24::smallint), coalesce(r.week_start, 1::smallint), coalesce(r.units, 'metric')
    FROM public.web_session s JOIN public.tenant t ON t.id = s.tenant_id
    LEFT JOIN public.web_login l ON l.tenant_id = t.id
    LEFT JOIN public.region_setting r ON r.tenant_id = t.id
    WHERE s.token_hash = p_session AND s.expires_at > now()
$$;
-- +goose StatementEnd

-- A day is also closed when a new time zone would mix it with a day whose readings were
-- deleted. Then its own readings still exist.
ALTER TABLE expired_day ADD COLUMN has_readings boolean NOT NULL DEFAULT false;

-- Days in a new time zone that reach into a day whose readings were deleted, although they
-- have readings themselves. Calculated from what is left, their figures would be too low.
-- Readings with their own local time stay on their day in any zone, so they do not count.
-- Days closed by an earlier change are not looked at, or each change would close one more.
-- +goose StatementBegin
CREATE FUNCTION split_days(p_zone text) RETURNS TABLE (source_id bigint, metric_id smallint, day date)
    LANGUAGE sql STABLE SET search_path = pg_catalog, pg_temp
AS $$
    SELECT DISTINCT e.source_id, e.metric_id, d.day
    FROM public.expired_day e JOIN public.tenant t ON t.id = e.tenant_id
    CROSS JOIN LATERAL (SELECT e.day + n AS day FROM generate_series(-2, 2) n WHERE n <> 0) d
    WHERE e.tenant_id = public.current_tenant() AND NOT e.has_readings
        AND d.day::timestamp AT TIME ZONE p_zone < (e.day + 1)::timestamp AT TIME ZONE t.time_zone
        AND (d.day + 1)::timestamp AT TIME ZONE p_zone > e.day::timestamp AT TIME ZONE t.time_zone
        AND NOT EXISTS (SELECT FROM public.expired_day x
            WHERE x.tenant_id = e.tenant_id AND x.source_id = e.source_id AND x.metric_id = e.metric_id AND x.day = d.day)
        AND EXISTS (SELECT FROM public.reading r
            WHERE r.tenant_id = e.tenant_id AND r.source_id = e.source_id AND r.metric_id = e.metric_id
                AND r.offset_minutes IS NULL AND r.deleted_at IS NULL
                AND r.start_at >= d.day::timestamp AT TIME ZONE p_zone AND r.start_at < (d.day + 1)::timestamp AT TIME ZONE p_zone)
$$;

-- Prepares the summaries of the current tenant for a new time zone, before it is stored.
-- Split days keep the figures they have. All others are marked and calculated again.
CREATE FUNCTION prepare_time_zone(p_zone text) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    tenant uuid := public.current_tenant();
BEGIN
    -- The figures of a marked day are old, and this would make them final.
    IF EXISTS (SELECT FROM public.split_days(p_zone) d JOIN public.dirty_period p
        ON p.tenant_id = tenant AND p.source_id = d.source_id AND p.metric_id = d.metric_id AND p.day = d.day) THEN
        RAISE EXCEPTION 'summaries are not up to date' USING ERRCODE = '55000';
    END IF;
    WITH closed AS (
        INSERT INTO public.expired_day (tenant_id, source_id, metric_id, day, has_readings)
        SELECT tenant, d.source_id, d.metric_id, d.day, true FROM public.split_days(p_zone) d
        RETURNING source_id, metric_id, day)
    UPDATE public.summary s SET frozen = true FROM closed c
    WHERE s.tenant_id = tenant AND s.source_id = c.source_id AND s.metric_id = c.metric_id AND s.day = c.day;
    -- A reading moves by up to 26 hours, so by two days at most. Looking at the days that are
    -- known is much faster than reading everything that was ever stored.
    INSERT INTO public.dirty_period (tenant_id, source_id, metric_id, day)
    SELECT DISTINCT tenant, x.source_id, x.metric_id, x.day + n
    FROM (SELECT s.source_id, s.metric_id, s.day FROM public.summary s WHERE s.tenant_id = tenant AND NOT s.frozen
        UNION SELECT p.source_id, p.metric_id, p.day FROM public.dirty_period p WHERE p.tenant_id = tenant) x,
        generate_series(-2, 2) n
    ON CONFLICT DO NOTHING;
END $$;

-- The service has no right to change the zone alone, because the summaries would be wrong and
-- days next to deleted readings lost. Returns false without a session.
CREATE FUNCTION web_set_time_zone(p_session bytea, p_zone text) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    person uuid;
BEGIN
    SELECT person_id INTO person FROM public.web_visitor(p_session);
    IF NOT FOUND THEN
        RETURN false;
    END IF;
    IF person IS DISTINCT FROM public.current_tenant() THEN
        RAISE EXCEPTION 'not the tenant of this session' USING ERRCODE = '42501';
    END IF;
    -- As in expire_readings: nothing is stored, calculated or deleted meanwhile.
    PERFORM pg_advisory_xact_lock(hashtextextended('vitalsink ingest ' || person, 0));
    PERFORM pg_advisory_xact_lock(hashtextextended('vitalsink summary ' || person, 0));
    IF p_zone = (SELECT time_zone FROM public.tenant WHERE id = person) THEN
        RETURN true;
    END IF;
    PERFORM public.prepare_time_zone(p_zone);
    UPDATE public.tenant SET time_zone = p_zone WHERE id = person;
    RETURN true;
END $$;
-- +goose StatementEnd

GRANT UPDATE (time_zone) ON tenant TO vitalsink_identity;
CREATE POLICY zone ON tenant FOR UPDATE TO vitalsink_identity USING (true);

REVOKE ALL ON FUNCTION web_visitor(bytea), split_days(text), prepare_time_zone(text), web_set_time_zone(bytea, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION web_visitor(bytea), split_days(text), web_set_time_zone(bytea, text) TO vitalsink_app;
GRANT EXECUTE ON FUNCTION split_days(text) TO vitalsink_retention;
GRANT EXECUTE ON FUNCTION prepare_time_zone(text) TO vitalsink_identity;
GRANT CREATE ON SCHEMA public TO vitalsink_identity, vitalsink_retention;
ALTER FUNCTION web_visitor(bytea) OWNER TO vitalsink_identity;
ALTER FUNCTION web_set_time_zone(bytea, text) OWNER TO vitalsink_identity;
ALTER FUNCTION prepare_time_zone(text) OWNER TO vitalsink_retention;
REVOKE CREATE ON SCHEMA public FROM vitalsink_identity, vitalsink_retention;
