-- +goose Up

-- Grafana users can write any SQL and change any session setting, so the tenant must not
-- come from a setting. Every tenant gets a login of its own and policies read its name.
--
-- vitalsink_dashboard holds the rights all these logins share.
-- vitalsink_logins owns the two functions that manage the logins. It cannot log in, and
-- PostgreSQL lets a CREATEROLE role manage only the roles it created itself, so it has no
-- power over vitalsink_app, the operator or the owner.
-- +goose StatementBegin
DO $$
BEGIN
    PERFORM pg_advisory_xact_lock(hashtext('vitalsink roles'));
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'vitalsink_dashboard') THEN
        CREATE ROLE vitalsink_dashboard NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'vitalsink_logins') THEN
        CREATE ROLE vitalsink_logins NOLOGIN CREATEROLE;
        GRANT vitalsink_dashboard TO vitalsink_logins WITH ADMIN TRUE, INHERIT FALSE, SET FALSE;
    END IF;
    IF NOT pg_has_role(current_user, 'vitalsink_logins', 'SET') THEN
        GRANT vitalsink_logins TO CURRENT_USER WITH INHERIT FALSE, SET TRUE;
    END IF;
    -- Temporary tables would let a dashboard query fill the disk.
    EXECUTE format('REVOKE TEMPORARY ON DATABASE %I FROM PUBLIC', current_database());
END $$;
-- +goose StatementEnd

-- session_user is the name used to log in. SET ROLE does not change it, and only a
-- superuser can SET SESSION AUTHORIZATION.
CREATE FUNCTION dashboard_tenant() RETURNS uuid
    LANGUAGE sql STABLE PARALLEL SAFE
    RETURN CASE WHEN session_user ~ '^vitalsink_dash_[0-9a-f]{32}$'
        THEN substr(session_user, 16)::uuid END;

-- The policy comes with every protected table, also with partitions. What a dashboard can
-- read is decided by GRANT alone, so a new table needs one line:
--     GRANT SELECT ON <table> TO vitalsink_dashboard;
-- For a table with secrets, name the columns: GRANT SELECT (tenant_id, ...) ON ...
--
-- Column statistics describe the values of all tenants together. pg_stats hides them, but
-- the row estimates of EXPLAIN do not, so health values get none.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION protect(tbl regclass) RETURNS void
    LANGUAGE plpgsql AS $$
DECLARE col name;
BEGIN
    EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format('CREATE POLICY own ON %s TO vitalsink_app USING (tenant_id = public.current_tenant())', tbl);
    EXECUTE format('CREATE POLICY operator ON %s TO vitalsink_admin USING (true)', tbl);
    EXECUTE format('CREATE POLICY dashboard ON %s FOR SELECT TO vitalsink_dashboard USING (tenant_id = public.dashboard_tenant())', tbl);
    FOR col IN SELECT attname FROM pg_catalog.pg_attribute
        WHERE attrelid = tbl AND attnum > 0 AND NOT attisdropped AND attgenerated = ''
            AND (atttypid IN ('pg_catalog.float8'::regtype, 'pg_catalog.jsonb'::regtype) OR attname IN ('activity', 'stage')) LOOP
        EXECUTE format('ALTER TABLE %s ALTER COLUMN %I SET STATISTICS 0', tbl, col);
    END LOOP;
END $$;
-- +goose StatementEnd

-- The same for the tables that exist already, whichever migration made them.
-- +goose StatementBegin
DO $$
DECLARE
    tbl regclass;
    col name;
