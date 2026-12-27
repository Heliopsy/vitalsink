-- +goose Up

-- The only code that deletes health data. The service gets no DELETE on originals or
-- readings. It can only call two functions, which look up the tenant's setting and the
-- age themselves, so a bug in the service cannot delete recent data, or anything of a
-- tenant without retention. The functions run as a role of their own that sees nothing
-- but the current tenant.

-- No row, or an empty period, means forever. The minimum keeps a typo away from recent data.
CREATE TABLE retention (
    tenant_id     uuid PRIMARY KEY REFERENCES tenant ON DELETE CASCADE,
    original_days integer CHECK (original_days BETWEEN 30 AND 36500),
    reading_days  integer CHECK (reading_days BETWEEN 30 AND 36500),
    CHECK (num_nonnulls(original_days, reading_days) > 0)
);

-- Days whose readings were deleted. Nothing may be added to them or calculated from what
-- is left. Never removed, not even when retention is turned off.
CREATE TABLE expired_day (
    tenant_id uuid NOT NULL,
    source_id bigint NOT NULL,
    metric_id smallint NOT NULL REFERENCES metric,
    day       date NOT NULL,
    PRIMARY KEY (tenant_id, source_id, metric_id, day),
    FOREIGN KEY (tenant_id, source_id) REFERENCES source (tenant_id, id) ON DELETE CASCADE
);

-- The newest version of a deleted record, kept only while an older version is hidden on
-- another day. Otherwise a repeated old upload would look new and bring that version back.
CREATE TABLE expired_record (
    tenant_id      uuid NOT NULL,
    source_id      bigint NOT NULL,
    record_id      text NOT NULL,
    record_version timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, source_id, record_id),
    FOREIGN KEY (tenant_id, source_id) REFERENCES source (tenant_id, id) ON DELETE CASCADE
);

-- What the last run had to keep although it is old enough, for the status command.
CREATE TABLE kept_day (
    tenant_id uuid NOT NULL REFERENCES retention ON DELETE CASCADE,
    source_id bigint NOT NULL,
    metric_id smallint NOT NULL REFERENCES metric,
    day       date NOT NULL,
    readings  bigint NOT NULL,
    reason    text NOT NULL,
    PRIMARY KEY (tenant_id, source_id, metric_id, day),
    FOREIGN KEY (tenant_id, source_id) REFERENCES source (tenant_id, id) ON DELETE CASCADE
);

SELECT protect(t) FROM unnest(ARRAY['retention', 'expired_day', 'expired_record', 'kept_day']::regclass[]) t;
GRANT SELECT ON retention, expired_day TO vitalsink_app;
GRANT SELECT, INSERT, UPDATE ON expired_record TO vitalsink_app;
GRANT SELECT, INSERT, DELETE ON kept_day TO vitalsink_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON retention TO vitalsink_admin;
GRANT SELECT ON expired_day, kept_day TO vitalsink_admin;

-- When the figures were last calculated. An import can bring one old day in several
-- messages, so a day must be quiet for a while before its figures become final.
ALTER TABLE summary ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();

-- Items left out because retention had deleted the readings of their day.
ALTER TABLE raw_message ADD COLUMN expired integer NOT NULL DEFAULT 0;
GRANT UPDATE (expired) ON raw_message TO vitalsink_app;

-- A frozen summary may be all that is left of a day.
CREATE POLICY frozen_update ON summary AS RESTRICTIVE FOR UPDATE TO vitalsink_app
    USING (tenant_id = current_tenant() AND NOT frozen);
CREATE POLICY frozen_delete ON summary AS RESTRICTIVE FOR DELETE TO vitalsink_app
    USING (tenant_id = current_tenant() AND NOT frozen);

-- Finds hidden versions without reading everything a source ever sent.
CREATE INDEX ON reading (tenant_id, source_id, record_id) WHERE deleted_at IS NOT NULL;

-- Days before this one are old enough. A day ends up to 18 hours after the UTC day, the
-- limit of offset_minutes, so it has to be over everywhere.
CREATE FUNCTION first_kept_day(days integer, today timestamptz DEFAULT now()) RETURNS date
    LANGUAGE sql STABLE PARALLEL SAFE
    RETURN (today AT TIME ZONE 'UTC' - make_interval(hours => 24 * days + 18))::date;

