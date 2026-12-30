-- +goose Up

-- What a person wants to reach, from a day on. A later row replaces an earlier one, so that
-- past days keep the goal they had. No value means that the goal was turned off.
CREATE TABLE goal (
    tenant_id uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    kind      text NOT NULL CHECK (kind IN ('sleep', 'steps', 'active', 'workouts', 'weight')),
    first_day date NOT NULL,
    value     double precision CHECK (value > 0 AND value < 1e6),
    PRIMARY KEY (tenant_id, kind, first_day)
);
SELECT protect('goal');
-- A weight to reach says something about the body, so EXPLAIN must not tell it, see 00014.
ALTER TABLE goal ALTER COLUMN kind SET STATISTICS 0, ALTER COLUMN first_day SET STATISTICS 0, ALTER COLUMN value SET STATISTICS 0;
GRANT SELECT, INSERT, UPDATE, DELETE ON goal TO vitalsink_app;
GRANT SELECT ON goal TO vitalsink_admin; -- vitalsink export
