-- +goose Up

-- The source whose readings stand in for the pulse of a workout that has no curve of its own.
-- NULL means its own curve, or none at all.
ALTER TABLE workout_heart_rate ADD COLUMN source_id bigint,
    ADD FOREIGN KEY (tenant_id, source_id) REFERENCES source (tenant_id, id) ON DELETE CASCADE;