-- +goose StatementBegin
DO $$
BEGIN
    PERFORM pg_advisory_xact_lock(hashtext('vitalsink roles'));
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'vitalsink_retention') THEN
        CREATE ROLE vitalsink_retention NOLOGIN;
    END IF;
    IF NOT pg_has_role(current_user, 'vitalsink_retention', 'SET') THEN
        GRANT vitalsink_retention TO CURRENT_USER WITH INHERIT FALSE, SET TRUE;
    END IF;
END $$;
-- +goose StatementEnd

GRANT USAGE ON SCHEMA public TO vitalsink_retention;
GRANT SELECT (id, time_zone) ON tenant TO vitalsink_retention;
GRANT SELECT ON metric, retention, metric_setting TO vitalsink_retention;
GRANT SELECT (tenant_id, received_at, id, status), DELETE ON raw_message TO vitalsink_retention;
GRANT SELECT, DELETE ON reading TO vitalsink_retention;
GRANT SELECT, UPDATE (frozen) ON summary TO vitalsink_retention;
GRANT SELECT, INSERT ON dirty_period, expired_day TO vitalsink_retention;
GRANT SELECT, INSERT, UPDATE (record_version) ON expired_record TO vitalsink_retention;
GRANT SELECT (tenant_id, source_id, record_id, record_version, deleted_at) ON session TO vitalsink_retention;

CREATE POLICY retention ON tenant TO vitalsink_retention USING (id = current_tenant());
-- +goose StatementBegin
DO $$
DECLARE tbl text;
BEGIN
    FOREACH tbl IN ARRAY ARRAY['retention', 'metric_setting', 'raw_message', 'reading', 'summary',
        'dirty_period', 'expired_day', 'expired_record', 'session'] LOOP
        EXECUTE format('CREATE POLICY retention ON %I TO vitalsink_retention USING (tenant_id = current_tenant())', tbl);
    END LOOP;
END $$;
-- +goose StatementEnd

-- Deletes up to 1000 parsed originals of the current tenant that are past the period, and
-- returns how many. Others may be the only copy of their data, so they stay.
-- +goose StatementBegin
CREATE FUNCTION expire_originals() RETURNS bigint
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    tenant  uuid := public.current_tenant();
    days    integer;
    deleted bigint;
BEGIN
    -- The operator takes this lock to change the setting, so nothing is deleted afterwards.
    PERFORM pg_advisory_xact_lock(hashtextextended('vitalsink ingest ' || tenant, 0));
    SELECT c.original_days INTO days FROM public.retention c WHERE c.tenant_id = tenant;
    IF days IS NULL THEN
        RETURN 0;
    END IF;
    DELETE FROM public.raw_message m
    WHERE m.tenant_id = tenant AND m.status = 'parsed'
        AND m.received_at < now() - make_interval(hours => 24 * days)
        AND (m.received_at, m.id) IN (
            SELECT o.received_at, o.id FROM public.raw_message o
            WHERE o.tenant_id = tenant AND o.status = 'parsed'
                AND o.received_at < now() - make_interval(hours => 24 * days)
            ORDER BY o.received_at, o.id LIMIT 1000);
    GET DIAGNOSTICS deleted = ROW_COUNT;
    RETURN deleted;
END $$;
-- +goose StatementEnd

-- Deletes the readings of one source, metric and local day, and freezes its summaries in
-- the same step. kept is NULL when that is done or there was nothing to do. Otherwise it
-- says why the day stays. readings counts the rows, hidden ones included.
-- +goose StatementBegin
CREATE FUNCTION expire_readings(p_source bigint, p_metric smallint, p_day date, OUT readings bigint, OUT kept text)
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    tenant     uuid := public.current_tenant();
    days       integer;
    zone       text;
    has_hours  boolean;
    hourly     boolean;
    daily      boolean;
    -- Rows of the day can only start in this range, which skips all other partitions.
    first      timestamptz := p_day::timestamp AT TIME ZONE 'UTC' - interval '18 hours';
    past       timestamptz := p_day::timestamp AT TIME ZONE 'UTC' + interval '42 hours';
    -- Readings that count, and those of them that belong to an hour.
    live       bigint;
    live_sum   double precision;
    in_hours   bigint;
    hours_sum  double precision;
    size       double precision;
    hidden_at  timestamptz;
    -- What the summaries contain.
    day_count  bigint;
    day_sum    double precision;
    hour_count bigint;
    hour_sum   double precision;
    updated    timestamptz;
