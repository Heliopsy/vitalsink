-- +goose Up

-- How much space the compressed original takes, set when a message has been parsed or has
-- failed. PostgreSQL knows it only once the row is written, so it cannot be a generated
-- column. Adding up the originals themselves would read all of them for one number.
ALTER TABLE raw_message ADD stored_size integer;
GRANT UPDATE (stored_size) ON raw_message TO vitalsink_app;

-- An owner without superuser rights would otherwise see no rows and skip them silently.
ALTER TABLE raw_message NO FORCE ROW LEVEL SECURITY;
UPDATE raw_message SET stored_size = pg_column_size(body);
ALTER TABLE raw_message FORCE ROW LEVEL SECURITY;

-- Answers from the index alone what each connection sent. It also finds the last message of
-- a device that has been silent for years without reading those of all others.
CREATE INDEX ON raw_message (tenant_id, credential_id, received_at) INCLUDE (adapter, stored_size, readings);

-- Every daily summary knows how many readings are behind it. So the readings of a person can be
-- counted without touching the readings, or the many hourly summaries in between.
CREATE INDEX ON summary (tenant_id, source_id, metric_id, day) INCLUDE (count, frozen) WHERE hour_at IS NULL;
