-- +goose Up

-- Keys and foreign keys start with tenant_id. Foreign key checks bypass row-level
-- security, so a plain id could point at another tenant's row.

ALTER TABLE credential ADD UNIQUE (tenant_id, id);

-- Shared by all tenants, so it has no tenant_id and no policy.
CREATE TABLE metric (
    id   smallint PRIMARY KEY GENERATED ALWAYS AS IDENTITY,
    name text NOT NULL UNIQUE,
    unit text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('sample', 'total', 'score'))
);

-- device and app are empty, not NULL, when unknown, so the unique key still works.
CREATE TABLE source (
    tenant_id uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    id        bigint GENERATED ALWAYS AS IDENTITY,
    provider  text NOT NULL,
    device    text NOT NULL DEFAULT '',
    app       text NOT NULL DEFAULT '',
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, provider, device, app)
);

-- One message can hold data from several sources, and none is known before parsing.
-- adapter, kind and credential_id are what a replay needs to parse it the same way.
CREATE TABLE raw_message (
    tenant_id      uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    received_at    timestamptz NOT NULL DEFAULT now(),
    id             uuid NOT NULL DEFAULT uuidv7(),
    adapter        text NOT NULL,
    kind           text NOT NULL,
    credential_id  uuid,
    body           bytea COMPRESSION lz4 NOT NULL,
    sha256         bytea NOT NULL CHECK (length(sha256) = 32),
    status         text NOT NULL DEFAULT 'stored' CHECK (status IN ('stored', 'parsed', 'failed')),
    parser_version text,
    PRIMARY KEY (tenant_id, received_at, id),
    -- No cascade: a device that sent data is revoked, never deleted.
    FOREIGN KEY (tenant_id, credential_id) REFERENCES credential (tenant_id, id)
) PARTITION BY RANGE (received_at);
CREATE INDEX ON raw_message (tenant_id, received_at) WHERE status <> 'parsed';

-- record_version is the time the source last changed the record. deleted_at marks rows
-- that the source deleted or that a newer version of the record no longer contains.
-- offset_minutes is NULL when the source gave none; the tenant's time zone applies then.
CREATE TABLE reading (
    tenant_id      uuid NOT NULL,
    source_id      bigint NOT NULL,
    metric_id      smallint NOT NULL REFERENCES metric,
    start_at       timestamptz NOT NULL,
    end_at         timestamptz NOT NULL,
    value          double precision NOT NULL,
    offset_minutes smallint CHECK (offset_minutes BETWEEN -1080 AND 1080),
    record_id      text NOT NULL,
    record_version timestamptz NOT NULL,
    deleted_at     timestamptz,
    PRIMARY KEY (tenant_id, source_id, metric_id, start_at, record_id),
    FOREIGN KEY (tenant_id, source_id) REFERENCES source (tenant_id, id) ON DELETE CASCADE,
    CHECK (end_at >= start_at)
) PARTITION BY RANGE (start_at);
-- Deletions carry only the record id.
CREATE INDEX ON reading (tenant_id, source_id, record_id);

-- details holds the route, the workout curve and totals, always read as one piece.
CREATE TABLE session (
    tenant_id      uuid NOT NULL,
    id             bigint GENERATED ALWAYS AS IDENTITY,
    source_id      bigint NOT NULL,
    kind           text NOT NULL CHECK (kind IN ('sleep', 'workout')),
    activity       text,
    start_at       timestamptz NOT NULL,
    end_at         timestamptz NOT NULL,
    offset_minutes smallint CHECK (offset_minutes BETWEEN -1080 AND 1080),
    details        jsonb,
    record_id      text NOT NULL,
    record_version timestamptz NOT NULL,
    deleted_at     timestamptz,
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, source_id, record_id),
    FOREIGN KEY (tenant_id, source_id) REFERENCES source (tenant_id, id) ON DELETE CASCADE,
    CHECK (end_at >= start_at)
);

-- Stages carry a version of their own: a split record adds stages, a newer one retires them.
CREATE TABLE session_stage (
    tenant_id      uuid NOT NULL,
    session_id     bigint NOT NULL,
    start_at       timestamptz NOT NULL,
    end_at         timestamptz NOT NULL,
    stage          text NOT NULL,
    record_version timestamptz NOT NULL,
    deleted_at     timestamptz,
    PRIMARY KEY (tenant_id, session_id, start_at),
    FOREIGN KEY (tenant_id, session_id) REFERENCES session (tenant_id, id) ON DELETE CASCADE,
    CHECK (end_at >= start_at)
);

-- hour_at is NULL for the summary of the whole local day. It is an instant because a
-- 25-hour day has the same local hour twice.
CREATE TABLE summary (
    tenant_id uuid NOT NULL,
    source_id bigint NOT NULL,
    metric_id smallint NOT NULL REFERENCES metric,
    day       date NOT NULL,
    hour_at   timestamptz,
    min       double precision,
    max       double precision,
    sum       double precision NOT NULL,
    count     integer NOT NULL CHECK (count > 0),
    avg       double precision GENERATED ALWAYS AS (sum / count) VIRTUAL,
    frozen    boolean NOT NULL DEFAULT false,
    UNIQUE NULLS NOT DISTINCT (tenant_id, metric_id, day, source_id, hour_at),
    FOREIGN KEY (tenant_id, source_id) REFERENCES source (tenant_id, id) ON DELETE CASCADE
);

