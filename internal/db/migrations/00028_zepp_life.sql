-- +goose Up

-- Otherwise unchanged from 00027: files with old data come after live sources.
CREATE OR REPLACE FUNCTION source_order(provider text, app text) RETURNS integer
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
RETURN CASE WHEN provider IN ('google_takeout', 'samsung_health', 'apple_health_export', 'mi_fitness', 'zepp_life') THEN 2 ELSE 0 END
    + CASE WHEN app = 'daily totals' AND provider IN ('apple_health', 'samsung_health', 'apple_health_export') THEN 0 ELSE 1 END;
