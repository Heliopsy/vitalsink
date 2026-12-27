-- +goose Up

-- One mark per storing transaction. With one shared mark, a transaction that finds it
-- already there would add nothing, a running rebuild could delete it before that data is
-- visible, and the data would never be summarised.
ALTER TABLE dirty_period ADD COLUMN stored_by xid8 NOT NULL DEFAULT pg_current_xact_id();
ALTER TABLE dirty_period DROP CONSTRAINT dirty_period_pkey;
ALTER TABLE dirty_period ADD PRIMARY KEY (tenant_id, source_id, metric_id, day, stored_by);

-- The service cannot list tenants, so this tells it only which ones have work.
GRANT SELECT (tenant_id) ON dirty_period TO vitalsink_identity;
CREATE POLICY identity ON dirty_period FOR SELECT TO vitalsink_identity USING (true);
-- +goose StatementBegin
CREATE FUNCTION tenants_to_summarise() RETURNS SETOF uuid
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$ SELECT DISTINCT tenant_id FROM public.dirty_period $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION tenants_to_summarise() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION tenants_to_summarise() TO vitalsink_app;
GRANT CREATE ON SCHEMA public TO vitalsink_identity;
ALTER FUNCTION tenants_to_summarise() OWNER TO vitalsink_identity;
REVOKE CREATE ON SCHEMA public FROM vitalsink_identity;

-- A changed summary setting marks the existing days.
GRANT INSERT ON dirty_period TO vitalsink_admin;

-- Both views pick one source: ranked sources first, then the one known longest (lowest id).
-- A new device therefore changes no past figure until somebody ranks it.
-- Filters on tenant_id, metric, day and hour_at reach the index because they are the
-- DISTINCT ON columns. A filter on another column is applied after the choice.
CREATE VIEW combined_day WITH (security_invoker = true) AS
SELECT DISTINCT ON (s.tenant_id, m.name, s.day)
    s.tenant_id, m.name AS metric, m.unit, m.kind, s.day,
    CASE WHEN m.kind <> 'total' THEN s.avg END AS avg,
    s.min, s.max, s.sum, s.count,
    s.source_id, o.provider, o.device, o.app
FROM summary s
JOIN metric m ON m.id = s.metric_id
JOIN source o ON o.tenant_id = s.tenant_id AND o.id = s.source_id
LEFT JOIN source_priority p
    ON p.tenant_id = s.tenant_id AND p.metric_id = s.metric_id AND p.source_id = s.source_id
WHERE s.hour_at IS NULL
ORDER BY s.tenant_id, m.name, s.day, p.rank NULLS LAST, s.source_id;

-- Samples only: totals picked per hour would mix sources within a day.
-- After travel, one hour can belong to two local days and have two rows per source.
CREATE VIEW combined_hour WITH (security_invoker = true) AS
SELECT DISTINCT ON (h.tenant_id, h.metric, h.hour_at)
    h.tenant_id, h.metric, h.unit, h.hour_at,
    h.sum / h.count AS avg, h.min, h.max, h.sum, h.count,
    h.source_id, o.provider, o.device, o.app
FROM (
    SELECT s.tenant_id, s.metric_id, m.name AS metric, m.unit, s.hour_at, s.source_id,
        min(s.min) AS min, max(s.max) AS max, sum(s.sum) AS sum, sum(s.count) AS count
    FROM summary s
    JOIN metric m ON m.id = s.metric_id
    WHERE s.hour_at IS NOT NULL AND m.kind = 'sample'
    GROUP BY s.tenant_id, s.metric_id, m.name, m.unit, s.hour_at, s.source_id
) h
JOIN source o ON o.tenant_id = h.tenant_id AND o.id = h.source_id
LEFT JOIN source_priority p
    ON p.tenant_id = h.tenant_id AND p.metric_id = h.metric_id AND p.source_id = h.source_id
ORDER BY h.tenant_id, h.metric, h.hour_at, p.rank NULLS LAST, h.source_id;

GRANT SELECT ON combined_day, combined_hour TO vitalsink_app;
