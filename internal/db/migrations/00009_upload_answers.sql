-- +goose Up

-- What a device was told about an upload, so that repeating it gets the same answer.
-- An answer holds ids and counts, never health values.
CREATE TABLE upload_answer (
    tenant_id     uuid NOT NULL,
    credential_id uuid NOT NULL,
    key           text NOT NULL CHECK (length(key) BETWEEN 1 AND 200),
    sha256        bytea NOT NULL CHECK (length(sha256) = 32),
    status        smallint NOT NULL,
    answer        bytea NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, credential_id, key),
    FOREIGN KEY (tenant_id, credential_id) REFERENCES credential (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX ON upload_answer (tenant_id, created_at);
SELECT protect('upload_answer');
GRANT SELECT, INSERT, DELETE ON upload_answer TO vitalsink_app;
