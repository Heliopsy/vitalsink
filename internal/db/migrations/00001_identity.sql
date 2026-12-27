-- +goose Up

-- Roles belong to the whole cluster, so they may exist already.
-- Passwords and LOGIN are set by the deployment, never here.
-- +goose StatementBegin
DO $$
BEGIN
    PERFORM pg_advisory_xact_lock(hashtext('vitalsink roles'));
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'vitalsink_app') THEN
        CREATE ROLE vitalsink_app NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'vitalsink_admin') THEN
        CREATE ROLE vitalsink_admin NOLOGIN;
    END IF;
END $$;
-- +goose StatementEnd

REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO vitalsink_app, vitalsink_admin;

-- The tenant of this transaction. NULL when unset, so policies match nothing.
CREATE FUNCTION current_tenant() RETURNS uuid
    LANGUAGE sql STABLE PARALLEL SAFE
    RETURN nullif(current_setting('app.tenant_id', true), '')::uuid;

CREATE TABLE tenant (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    name       text NOT NULL UNIQUE CHECK (name ~ '^[a-z0-9][a-z0-9_-]{0,62}$'),
    time_zone  text NOT NULL DEFAULT 'UTC',
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE credential (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id    uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    adapter      text NOT NULL,
    label        text NOT NULL,
    token_hash   bytea NOT NULL UNIQUE CHECK (length(token_hash) = 32),
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz,
    expires_at   timestamptz,
    revoked_at   timestamptz
);
CREATE INDEX ON credential (tenant_id);

-- The selector finds the row, the hash proves the secret part.
CREATE TABLE pairing_code (
    selector    text PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    adapter     text NOT NULL,
    label       text NOT NULL,
    secret_hash bytea NOT NULL CHECK (length(secret_hash) = 32),
    attempts    int NOT NULL DEFAULT 0,
    expires_at  timestamptz NOT NULL,
    redeemed_at timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON pairing_code (tenant_id);

ALTER TABLE tenant ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY;
ALTER TABLE credential ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY;
ALTER TABLE pairing_code ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY;

CREATE POLICY own ON tenant TO vitalsink_app USING (id = current_tenant());
CREATE POLICY own ON credential TO vitalsink_app USING (tenant_id = current_tenant());
CREATE POLICY own ON pairing_code TO vitalsink_app USING (tenant_id = current_tenant());
CREATE POLICY operator ON tenant TO vitalsink_admin USING (true);
CREATE POLICY operator ON credential TO vitalsink_admin USING (true);
CREATE POLICY operator ON pairing_code TO vitalsink_admin USING (true);

GRANT SELECT ON tenant TO vitalsink_app;
GRANT SELECT ON credential TO vitalsink_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON tenant, credential, pairing_code TO vitalsink_admin;