BEGIN
    FOR tbl IN SELECT polrelid FROM pg_policy
        WHERE polname = 'own' AND polrelid NOT IN ('tenant'::regclass, 'credential'::regclass, 'pairing_code'::regclass) LOOP
        EXECUTE format('CREATE POLICY dashboard ON %s FOR SELECT TO vitalsink_dashboard USING (tenant_id = dashboard_tenant())', tbl);
        FOR col IN SELECT attname FROM pg_attribute
            WHERE attrelid = tbl AND attnum > 0 AND NOT attisdropped AND attgenerated = ''
                AND (atttypid IN ('float8'::regtype, 'jsonb'::regtype) OR attname IN ('activity', 'stage')) LOOP
            EXECUTE format('ALTER TABLE ONLY %s ALTER COLUMN %I SET STATISTICS 0', tbl, col);
            -- ANALYZE would skip the column from now on and keep the old figures.
            PERFORM pg_clear_attribute_stats('public', relname::text, col::text, inherited)
                FROM pg_class, unnest(ARRAY[true, false]) inherited WHERE oid = tbl;
        END LOOP;
    END LOOP;
END $$;
-- +goose StatementEnd
CREATE POLICY dashboard ON tenant FOR SELECT TO vitalsink_dashboard USING (id = dashboard_tenant());

-- The name a person sees. All parts are in it, so that two sources never look the same.
CREATE FUNCTION source_label(provider text, device text, app text) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    RETURN CASE
        WHEN device <> '' AND app <> '' THEN device || ' (' || provider || ', ' || app || ')'
        WHEN device <> '' THEN device || ' (' || provider || ')'
        WHEN app <> '' THEN provider || ' (' || app || ')'
        ELSE provider END;

-- The number keeps the color of a source the same in every chart, and is easy to talk about.
CREATE VIEW chart_source WITH (security_invoker = true) AS
SELECT tenant_id, id AS source_id, source_label(provider, device, app) AS name,
    row_number() OVER (PARTITION BY tenant_id ORDER BY id) || '. ' || source_label(provider, device, app) AS source
FROM source;

-- What the charts read. Every value appears twice: under its source, and under source 0,
-- "Best source", if the combined views chose it. So a chart filters by source_id and needs
-- no second query for the comparison. at is the start of the local day.
CREATE VIEW chart_day WITH (security_invoker = true) AS
SELECT c.tenant_id, c.metric, c.unit, c.day, c.day::timestamp AT TIME ZONE t.time_zone AS at,
    0::bigint AS source_id, 'Best source' AS source,
    coalesce(c.avg, c.sum) AS value, c.min, c.max
FROM combined_day c JOIN tenant t ON t.id = c.tenant_id
UNION ALL
SELECT s.tenant_id, m.name, m.unit, s.day, s.day::timestamp AT TIME ZONE t.time_zone,
    s.source_id, o.source,
    CASE m.kind WHEN 'total' THEN s.sum ELSE s.avg END, s.min, s.max
FROM summary s
JOIN metric m ON m.id = s.metric_id
JOIN tenant t ON t.id = s.tenant_id
JOIN chart_source o ON o.tenant_id = s.tenant_id AND o.source_id = s.source_id
WHERE s.hour_at IS NULL;

CREATE VIEW chart_hour WITH (security_invoker = true) AS
SELECT tenant_id, metric, unit, hour_at AS at, 0::bigint AS source_id, 'Best source' AS source,
    avg AS value, min, max
FROM combined_hour
UNION ALL
SELECT s.tenant_id, m.name, m.unit, s.hour_at, s.source_id, o.source,
    s.avg, s.min, s.max
FROM summary s
JOIN metric m ON m.id = s.metric_id
JOIN chart_source o ON o.tenant_id = s.tenant_id AND o.source_id = s.source_id
WHERE s.hour_at IS NOT NULL AND m.kind = 'sample';

-- Sleep and workouts, with the day they count for in the summaries.
CREATE VIEW chart_session WITH (security_invoker = true) AS
SELECT s.tenant_id, s.id, s.kind, s.activity, s.start_at, s.end_at, d.day,
    d.day::timestamp AT TIME ZONE t.time_zone AS at, c.source_id, c.source,
    o.name AS recorded_by, s.details
