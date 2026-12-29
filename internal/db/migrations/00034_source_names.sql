-- +goose Up

-- The dashboards call a source what the web app calls it: "Samsung Health, My phone" instead
-- of "health-connect (com.sec.android.app.shealth)". The app has the same names in Go, and
-- TestDashboardsUseTheSameNames in internal/web compares the two.

CREATE FUNCTION adapter_label(adapter text) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    RETURN CASE adapter
        WHEN 'healthlog-sync' THEN 'Android phone'
        WHEN 'health-bridge' THEN 'iPhone'
        WHEN 'garmin' THEN 'Garmin Connect'
        WHEN 'generic' THEN 'Script or tool'
        WHEN 'google-takeout' THEN 'Google Takeout file'
        WHEN 'samsung-export' THEN 'Samsung Health file'
        WHEN 'apple-export' THEN 'Apple Health file'
        WHEN 'xiaomi-export' THEN 'Xiaomi Mi Fitness file'
        WHEN 'zepp-export' THEN 'Zepp Life file'
        ELSE adapter END;

-- The adapter that brought the data of a provider.
CREATE FUNCTION provider_adapter(provider text) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    RETURN CASE provider
        WHEN 'health-connect' THEN 'healthlog-sync'
        WHEN 'apple_health' THEN 'health-bridge'
        WHEN 'google_takeout' THEN 'google-takeout'
        WHEN 'samsung_health' THEN 'samsung-export'
        WHEN 'apple_health_export' THEN 'apple-export'
        WHEN 'mi_fitness' THEN 'xiaomi-export'
        WHEN 'zepp_life' THEN 'zepp-export'
        ELSE provider END;

-- Health Connect names an app by its package.
CREATE FUNCTION app_label(app text) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    RETURN CASE app
        WHEN 'com.sec.android.app.shealth' THEN 'Samsung Health'
        WHEN 'com.google.android.apps.fitness' THEN 'Google Fit'
        WHEN 'com.fitbit.FitbitMobile' THEN 'Fitbit'
        WHEN 'com.garmin.android.apps.connectmobile' THEN 'Garmin Connect'
        WHEN 'com.xiaomi.wearable' THEN 'Mi Fitness'
        WHEN 'com.xiaomi.hm.health' THEN 'Zepp Life'
        WHEN 'com.strava' THEN 'Strava'
        WHEN 'com.withings.wiscale2' THEN 'Withings'
        ELSE app END;

-- phone is what the person called their phone, or empty. The parts come from uploads, so
-- invisible characters are taken out.
CREATE FUNCTION source_label(provider text, device text, app text, phone text) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    RETURN (SELECT regexp_replace(string_agg(part, ', ' ORDER BY n), U&'[[:cntrl:]\00A0\00AD\200B-\200F\2028-\202F\2060-\206F\FEFF]', '', 'g')
        FROM (SELECT n, part, lag(part) OVER (ORDER BY n) AS before
            FROM (VALUES (1, device), (2, app_label(app)), (3, CASE
                WHEN provider = 'garmin' THEN 'Garmin'
                WHEN provider = 'generic' AND device <> '' THEN ''
                ELSE coalesce(nullif(phone, ''), adapter_label(provider_adapter(provider))) END)) v (n, part)
            WHERE part <> '') x
        WHERE part IS DISTINCT FROM before);

-- The number stays in front, because the colors of the charts depend on it. A person has one
-- phone per adapter. After a new one, the name is of the one that sent last.
CREATE OR REPLACE VIEW chart_source WITH (security_invoker = true) AS
SELECT s.tenant_id, s.id AS source_id, l.name,
    row_number() OVER (PARTITION BY s.tenant_id ORDER BY s.id) || '. ' || l.name AS source
FROM source s
CROSS JOIN LATERAL (SELECT source_label(s.provider, s.device, s.app, CASE WHEN s.provider IN ('health-connect', 'apple_health') THEN (
    SELECT c.label FROM credential c CROSS JOIN LATERAL (
        SELECT m.received_at FROM raw_message m
        WHERE m.tenant_id = c.tenant_id AND m.credential_id = c.id ORDER BY m.received_at DESC LIMIT 1) m
    WHERE c.tenant_id = s.tenant_id AND c.adapter = provider_adapter(s.provider)
    ORDER BY m.received_at DESC LIMIT 1) END) AS name) l;
DROP FUNCTION source_label(text, text, text);

-- For the name of the phone. The hash of the token stays out of reach.
CREATE POLICY dashboard ON credential FOR SELECT TO vitalsink_dashboard USING (tenant_id = dashboard_tenant());
GRANT SELECT (tenant_id, id, adapter, label) ON credential TO vitalsink_dashboard;
GRANT SELECT (credential_id) ON raw_message TO vitalsink_dashboard;
-- The names of phones of other people, see 00014.
ALTER TABLE credential ALTER COLUMN label SET STATISTICS 0;
SELECT pg_clear_attribute_stats('public', 'credential', 'label', false);

-- As in 00014, but with the names of the adapters.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION dashboard_problems() RETURNS TABLE (problem text, what_to_do text, since timestamptz)
    LANGUAGE plpgsql STABLE SET search_path = public, pg_temp AS $$
BEGIN
    RETURN QUERY SELECT 'No new data from ' || s.source,
            'Open the app that sends it and check its connection', (s.last_day + 1)::timestamp AT TIME ZONE t.time_zone
        FROM source_state s JOIN tenant t ON t.id = s.tenant_id WHERE s.state = 'late' ORDER BY s.last_day;
    RETURN QUERY SELECT format('Messages from %s that could not be read: %s', adapter_label(r.adapter), count(*)),
            'Nothing is lost. After an update, the operator can run: replay', min(r.received_at)
        FROM raw_message r WHERE r.status = 'failed' GROUP BY r.adapter;
    RETURN QUERY SELECT format('Messages from %s that are waiting: %s', adapter_label(r.adapter), count(*)),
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
