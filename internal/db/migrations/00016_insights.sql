-- +goose Up

-- No row means: every insight is on, 7 hours of sleep, no maximum heart rate.
CREATE TABLE insight_setting (
    tenant_id            uuid PRIMARY KEY REFERENCES tenant ON DELETE CASCADE,
    turned_off           text[] NOT NULL DEFAULT '{}',
    sleep_target_minutes smallint CHECK (sleep_target_minutes BETWEEN 180 AND 840),
    max_heart_rate       smallint CHECK (max_heart_rate BETWEEN 100 AND 240)
);

-- What the insights of a period were calculated from, as a hash. While hash and formula
-- version stay the same, the period is not calculated again.
CREATE TABLE insight_part (
    tenant_id       uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    name            text NOT NULL,
    first_day       date NOT NULL,
    last_day        date NOT NULL,
    formula_version integer NOT NULL,
    input           bytea NOT NULL,
    PRIMARY KEY (tenant_id, name, first_day)
);

-- Seconds a workout spent at each heart rate: seconds[1] is 1 bpm, empty without a usable
-- curve. Curves are large, so each version is read only once, and a new maximum heart rate
-- needs no reading at all. version names the formula and the row version of the session.
CREATE TABLE workout_heart_rate (
    tenant_id  uuid NOT NULL,
    session_id bigint NOT NULL,
    version    text NOT NULL,
    seconds    real[] NOT NULL,
    PRIMARY KEY (tenant_id, session_id),
    FOREIGN KEY (tenant_id, session_id) REFERENCES session (tenant_id, id) ON DELETE CASCADE
);

SELECT protect(t) FROM unnest(ARRAY['insight_setting', 'insight_part', 'workout_heart_rate']::regclass[]) t;

GRANT SELECT ON insight_setting TO vitalsink_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON insight_part, workout_heart_rate TO vitalsink_app;

-- Turning an insight off removes its results at once.
GRANT SELECT, INSERT, UPDATE, DELETE ON insight_setting TO vitalsink_admin;
GRANT SELECT, DELETE ON insight_part TO vitalsink_admin;
GRANT DELETE ON insight TO vitalsink_admin;

-- The service cannot list tenants. Any of them can have work, because a new day is enough.
GRANT SELECT (id) ON tenant TO vitalsink_identity;
CREATE POLICY insights ON tenant FOR SELECT TO vitalsink_identity USING (true);
-- +goose StatementBegin
CREATE FUNCTION tenants_for_insights() RETURNS SETOF uuid
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$ SELECT id FROM public.tenant $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION tenants_for_insights() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION tenants_for_insights() TO vitalsink_app;
GRANT CREATE ON SCHEMA public TO vitalsink_identity;
ALTER FUNCTION tenants_for_insights() OWNER TO vitalsink_identity;
REVOKE CREATE ON SCHEMA public FROM vitalsink_identity;
