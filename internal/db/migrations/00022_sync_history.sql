-- +goose Up

-- What the last parsing found in a message, for the history that people see. NULL: parsed
-- before this column existed, or not parsed.
ALTER TABLE raw_message
    ADD readings integer,
    ADD sleeps   integer,
    ADD workouts integer;
GRANT UPDATE (readings, sleeps, workouts) ON raw_message TO vitalsink_app;

-- Each time Garmin was asked. An answer without anything new is not stored as a message, and
-- garmin_account knows only the last problem. It holds no health data and stays for 90 days.
CREATE TABLE garmin_run (
    tenant_id  uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    started_at timestamptz NOT NULL,
    answers    integer NOT NULL, -- how many were new
    failed     boolean NOT NULL, -- FALSE with a problem: Garmin refuses one kind of data for good
    problem    text CHECK (problem ~ '^[a-z0-9_]{1,60}$'), -- a code as in garmin_account
    PRIMARY KEY (tenant_id, started_at)
);
SELECT protect('garmin_run');
GRANT SELECT, INSERT, DELETE ON garmin_run TO vitalsink_app;
