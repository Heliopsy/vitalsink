-- +goose Up

-- What a person wants to be told about. No row means nothing.
CREATE TABLE alert_setting (
    tenant_id uuid PRIMARY KEY REFERENCES tenant ON DELETE CASCADE,
    silent    boolean NOT NULL DEFAULT false, -- a source stopped sending, and works again
    garmin    boolean NOT NULL DEFAULT false, -- Garmin needs a new key
    week      boolean NOT NULL DEFAULT false  -- the week is ready, on Monday
);

-- What was noticed and told already, so that nothing is told twice. subject is
-- "device:<id>", "source:<id>", "garmin" or "week".
CREATE TABLE alert_state (
    tenant_id uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    subject   text NOT NULL CHECK (length(subject) <= 60),
    seen_at   timestamptz NOT NULL,
    told_at   timestamptz, -- NULL: noticed, but it may still be a short break
    last_at   timestamptz, -- when the last data came, as it was then
    PRIMARY KEY (tenant_id, subject)
);

-- The key pair that proves to the push services that a message comes from this server. Each
-- person has one of their own. Encrypted with a file outside the database, as a Garmin key is.
CREATE TABLE push_key (
    tenant_id uuid PRIMARY KEY REFERENCES tenant ON DELETE CASCADE,
    sealed    bytea NOT NULL
);

-- The browsers that get messages. The address at the push service and the keys of the browser
-- are sealed, because whoever has them could send messages.
CREATE TABLE push_device (
    tenant_id     uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    id            uuid NOT NULL DEFAULT uuidv7(),
    name          text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    endpoint_hash bytea NOT NULL CHECK (length(endpoint_hash) = 32),
    sealed        bytea NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_sent_at  timestamptz,
    problem       text CHECK (problem ~ '^[a-z0-9_]{1,60}$'), -- a code, never a value
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, endpoint_hash)
);

SELECT protect(t) FROM unnest(ARRAY['alert_setting', 'alert_state', 'push_key', 'push_device']::regclass[]) t;
GRANT SELECT, INSERT, UPDATE ON alert_setting TO vitalsink_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON alert_state, push_key, push_device TO vitalsink_app;

-- The service cannot list tenants, so this tells it only who wants to be told something and
-- has a browser for it.
GRANT SELECT ON alert_setting TO vitalsink_identity;
GRANT SELECT (tenant_id) ON push_device TO vitalsink_identity;
CREATE POLICY identity ON alert_setting FOR SELECT TO vitalsink_identity USING (true);
CREATE POLICY identity ON push_device FOR SELECT TO vitalsink_identity USING (true);
-- +goose StatementBegin
CREATE FUNCTION tenants_with_alerts() RETURNS SETOF uuid
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT s.tenant_id FROM public.alert_setting s
    WHERE (s.silent OR s.garmin OR s.week) AND EXISTS (SELECT FROM public.push_device d WHERE d.tenant_id = s.tenant_id)
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION tenants_with_alerts() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION tenants_with_alerts() TO vitalsink_app;
GRANT CREATE ON SCHEMA public TO vitalsink_identity;
ALTER FUNCTION tenants_with_alerts() OWNER TO vitalsink_identity;
REVOKE CREATE ON SCHEMA public FROM vitalsink_identity;