FROM session s
JOIN tenant t ON t.id = s.tenant_id
JOIN chart_source o ON o.tenant_id = s.tenant_id AND o.source_id = s.source_id
CROSS JOIN LATERAL (
    SELECT local_day(CASE s.kind WHEN 'sleep' THEN s.end_at ELSE s.start_at END, s.offset_minutes, t.time_zone) AS day) d
CROSS JOIN LATERAL (
    SELECT s.source_id, o.source
    UNION ALL
    SELECT 0, 'Best source' WHERE s.source_id = (SELECT b.source_id FROM combined_day b
        WHERE b.tenant_id = s.tenant_id AND b.metric = s.kind || '_duration' AND b.day = d.day)) c
WHERE s.deleted_at IS NULL;

-- Hours per stage and night. Some sources only give totals, in details, see docs/data-model.md.
-- Stages with times count first. What is asleep without a stage is shown as such.
CREATE VIEW chart_sleep_stage WITH (security_invoker = true) AS
SELECT s.tenant_id, s.id, s.day, s.at, s.source_id, s.source, g.stage, g.seconds / 3600 AS hours
FROM chart_session s
CROSS JOIN LATERAL (
    SELECT coalesce(sum(seconds) FILTER (WHERE stage = 'deep'), 0), coalesce(sum(seconds) FILTER (WHERE stage = 'light'), 0),
        coalesce(sum(seconds) FILTER (WHERE stage = 'rem'), 0), sum(seconds) FILTER (WHERE stage = 'sleeping'),
        coalesce(sum(seconds) FILTER (WHERE stage IN ('awake', 'awake_in_bed', 'out_of_bed')), 0), count(*) = 0
    FROM (
        SELECT stage, extract(epoch FROM end_at - start_at)::float8 AS seconds FROM session_stage
        WHERE tenant_id = s.tenant_id AND session_id = s.id AND deleted_at IS NULL AND stage NOT IN ('in_bed', 'unknown')) x
) timed (deep, light, rem, other, awake, none)
CROSS JOIN LATERAL (
    SELECT coalesce(max(v) FILTER (WHERE key = 'deep_s'), 0), coalesce(max(v) FILTER (WHERE key = 'light_s'), 0),
        coalesce(max(v) FILTER (WHERE key = 'rem_s'), 0), coalesce(max(v) FILTER (WHERE key = 'asleep_s'), 0),
        coalesce(max(v) FILTER (WHERE key = 'awake_s'), 0)
    FROM (
        SELECT key, CASE WHEN jsonb_typeof(value) = 'number' THEN greatest(0, value::float8) END AS v
        FROM jsonb_each(CASE WHEN timed.none AND jsonb_typeof(s.details -> 'totals') = 'object' THEN s.details -> 'totals' ELSE '{}' END)) x
) total (deep, light, rem, asleep, awake)
CROSS JOIN LATERAL (VALUES
    ('Deep', timed.deep + total.deep), ('Light', timed.light + total.light), ('REM', timed.rem + total.rem),
    ('Stage unknown', coalesce(timed.other, total.asleep - total.deep - total.light - total.rem)),
    ('Time awake', timed.awake + total.awake)) g (stage, seconds)
WHERE s.kind = 'sleep' AND g.seconds > 0;

-- When each source last had data. A scale used once a week is not late after three days,
-- so the limit follows the usual gap. After 60 days a source counts as no longer used.
CREATE VIEW source_state WITH (security_invoker = true) AS
SELECT o.tenant_id, o.source_id, o.name AS source,
    x.last_day, x.days_ago,
    CASE WHEN x.last_day IS NULL THEN 'no data yet'
        WHEN x.days_ago > 60 THEN 'not used'
        WHEN x.days_ago > greatest(2, 2 * x.usual_gap) THEN 'late'
        ELSE 'ok' END AS state
