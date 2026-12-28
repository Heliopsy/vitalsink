-- +goose Up

-- What "just backup" last did, one row for the whole install. It runs as the owner, on the
-- host. No tenant and no health data, so no policy is needed.
CREATE TABLE backup_state (
    one_row         boolean PRIMARY KEY DEFAULT true CHECK (one_row),
    last_success_at timestamptz,
    last_error_at   timestamptz,
    last_copy_at    timestamptz,
    size_bytes      bigint
);
INSERT INTO backup_state DEFAULT VALUES;
GRANT SELECT ON backup_state TO vitalsink_admin;

-- So that the dashboards can warn too.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'vitalsink_dashboard') THEN
        GRANT SELECT ON backup_state TO vitalsink_dashboard;
    END IF;
END $$;
-- +goose StatementEnd
