-- +goose Up

-- What the last parsing left out. It belongs to the message, not to a counter per tenant,
-- so parsing the message again replaces the numbers instead of adding to them.
-- unknown maps the name of a type to how often it occurred.
ALTER TABLE raw_message
    ADD unknown  jsonb,
    ADD rejected integer NOT NULL DEFAULT 0;
GRANT UPDATE (unknown, rejected) ON raw_message TO vitalsink_app;

-- Every deletion a source reported. The marked rows alone are not enough: the deletion can
-- arrive before the data, and a repeated old upload can bring parts that were never stored.
-- It names a provider, not a source, because a deletion carries only the record id.
-- Versions older than before_version stay hidden.
CREATE TABLE deleted_record (
    tenant_id      uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    provider       text NOT NULL,
    record_id      text NOT NULL,
    reported_at    timestamptz NOT NULL,
    before_version timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, provider, record_id)
);
SELECT protect('deleted_record');
GRANT SELECT, INSERT, UPDATE ON deleted_record TO vitalsink_app;