-- subject is the metric, pair of metrics or workout the insight is about.
CREATE TABLE insight (
    tenant_id       uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    name            text NOT NULL,
    subject         text NOT NULL,
    day             date NOT NULL,
    formula_version integer NOT NULL,
    result          jsonb NOT NULL,
    PRIMARY KEY (tenant_id, name, subject, day)
);

CREATE TABLE dirty_period (
    tenant_id uuid NOT NULL,
    source_id bigint NOT NULL,
    metric_id smallint NOT NULL REFERENCES metric,
    day       date NOT NULL,
    PRIMARY KEY (tenant_id, source_id, metric_id, day),
    FOREIGN KEY (tenant_id, source_id) REFERENCES source (tenant_id, id) ON DELETE CASCADE
);

CREATE TABLE metric_setting (
    tenant_id uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    metric_id smallint NOT NULL REFERENCES metric,
    hourly    boolean NOT NULL DEFAULT true,
    daily     boolean NOT NULL DEFAULT true,
    PRIMARY KEY (tenant_id, metric_id)
);

CREATE TABLE source_priority (
    tenant_id uuid NOT NULL,
    metric_id smallint NOT NULL REFERENCES metric,
    source_id bigint NOT NULL,
    rank      smallint NOT NULL,
    PRIMARY KEY (tenant_id, metric_id, source_id),
    UNIQUE (tenant_id, metric_id, rank),
    FOREIGN KEY (tenant_id, source_id) REFERENCES source (tenant_id, id) ON DELETE CASCADE
);

-- One place for the rules, so a new table or partition cannot get a weaker set.
-- +goose StatementBegin
CREATE FUNCTION protect(tbl regclass) RETURNS void
    LANGUAGE plpgsql AS $$
BEGIN
    EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format('CREATE POLICY own ON %s TO vitalsink_app USING (tenant_id = public.current_tenant())', tbl);
    EXECUTE format('CREATE POLICY operator ON %s TO vitalsink_admin USING (true)', tbl);
END $$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION protect FROM PUBLIC;

SELECT protect(t) FROM unnest(ARRAY[
    'source', 'raw_message', 'reading', 'session', 'session_stage', 'summary',
    'insight', 'dirty_period', 'metric_setting', 'source_priority']::regclass[]) t;

-- The service has to add months itself, because a phone may send ten years of history
-- at any time. It must not own tables, so this function does it with the owner's rights,
-- for two fixed tables and a limited range of dates. A default partition would avoid the
-- function, but every later month would have to scan it and move rows out.
--
-- ATTACH instead of PARTITION OF: it does not wait for running reads such as a backup.
-- Nothing is granted on the partition. Its own policies are a second barrier in case
-- somebody grants access to all tables.
-- +goose StatementBegin
CREATE FUNCTION ensure_month(parent text, month timestamptz) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    first timestamptz := date_trunc('month', month, 'UTC');
    part  text := parent || to_char(first AT TIME ZONE 'UTC', '_YYYY_MM');
BEGIN
    IF (parent IN ('raw_message', 'reading')
        AND month >= '1970-01-01Z' AND month < now() + interval '2 months') IS NOT TRUE THEN
        RAISE EXCEPTION 'no partition allowed for this table or month' USING ERRCODE = '22023';
    END IF;
    IF EXISTS (SELECT FROM pg_class WHERE relnamespace = 'public'::regnamespace AND relname = part) THEN
        RETURN;
    END IF;
    PERFORM pg_advisory_xact_lock(hashtext('vitalsink partitions'));
    -- Another caller may have created it while this one waited. to_regclass would not
    -- notice, because it can answer from a cache filled before the wait.
    IF EXISTS (SELECT FROM pg_class WHERE relnamespace = 'public'::regnamespace AND relname = part) THEN
        RETURN;
    END IF;
    EXECUTE format('CREATE TABLE public.%I (LIKE public.%I INCLUDING ALL)', part, parent);
    PERFORM public.protect(('public.' || part)::regclass);
    EXECUTE format('ALTER TABLE public.%I ATTACH PARTITION public.%I FOR VALUES FROM (%L) TO (%L)',
        parent, part, first, date_add(first, interval '1 month', 'UTC'));
END $$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION ensure_month FROM PUBLIC;
GRANT EXECUTE ON FUNCTION ensure_month TO vitalsink_app;

-- The service cannot change an original or delete health data. Retention adds that later.
GRANT SELECT ON metric, metric_setting, source_priority TO vitalsink_app;
GRANT SELECT, INSERT ON source, raw_message TO vitalsink_app;
GRANT UPDATE (status, parser_version) ON raw_message TO vitalsink_app;
GRANT SELECT, INSERT, UPDATE ON reading, session, session_stage TO vitalsink_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON summary, insight TO vitalsink_app;
GRANT SELECT, INSERT, DELETE ON dirty_period TO vitalsink_app;

-- Deleting a tenant cascades with the owner's rights, so the operator needs no DELETE here.
GRANT SELECT ON metric, source, raw_message, reading, session, session_stage, summary,
    insight, dirty_period TO vitalsink_admin;
GRANT SELECT, INSERT, UPDATE, DELETE ON metric_setting, source_priority TO vitalsink_admin;
