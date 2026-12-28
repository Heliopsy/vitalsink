-- +goose Up

-- Apple's day totals count a walk once that both iPhone and Watch recorded. No single
-- device can know that, so without a choice by the operator they come first. The rest is
-- unchanged from 00007.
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
    (o.provider, o.app) = ('apple_health', 'daily totals') DESC, s.source_id;