FROM chart_source o
JOIN tenant t ON t.id = o.tenant_id
CROSS JOIN LATERAL (
    SELECT max(day) AS last_day, (now() AT TIME ZONE t.time_zone)::date - max(day) AS days_ago,
        (max(day) - min(day))::float8 / nullif(count(DISTINCT day) - 1, 0) AS usual_gap
    FROM (
        SELECT s.day, max(s.day) OVER () AS newest FROM summary s
        WHERE s.tenant_id = o.tenant_id AND s.source_id = o.source_id AND s.hour_at IS NULL
    ) d
    WHERE day > newest - 60) x;

-- Everything that needs a person, one row each. No row means all is well.
-- The last part is skipped until the table exists and is granted.
-- +goose StatementBegin
CREATE FUNCTION dashboard_problems() RETURNS TABLE (problem text, what_to_do text, since timestamptz)
    LANGUAGE plpgsql STABLE SET search_path = public, pg_temp AS $$
BEGIN
    RETURN QUERY SELECT 'No new data from ' || s.source,
            'Open the app that sends it and check its connection', (s.last_day + 1)::timestamp AT TIME ZONE t.time_zone
        FROM source_state s JOIN tenant t ON t.id = s.tenant_id WHERE s.state = 'late' ORDER BY s.last_day;
    RETURN QUERY SELECT format('Messages from %s that could not be read: %s', r.adapter, count(*)),
            'Nothing is lost. After an update, the operator can run: replay', min(r.received_at)
        FROM raw_message r WHERE r.status = 'failed' GROUP BY r.adapter;
    RETURN QUERY SELECT format('Messages from %s that are waiting: %s', r.adapter, count(*)),
            'If this stays for an hour, the operator should check the service', min(r.received_at)
        FROM raw_message r WHERE r.status = 'stored' AND r.received_at < now() - interval '20 minutes' GROUP BY r.adapter;
    RETURN QUERY SELECT format('The job "%s" fails', j.name),
            'The operator finds the reason in the log of the service', j.last_error_at
        FROM job_state j WHERE j.last_error_at > coalesce(j.last_success_at, '-infinity') ORDER BY j.name;
    RETURN QUERY SELECT CASE WHEN g.key_expires_at <= now() THEN 'The Garmin key has expired'
                WHEN g.paused THEN 'Garmin does not accept the key any more'
                ELSE 'The Garmin key expires on ' || to_char(g.key_expires_at, 'FMDD FMMonth YYYY') END,
            'Create a new key at Garmin and give it to the operator',
            CASE WHEN g.paused THEN coalesce(g.last_error_at, g.key_expires_at) ELSE g.key_expires_at END
        FROM garmin_account g WHERE g.paused OR g.key_expires_at < now() + interval '14 days';
    -- It runs every hour, and a single failure heals by itself.
    RETURN QUERY SELECT 'Garmin data could not be fetched for some hours', 'Wait a day. If it stays, the operator finds the reason with: status', g.last_success_at
        FROM garmin_account g WHERE NOT g.paused AND g.last_error_at > coalesce(g.last_success_at, '-infinity')
            AND coalesce(g.last_success_at, '-infinity') < now() - interval '6 hours';
    IF has_any_column_privilege(to_regclass('backup_state'), 'SELECT') THEN
        RETURN QUERY SELECT CASE WHEN max(b.last_success_at) IS NULL THEN 'There is no backup yet'
                    ELSE 'The last backup is older than 48 hours' END,
                'The operator should check the backup', max(b.last_success_at)
            FROM backup_state b HAVING coalesce(max(b.last_success_at), '-infinity') < now() - interval '48 hours';
    END IF;
END $$;
-- +goose StatementEnd

GRANT USAGE ON SCHEMA public TO vitalsink_dashboard;
GRANT SELECT (id, name, time_zone) ON tenant TO vitalsink_dashboard;
GRANT SELECT ON metric, source, source_priority, reading, session, session_stage, summary,
    insight, dirty_period, job_state, garmin_account TO vitalsink_dashboard;
