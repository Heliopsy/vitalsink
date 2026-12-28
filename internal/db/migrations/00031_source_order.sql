-- +goose Up

-- Which source comes first without a choice by the person. Totals over all devices of a
-- maker count a walk once that two of them recorded, which no single device can know.
-- Live sources come before files, whichever was there first: the last day of a file is not
-- complete, and an old file must not change what a day showed.
CREATE FUNCTION source_order(provider text, app text) RETURNS integer
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
RETURN CASE WHEN provider IN ('google_takeout', 'samsung_health', 'apple_health_export', 'mi_fitness') THEN 2 ELSE 0 END
    + CASE WHEN app = 'daily totals' AND provider IN ('apple_health', 'samsung_health', 'apple_health_export') THEN 0 ELSE 1 END;

-- Otherwise unchanged from 00012 and 00007.
CREATE OR REPLACE VIEW combined_day WITH (security_invoker = true) AS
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
ORDER BY s.tenant_id, m.name, s.day, p.rank NULLS LAST,
    source_order(o.provider, o.app), s.source_id;

CREATE OR REPLACE VIEW combined_hour WITH (security_invoker = true) AS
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
ORDER BY h.tenant_id, h.metric, h.hour_at, p.rank NULLS LAST,
    source_order(o.provider, o.app), h.source_id;