BEGIN
    -- With an older snapshot, the checks below would not see what the locks waited for.
    IF current_setting('transaction_isolation') <> 'read committed' THEN
        RAISE EXCEPTION 'expire_readings needs read committed' USING ERRCODE = '25001';
    END IF;
    readings := 0;
    -- Nobody can store data or calculate summaries of this tenant until the end of the
    -- transaction. Everyone else takes only one of the two locks, so this cannot deadlock.
    PERFORM pg_advisory_xact_lock(hashtextextended('vitalsink ingest ' || tenant, 0));
    PERFORM pg_advisory_xact_lock(hashtextextended('vitalsink summary ' || tenant, 0));

    SELECT c.reading_days, t.time_zone INTO days, zone
    FROM public.retention c JOIN public.tenant t ON t.id = c.tenant_id WHERE c.tenant_id = tenant;
    IF (p_day < public.first_kept_day(days)) IS NOT TRUE THEN
        RETURN;
    END IF;
    SELECT m.kind <> 'score', coalesce(s.hourly, true), coalesce(s.daily, true) INTO has_hours, hourly, daily
    FROM public.metric m LEFT JOIN public.metric_setting s ON s.metric_id = m.id AND s.tenant_id = tenant
    WHERE m.id = p_metric;

    -- The same rules as in summary.Rebuild.
    SELECT count(*), count(*) FILTER (WHERE x.live), coalesce(sum(x.value) FILTER (WHERE x.live), 0),
        count(*) FILTER (WHERE x.live AND x.hour), coalesce(sum(x.value) FILTER (WHERE x.live AND x.hour), 0),
        coalesce(sum(abs(x.value)) FILTER (WHERE x.live), 0), max(x.deleted_at)
    INTO readings, live, live_sum, in_hours, hours_sum, size, hidden_at
    FROM (SELECT r.value, r.deleted_at, r.deleted_at IS NULL AS live,
            has_hours AND r.end_at - r.start_at <= interval '1 hour' AS hour
        FROM public.reading r
        WHERE r.tenant_id = tenant AND r.source_id = p_source AND r.metric_id = p_metric
            AND r.start_at >= first AND r.start_at < past
            AND public.local_day(r.start_at, r.offset_minutes, zone) = p_day) x;
    IF readings = 0 THEN
        RETURN;
    END IF;

    -- Only a changed time zone can move readings into such a day. No summary contains them.
    IF EXISTS (SELECT FROM public.expired_day e
        WHERE e.tenant_id = tenant AND e.source_id = p_source AND e.metric_id = p_metric AND e.day = p_day) THEN
        kept := 'day was deleted before';
        RETURN;
    END IF;
    IF EXISTS (SELECT FROM public.dirty_period d
        WHERE d.tenant_id = tenant AND d.source_id = p_source AND d.metric_id = p_metric AND d.day = p_day) THEN
        kept := 'summary not up to date';
        RETURN;
    END IF;
    -- Every value has to live on in a summary. Otherwise nothing would be left of it.
    IF live > 0 AND NOT daily AND (NOT hourly OR in_hours < live) THEN
        kept := 'no summary enabled';
        RETURN;
    END IF;

    SELECT coalesce(sum(s.count) FILTER (WHERE s.hour_at IS NULL), 0), coalesce(sum(s.sum) FILTER (WHERE s.hour_at IS NULL), 0),
        coalesce(sum(s.count) FILTER (WHERE s.hour_at IS NOT NULL), 0), coalesce(sum(s.sum) FILTER (WHERE s.hour_at IS NOT NULL), 0),
        max(s.updated_at)
    INTO day_count, day_sum, hour_count, hour_sum, updated
    FROM public.summary s
    WHERE s.tenant_id = tenant AND s.source_id = p_source AND s.metric_id = p_metric AND s.day = p_day;
    -- Figures that differ from the readings are as bad as missing ones. Adding in another
    -- order changes the last digits of a sum.
    IF (day_count <> CASE WHEN daily THEN live ELSE 0 END
        OR hour_count <> CASE WHEN hourly THEN in_hours ELSE 0 END
        OR abs(day_sum - CASE WHEN daily THEN live_sum ELSE 0 END) > size * 1e-9
        OR abs(hour_sum - CASE WHEN hourly THEN hours_sum ELSE 0 END) > size * 1e-9) THEN
        INSERT INTO public.dirty_period (tenant_id, source_id, metric_id, day)
        VALUES (tenant, p_source, p_metric, p_day) ON CONFLICT DO NOTHING;
        kept := 'summary missing or wrong';
        RETURN;
    END IF;
    IF greatest(updated, hidden_at) > now() - interval '7 days' THEN
        kept := 'changed in the last 7 days';
        RETURN;
    END IF;

    WITH hidden AS MATERIALIZED (
        SELECT r.record_id, r.record_version FROM public.reading r
        WHERE r.tenant_id = tenant AND r.source_id = p_source AND r.deleted_at IS NOT NULL
            AND (r.metric_id <> p_metric OR public.local_day(r.start_at, r.offset_minutes, zone) <> p_day)
        UNION ALL
        SELECT s.record_id, s.record_version FROM public.session s
        WHERE s.tenant_id = tenant AND s.source_id = p_source AND s.deleted_at IS NOT NULL)
    INSERT INTO public.expired_record AS e (tenant_id, source_id, record_id, record_version)
    SELECT tenant, p_source, r.record_id, max(r.record_version)
    FROM public.reading r JOIN hidden h ON h.record_id = r.record_id AND h.record_version < r.record_version
    WHERE r.tenant_id = tenant AND r.source_id = p_source AND r.metric_id = p_metric
        AND r.start_at >= first AND r.start_at < past
        AND public.local_day(r.start_at, r.offset_minutes, zone) = p_day
    GROUP BY r.record_id
    ON CONFLICT ON CONSTRAINT expired_record_pkey DO UPDATE
    SET record_version = greatest(e.record_version, excluded.record_version);

    INSERT INTO public.expired_day (tenant_id, source_id, metric_id, day) VALUES (tenant, p_source, p_metric, p_day);
    UPDATE public.summary s SET frozen = true
    WHERE s.tenant_id = tenant AND s.source_id = p_source AND s.metric_id = p_metric AND s.day = p_day;
    DELETE FROM public.reading r
    WHERE r.tenant_id = tenant AND r.source_id = p_source AND r.metric_id = p_metric
        AND r.start_at >= first AND r.start_at < past
        AND public.local_day(r.start_at, r.offset_minutes, zone) = p_day;
