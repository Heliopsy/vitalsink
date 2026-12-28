-- +goose Up

-- The state of one person's Garmin connection. It holds no secret, so dashboards may read
-- all of it.
CREATE TABLE garmin_account (
    tenant_id         uuid PRIMARY KEY REFERENCES tenant ON DELETE CASCADE,
    key_expires_at    timestamptz NOT NULL, -- as entered by the operator, Garmin does not report it
    last_success_at   timestamptz,
    last_error_at     timestamptz,
    last_error        text CHECK (last_error ~ '^[a-z0-9_]{1,60}$'), -- a code, never a value
    paused            boolean NOT NULL DEFAULT false, -- until a new key is entered
    next_sync_at      timestamptz NOT NULL DEFAULT now(),
    -- The history import goes back in time. Everything from imported_from on has been asked for.
    imported_from     date NOT NULL,
    import_until      date, -- the last day to import, or NULL to go on until nothing is left
    import_empty_days integer NOT NULL DEFAULT 0, -- days in a row without data
    import_tries      integer NOT NULL DEFAULT 0, -- failed tries of the current week
    import_next_at    timestamptz NOT NULL DEFAULT now(),
    import_done       boolean NOT NULL DEFAULT false
);

-- Apart from the account, so that access to all columns of that table cannot include it.
-- The key is encrypted with a file outside the database.
CREATE TABLE garmin_key (
    tenant_id uuid PRIMARY KEY REFERENCES garmin_account ON DELETE CASCADE,
    sealed    bytea NOT NULL
);

-- The last answer stored per question, so that an unchanged one is not stored every hour.
CREATE TABLE garmin_answer (
    tenant_id uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    kind      text NOT NULL,
    subject   text NOT NULL, -- the day, days or activity that was asked for
    sha256    bytea NOT NULL CHECK (length(sha256) = 32),
    PRIMARY KEY (tenant_id, kind, subject)
);

SELECT protect(t) FROM unnest(ARRAY['garmin_account', 'garmin_key', 'garmin_answer']::regclass[]) t;
GRANT SELECT ON garmin_account, garmin_key TO vitalsink_app;
GRANT UPDATE (last_success_at, last_error_at, last_error, paused, next_sync_at, imported_from, import_until,
    import_empty_days, import_tries, import_next_at, import_done) ON garmin_account TO vitalsink_app;
GRANT SELECT, INSERT, UPDATE ON garmin_answer TO vitalsink_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON garmin_account TO vitalsink_admin;
-- The operator can enter a key but not read it, not even encrypted.
GRANT INSERT, UPDATE, SELECT (tenant_id) ON garmin_key TO vitalsink_admin;

-- When the next request to Garmin may start, for all tenants, jobs and copies of the
-- service together. It belongs to nobody, so it has no tenant_id.
CREATE TABLE garmin_pace (
    only_row boolean PRIMARY KEY DEFAULT true CHECK (only_row),
    next_at  timestamptz NOT NULL DEFAULT now(),
    refusals integer NOT NULL DEFAULT 0 -- rate limits in a row
);
INSERT INTO garmin_pace DEFAULT VALUES;
GRANT SELECT, UPDATE ON garmin_pace TO vitalsink_app, vitalsink_admin;

-- The service cannot list tenants, so this tells it only which ones have work.
GRANT SELECT (tenant_id, paused, next_sync_at, import_next_at, import_done) ON garmin_account TO vitalsink_identity;
CREATE POLICY identity ON garmin_account FOR SELECT TO vitalsink_identity USING (true);
-- +goose StatementBegin
CREATE FUNCTION tenants_with_garmin(p_import boolean) RETURNS SETOF uuid
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT tenant_id FROM public.garmin_account
    WHERE NOT paused AND CASE WHEN p_import THEN NOT import_done AND import_next_at <= now()
        ELSE next_sync_at <= now() END
    ORDER BY CASE WHEN p_import THEN import_next_at ELSE next_sync_at END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION tenants_with_garmin(boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION tenants_with_garmin(boolean) TO vitalsink_app;
GRANT CREATE ON SCHEMA public TO vitalsink_identity;
ALTER FUNCTION tenants_with_garmin(boolean) OWNER TO vitalsink_identity;
REVOKE CREATE ON SCHEMA public FROM vitalsink_identity;
