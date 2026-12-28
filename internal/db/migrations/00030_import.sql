-- +goose Up

-- One row per file that a person brought in. The file itself lies in a directory until it is
-- read, and its parts are ordinary originals. result holds numbers and names of types, never values.
CREATE TABLE import (
    tenant_id   uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    id          uuid NOT NULL DEFAULT uuidv7(),
    created_at  timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    format      text NOT NULL,
    size        bigint NOT NULL,
    status      text NOT NULL DEFAULT 'waiting' CHECK (status IN ('waiting', 'running', 'done', 'failed')),
    problem     text,
    result      jsonb NOT NULL DEFAULT '{}',
    PRIMARY KEY (tenant_id, id)
);
-- One at a time per person, also with several copies of the service.
CREATE UNIQUE INDEX import_open ON import (tenant_id) WHERE status IN ('waiting', 'running');
SELECT protect('import');
GRANT SELECT, INSERT, UPDATE ON import TO vitalsink_app;
GRANT SELECT ON import TO vitalsink_admin; -- for the export
