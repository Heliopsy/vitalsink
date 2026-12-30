-- +goose Up

-- The file that Garmin gives out. It has scores that the live connection does not get.
INSERT INTO metric (name, unit, kind) VALUES
    ('training_load', 'points', 'score'),
    ('endurance_score', 'points', 'score');

-- Otherwise unchanged from 00028: files with old data come after live sources.
CREATE OR REPLACE FUNCTION source_order(provider text, app text) RETURNS integer
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
RETURN CASE WHEN provider IN ('google_takeout', 'samsung_health', 'apple_health_export', 'mi_fitness', 'zepp_life', 'garmin_export') THEN 2 ELSE 0 END
    + CASE WHEN app = 'daily totals' AND provider IN ('apple_health', 'samsung_health', 'apple_health_export') THEN 0 ELSE 1 END;

-- Otherwise unchanged from 00034.
CREATE OR REPLACE FUNCTION adapter_label(adapter text) RETURNS text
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
        WHEN 'garmin-export' THEN 'Garmin Connect file'
        ELSE adapter END;

-- The adapter that brought the data of a provider.
CREATE OR REPLACE FUNCTION provider_adapter(provider text) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    RETURN CASE provider
        WHEN 'health-connect' THEN 'healthlog-sync'
        WHEN 'apple_health' THEN 'health-bridge'
        WHEN 'google_takeout' THEN 'google-takeout'
        WHEN 'samsung_health' THEN 'samsung-export'
        WHEN 'apple_health_export' THEN 'apple-export'
        WHEN 'mi_fitness' THEN 'xiaomi-export'
        WHEN 'zepp_life' THEN 'zepp-export'
        WHEN 'garmin_export' THEN 'garmin-export'
        ELSE provider END;