-- Only what the sync page counts. The original itself stays out of reach.
GRANT SELECT (tenant_id, received_at, adapter, status, rejected, expired) ON raw_message TO vitalsink_dashboard;
GRANT SELECT ON combined_day, combined_hour, chart_day, chart_hour, chart_session,
    chart_sleep_stage, chart_source, source_state TO vitalsink_dashboard;

-- The operator role may run these two things and cannot create other roles. The caller
-- chooses neither the name nor the rights of a login, only the tenant and the password.
GRANT USAGE ON SCHEMA public TO vitalsink_logins;
GRANT SELECT (id) ON tenant TO vitalsink_logins;
CREATE POLICY logins ON tenant FOR SELECT TO vitalsink_logins USING (true);

-- Creates or repairs the login of a tenant and returns its name. It takes a SCRAM verifier,
-- so the password itself never reaches the database or its log.
-- +goose StatementBegin
CREATE FUNCTION set_dashboard_login(p_tenant uuid, p_verifier text) RETURNS text
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    login text := 'vitalsink_dash_' || replace(p_tenant::text, '-', '');
BEGIN
    IF NOT EXISTS (SELECT FROM public.tenant WHERE id = p_tenant)
        OR (p_verifier ~ '^SCRAM-SHA-256\$[0-9]+:[A-Za-z0-9+/=]+\$[A-Za-z0-9+/=]+:[A-Za-z0-9+/=]+$') IS NOT TRUE THEN
        RAISE EXCEPTION 'unknown tenant or invalid verifier' USING ERRCODE = '22023';
    END IF;
    -- Two calls at once would both create it.
    PERFORM pg_advisory_xact_lock(hashtext('vitalsink dashboard logins'));
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = login) THEN
        EXECUTE format('CREATE ROLE %I', login);
    END IF;
    EXECUTE format('ALTER ROLE %I LOGIN CONNECTION LIMIT 10 VALID UNTIL ''infinity'' PASSWORD %L', login, p_verifier);
    EXECUTE format('GRANT vitalsink_dashboard TO %I WITH INHERIT TRUE, SET FALSE', login);
    -- The login can change these itself, so they only stop accidents.
    EXECUTE format('ALTER ROLE %I RESET ALL', login);
    EXECUTE format('ALTER ROLE %I SET statement_timeout = ''30s''', login);
    EXECUTE format('ALTER ROLE %I SET idle_in_transaction_session_timeout = ''30s''', login);
    EXECUTE format('ALTER ROLE %I SET default_transaction_read_only = on', login);
    RETURN login;
END $$;
-- +goose StatementEnd

-- In the same transaction as the tenant, so no login is ever left over.
-- +goose StatementBegin
CREATE FUNCTION drop_dashboard_login() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    login text := 'vitalsink_dash_' || replace(OLD.id::text, '-', '');
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = login) THEN
        -- A large object made in a hand-written query would block DROP ROLE.
        EXECUTE format('GRANT %I TO CURRENT_USER WITH INHERIT TRUE, SET FALSE', login);
        EXECUTE format('DROP OWNED BY %I', login);
        EXECUTE format('DROP ROLE %I', login);
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION set_dashboard_login(uuid, text), drop_dashboard_login() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION set_dashboard_login(uuid, text) TO vitalsink_admin;
CREATE TRIGGER drop_dashboard_login AFTER DELETE ON tenant FOR EACH ROW EXECUTE FUNCTION drop_dashboard_login();
GRANT CREATE ON SCHEMA public TO vitalsink_logins;
ALTER FUNCTION set_dashboard_login(uuid, text) OWNER TO vitalsink_logins;
ALTER FUNCTION drop_dashboard_login() OWNER TO vitalsink_logins;
REVOKE CREATE ON SCHEMA public FROM vitalsink_logins;