END $$;
-- +goose StatementEnd

-- The service cannot list tenants, so these tell it only which ones have work.
GRANT SELECT (tenant_id) ON retention TO vitalsink_identity;
GRANT SELECT (tenant_id, status) ON raw_message TO vitalsink_identity;
CREATE POLICY identity ON retention FOR SELECT TO vitalsink_identity USING (true);
CREATE POLICY identity ON raw_message FOR SELECT TO vitalsink_identity USING (true);
-- +goose StatementBegin
CREATE FUNCTION tenants_with_retention() RETURNS SETOF uuid
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$ SELECT tenant_id FROM public.retention $$;
CREATE FUNCTION tenants_with_waiting_messages() RETURNS SETOF uuid
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$ SELECT DISTINCT tenant_id FROM public.raw_message WHERE status = 'stored' $$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION expire_originals(), expire_readings(bigint, smallint, date),
    tenants_with_retention(), tenants_with_waiting_messages() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION expire_originals(), expire_readings(bigint, smallint, date),
    tenants_with_retention(), tenants_with_waiting_messages() TO vitalsink_app;

GRANT CREATE ON SCHEMA public TO vitalsink_identity, vitalsink_retention;
ALTER FUNCTION tenants_with_retention() OWNER TO vitalsink_identity;
ALTER FUNCTION tenants_with_waiting_messages() OWNER TO vitalsink_identity;
ALTER FUNCTION expire_originals() OWNER TO vitalsink_retention;
ALTER FUNCTION expire_readings(bigint, smallint, date) OWNER TO vitalsink_retention;
REVOKE CREATE ON SCHEMA public FROM vitalsink_identity, vitalsink_retention;
