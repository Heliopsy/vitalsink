-- +goose Up

-- The only place that decides which day a moment belongs to. Without an offset from
-- the source, the tenant's time zone applies.
CREATE FUNCTION local_day(at timestamptz, offset_minutes smallint, time_zone text) RETURNS date
    LANGUAGE sql STABLE PARALLEL SAFE
    RETURN CASE WHEN offset_minutes IS NULL THEN (at AT TIME ZONE time_zone)::date
        ELSE (at AT TIME ZONE 'UTC' + offset_minutes * interval '1 minute')::date END;

-- One name and one unit per metric, whatever a source calls it.
-- sample: measured at moments, summarised as average, lowest and highest.
-- total: counted over a period, summed.
-- score: one verdict per day from a device, not comparable between brands.
INSERT INTO metric (name, unit, kind) VALUES
    ('heart_rate', 'bpm', 'sample'),
    ('resting_heart_rate', 'bpm', 'sample'),
    ('hrv_rmssd', 'ms', 'sample'),
    ('hrv_sdnn', 'ms', 'sample'),
    ('respiratory_rate', 'breaths/min', 'sample'),
    ('oxygen_saturation', '%', 'sample'),
    ('body_temperature', 'degC', 'sample'),
    ('skin_temperature_change', 'degC', 'sample'),
    ('blood_pressure_systolic', 'mmHg', 'sample'),
    ('blood_pressure_diastolic', 'mmHg', 'sample'),
    ('blood_glucose', 'mmol/L', 'sample'),
    ('vo2_max', 'mL/kg/min', 'sample'),
    ('stress', 'points', 'sample'),
    ('body_battery', 'points', 'sample'),
    ('weight', 'kg', 'sample'),
    ('height', 'm', 'sample'),
    ('body_fat', '%', 'sample'),
    ('body_water', '%', 'sample'),
    ('lean_mass', 'kg', 'sample'),
    ('muscle_mass', 'kg', 'sample'),
    ('bone_mass', 'kg', 'sample'),
    ('steps', 'count', 'total'),
    ('distance', 'm', 'total'),
    ('floors', 'count', 'total'),
    ('active_energy', 'kcal', 'total'),
    ('resting_energy', 'kcal', 'total'),
    ('total_energy', 'kcal', 'total'),
    ('moderate_activity', 'min', 'total'),
    ('vigorous_activity', 'min', 'total'),
    ('hydration', 'mL', 'total'),
    -- Calculated from sessions. Sources never send these two as readings.
    ('sleep_duration', 'min', 'total'),
    ('workout_duration', 'min', 'total'),
    ('sleep_score', 'points', 'score'),
    ('readiness_score', 'points', 'score');
