-- +goose Up

-- What a person calls a watch or app that data comes from. Empty means the name that we make
-- from what the source says about itself, which stays as it is: new data finds its source by it.
ALTER TABLE source ADD COLUMN own_name text CHECK (char_length(own_name) BETWEEN 1 AND 40 AND own_name !~ '[[:cntrl:]]');
-- Two lines of a chart with one name could not be told apart.
CREATE UNIQUE INDEX ON source (tenant_id, lower(own_name));
ALTER TABLE source ALTER COLUMN own_name SET STATISTICS 0; -- see 00014
GRANT UPDATE (own_name) ON source TO vitalsink_app;

-- The name of a phone or script is only for reading. Its token decides what it may do.
GRANT UPDATE (label) ON credential TO vitalsink_app;

-- As in 00034, with the own name first.
CREATE OR REPLACE VIEW chart_source WITH (security_invoker = true) AS
SELECT s.tenant_id, s.id AS source_id, l.name,
    row_number() OVER (PARTITION BY s.tenant_id ORDER BY s.id) || '. ' || l.name AS source
FROM source s
CROSS JOIN LATERAL (SELECT coalesce(s.own_name, source_label(s.provider, s.device, s.app, CASE WHEN s.provider IN ('health-connect', 'apple_health') THEN (
    SELECT c.label FROM credential c CROSS JOIN LATERAL (
        SELECT m.received_at FROM raw_message m
        WHERE m.tenant_id = c.tenant_id AND m.credential_id = c.id ORDER BY m.received_at DESC LIMIT 1) m
    WHERE c.tenant_id = s.tenant_id AND c.adapter = provider_adapter(s.provider)
    ORDER BY m.received_at DESC LIMIT 1) END)) AS name) l;
