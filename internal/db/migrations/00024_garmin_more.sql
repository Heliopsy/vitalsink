-- +goose Up

-- What was asked for, such as the day or the activity, if a source gives an answer without
-- naming it. An original must make sense on its own.
ALTER TABLE raw_message ADD subject text;

-- How far each kind of Garmin data has been fetched, apart from those that garmin_account
-- counts. A kind that a later version adds starts here without a row, so it gets its history
-- also for accounts whose import ended long ago.
CREATE TABLE garmin_kind (
    tenant_id  uuid NOT NULL REFERENCES garmin_account ON DELETE CASCADE,
    kind       text NOT NULL,
    asked_at   timestamptz, -- when the last days were fetched
    asked_from date, -- everything from here
    asked_to   date, -- to here has been asked for
    empty_days integer NOT NULL DEFAULT 0, -- days in a row without data, going back
    done       boolean NOT NULL DEFAULT false, -- the history is complete
    seen       boolean NOT NULL DEFAULT false, -- Garmin has given data of this kind
    tries      integer NOT NULL DEFAULT 0, -- failed tries of the current step of the history
    next_at    timestamptz NOT NULL DEFAULT now(), -- not before
    problem    text CHECK (problem ~ '^[a-z0-9_]{1,60}$'), -- a code, never a value
    PRIMARY KEY (tenant_id, kind)
);
SELECT protect('garmin_kind');
GRANT SELECT, INSERT, UPDATE ON garmin_kind TO vitalsink_app;
GRANT SELECT ON garmin_kind TO vitalsink_admin;

-- When the job for these kinds may ask again after a rate limit.
ALTER TABLE garmin_account ADD more_next_at timestamptz NOT NULL DEFAULT now();
GRANT UPDATE (more_next_at) ON garmin_account TO vitalsink_app;
GRANT SELECT (more_next_at) ON garmin_account TO vitalsink_identity;

-- An update can read more from the originals than the version before. This finds them.
CREATE INDEX ON raw_message (tenant_id, adapter, parser_version, kind);
GRANT SELECT (adapter, kind, parser_version) ON raw_message TO vitalsink_identity;

-- +goose StatementBegin
CREATE FUNCTION tenants_with_more_garmin() RETURNS SETOF uuid
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$ SELECT tenant_id FROM public.garmin_account WHERE NOT paused AND more_next_at <= now() ORDER BY tenant_id $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION tenants_with_old_messages(p_adapter text, p_versions text[], p_kinds text[]) RETURNS SETOF uuid
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT DISTINCT tenant_id FROM public.raw_message
    WHERE adapter = p_adapter AND parser_version = ANY(p_versions) AND kind = ANY(p_kinds) AND status = 'parsed'
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION tenants_with_more_garmin(), tenants_with_old_messages(text, text[], text[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION tenants_with_more_garmin(), tenants_with_old_messages(text, text[], text[]) TO vitalsink_app;
GRANT CREATE ON SCHEMA public TO vitalsink_identity;
ALTER FUNCTION tenants_with_more_garmin() OWNER TO vitalsink_identity;
ALTER FUNCTION tenants_with_old_messages(text, text[], text[]) OWNER TO vitalsink_identity;
REVOKE CREATE ON SCHEMA public FROM vitalsink_identity;

INSERT INTO metric (name, unit, kind) VALUES
    -- Watches estimate it per sport, and the values differ. vo2_max is the one of running and walking.
    ('vo2_max_cycling', 'mL/kg/min', 'sample'),
    ('vo2_max_rowing', 'mL/kg/min', 'sample'),
    ('fitness_age', 'years', 'score'),
    ('body_battery_highest', 'points', 'score'),
    ('body_battery_lowest', 'points', 'score'),
    ('body_battery_wake', 'points', 'score'),
    -- How long the stress score was in each range. Time in motion is in none of them.
    ('stress_rest', 'min', 'total'),
    ('stress_low', 'min', 'total'),
    ('stress_medium', 'min', 'total'),
    ('stress_high', 'min', 'total'),
    ('sedentary_time', 'min', 'total'),
    ('bmi', 'kg/m2', 'sample'),
    -- What a device compares with, one figure per day.
    ('step_goal', 'count', 'score'),
    ('intensity_goal', 'min', 'score'), -- for a week
    ('sleep_need', 'min', 'score'),
    ('hrv_week', 'ms', 'score'), -- average of the last 7 nights
    ('hrv_range_low', 'ms', 'score'),
    ('hrv_range_high', 'ms', 'score');
