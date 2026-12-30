-- +goose Up

-- What the watch calculates and Garmin gives out only in its file, see docs/garmin-recordings.md.
INSERT INTO metric (name, unit, kind) VALUES
    ('recovery_time', 'min', 'score'),
    ('race_time_5k', 'min', 'score'),
    ('race_time_10k', 'min', 'score'),
    ('race_time_half_marathon', 'min', 'score'),
    ('race_time_marathon', 'min', 'score'),
    ('heat_acclimation', '%', 'score');
