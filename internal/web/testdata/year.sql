-- Invented data of 400 days for the person in the setting seed.person, for tests and to look
-- at the pages. It writes the summaries directly, because uploads of a year take minutes.
-- The watch was off 12, 13 and 40 to 43 days ago. The phone stopped 5 days ago. Two days ago
-- was unusual. Weight is measured every other day or so.
SELECT set_config('app.tenant_id', id::text, false), set_config('seed.zone', time_zone, false), setseed(0.42)
FROM tenant WHERE name = current_setting('seed.person');

INSERT INTO source (tenant_id, provider, device) VALUES
    (current_tenant(), 'generic', 'Demo watch'), (current_tenant(), 'generic', 'Demo phone'), (current_tenant(), 'generic', 'Demo scale');

CREATE TEMP TABLE d AS
SELECT n, (now() AT TIME ZONE current_setting('seed.zone'))::date - n AS day,
    ((now() AT TIME ZONE current_setting('seed.zone'))::date - n)::timestamp AT TIME ZONE current_setting('seed.zone') AS midnight,
    n = 2 AS odd, random_normal() AS a, random_normal() AS b, random_normal() AS c, random_normal() AS e, 400 - n AS age,
    420 + 28 * random_normal() - CASE WHEN n = 2 THEN 95 ELSE 0 END AS bed_minutes
FROM generate_series(0, 400) n;
CREATE TEMP TABLE worn AS SELECT * FROM d WHERE n NOT IN (12, 13, 40, 41, 42, 43);
CREATE TEMP TABLE src AS SELECT (SELECT id FROM source WHERE tenant_id = current_tenant() AND device = 'Demo watch') AS watch,
    (SELECT id FROM source WHERE tenant_id = current_tenant() AND device = 'Demo phone') AS phone,
    (SELECT id FROM source WHERE tenant_id = current_tenant() AND device = 'Demo scale') AS scale;

-- Samples and scores of a day.
INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count)
SELECT current_tenant(), watch, m.id, day, v - spread, v + spread, v, 1
FROM worn CROSS JOIN src CROSS JOIN LATERAL (VALUES
    ('resting_heart_rate', round((57 - age / 130.0 + a + CASE WHEN odd THEN 11 ELSE 0 END)::numeric), 0),
    ('hrv_rmssd', round((47 + age / 60.0 + 4 * b + (bed_minutes - 420) / 12.0 - CASE WHEN odd THEN 19 ELSE 0 END)::numeric), 0),
    ('respiratory_rate', round((14.2 + 0.4 * c)::numeric, 1), 1.5),
    ('oxygen_saturation', round((96.4 + 0.5 * e)::numeric, 1), 2),
    ('stress', round((31 + 6 * a)::numeric), 20),
    ('vo2_max', CASE WHEN n % 9 = 1 THEN round((44 + age / 180.0 + 0.2 * b)::numeric, 1) END, 0),
    ('sleep_score', round((78 + 6 * e)::numeric), 0)
) x (metric, v, spread) JOIN metric m ON m.name = x.metric
WHERE v IS NOT NULL AND n > CASE WHEN metric = 'stress' THEN -1 ELSE 0 END OR (n = 0 AND metric IN ('resting_heart_rate', 'hrv_rmssd'));

INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count)
SELECT current_tenant(), scale, m.id, day, v, v, v, 1
FROM d CROSS JOIN src CROSS JOIN LATERAL (VALUES
    ('weight', round((81.4 - age / 90.0 + 0.25 * a)::numeric, 1)), ('body_fat', round((22.5 - age / 160.0 + 0.3 * b)::numeric, 1)),
    ('muscle_mass', round((59.8 + age / 400.0 + 0.2 * c)::numeric, 1))
) x (metric, v) JOIN metric m ON m.name = x.metric
WHERE n % 2 = 1 OR n % 7 = 0;

INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count)
SELECT current_tenant(), scale, m.id, day, v - 2, v + 2, 2 * v, 2
FROM d CROSS JOIN src CROSS JOIN LATERAL (VALUES
    ('blood_pressure_systolic', round((124 + 4 * a)::numeric)), ('blood_pressure_diastolic', round((79 + 3 * a)::numeric))
) x (metric, v) JOIN metric m ON m.name = x.metric
WHERE n % 5 = 3;

-- Totals. Today is not over.
INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
SELECT current_tenant(), CASE WHEN x.phone THEN src.phone ELSE watch END, m.id, day,
    greatest(round((v * CASE n WHEN 0 THEN 0.4 ELSE 1 END)::numeric), 0), 12
FROM d CROSS JOIN src CROSS JOIN LATERAL (VALUES
    ('steps', false, CASE WHEN odd THEN 320 ELSE 8600 + 1000 * a + CASE WHEN extract(isodow FROM day) IN (2, 5) THEN 2800 ELSE 0 END END),
    ('steps', true, 6100 + 1500 * a), ('distance', false, 6400 + 1500 * a),
    ('active_energy', false, 520 + 130 * a), ('floors', false, 9 + 3 * b),
    ('moderate_activity', false, 34 + 12 * c), ('vigorous_activity', false, CASE WHEN extract(isodow FROM day) IN (2, 5, 6) THEN 28 + 6 * e ELSE 3 END)
) x (metric, phone, v) JOIN metric m ON m.name = x.metric
WHERE CASE WHEN x.phone THEN n >= 5 ELSE n NOT IN (12, 13, 40, 41, 42, 43) END;

-- Pulse per hour and day.
WITH h AS (
    SELECT day, midnight + k * interval '1 hour' AS at,
        CASE WHEN k < 7 THEN 56 ELSE 78 + 8 * sin(k / 3.0) END + 3 * random_normal() - age / 130.0 AS v,
        CASE WHEN k < 7 THEN 6 WHEN k = 18 AND extract(isodow FROM day) IN (2, 5) THEN 70 ELSE 18 + 8 * random() END AS up
    FROM worn CROSS JOIN generate_series(0, 23) k WHERE midnight + k * interval '1 hour' < now()
)
INSERT INTO summary (tenant_id, source_id, metric_id, day, hour_at, min, max, sum, count)
SELECT current_tenant(), watch, m.id, day, at, round(min(v - 7)::numeric), round(max(v + up)::numeric), sum(v * 12), count(*) * 12
FROM h CROSS JOIN src JOIN metric m ON m.name = 'heart_rate'
GROUP BY GROUPING SETS ((watch, m.id, day), (watch, m.id, day, at));

-- Nights with cycles of light, deep, light, REM and awake.
WITH s AS (
    INSERT INTO session (tenant_id, source_id, kind, start_at, end_at, record_id, record_version)
    SELECT current_tenant(), watch, 'sleep', midnight - make_interval(mins => (55 + 22 * b)::int),
        midnight - make_interval(mins => (55 + 22 * b)::int) + make_interval(mins => bed_minutes::int + 18), 'night-' || n, now()
    FROM worn CROSS JOIN src RETURNING id, start_at, end_at
), part AS (
    SELECT id, end_at, stage, minutes, start_at, row_number() OVER (PARTITION BY id ORDER BY cycle, k) AS nr,
        sum(minutes) OVER (PARTITION BY id ORDER BY cycle, k) AS until
    FROM s CROSS JOIN generate_series(0, 6) cycle CROSS JOIN LATERAL (VALUES
        (0, 'awake', CASE cycle WHEN 0 THEN 8 ELSE 2 + (id + cycle) % 4 END), (1, 'light', 24 + (id * 7 + cycle * 5) % 17),
        (2, 'deep', greatest(34 - 9 * cycle, 1)), (3, 'light', 11 + (id * 3 + cycle) % 9), (4, 'rem', 9 + 6 * cycle)
    ) x (k, stage, minutes)
)
INSERT INTO session_stage (tenant_id, session_id, start_at, end_at, stage, record_version)
SELECT current_tenant(), id, start_at + make_interval(mins => (until - minutes)::int),
    least(end_at, start_at + make_interval(mins => until::int)), stage, now()
FROM part WHERE start_at + make_interval(mins => (until - minutes)::int) < end_at;
INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
SELECT s.tenant_id, s.source_id, m.id, local_day(s.end_at, NULL, current_setting('seed.zone')),
    sum(extract(epoch FROM g.end_at - g.start_at)) / 60, 1
FROM session s JOIN session_stage g ON g.tenant_id = s.tenant_id AND g.session_id = s.id AND g.stage <> 'awake'
JOIN metric m ON m.name = 'sleep_duration'
WHERE s.tenant_id = current_tenant() GROUP BY 1, 2, 3, 4;

-- Workouts with a value every second for running and every 5 seconds for the others.
INSERT INTO session (tenant_id, source_id, kind, activity, start_at, end_at, record_id, record_version, details)
SELECT current_tenant(), watch, 'workout', activity, midnight + from_hour * interval '1 hour', midnight + from_hour * interval '1 hour' + minutes * interval '1 minute',
    'workout-' || n, now(), jsonb_build_object('totals', totals, 'curve', curve)
FROM (SELECT *, extract(isodow FROM day) AS weekday FROM worn WHERE n > 0) w CROSS JOIN src
JOIN LATERAL (VALUES (2, 'running', 18, (42 + 5 * a)::int, 1, 150), (5, 'running', 18, (36 + 5 * b)::int, 1, 154),
    (3, 'strength_training', 18, 48, 5, 112), (6, 'cycling', 10, (92 + 14 * a)::int, 5, 136)
) v (weekday, activity, from_hour, minutes, step, effort) ON v.weekday = w.weekday
CROSS JOIN LATERAL (
    SELECT jsonb_agg(CASE WHEN activity = 'strength_training' THEN jsonb_build_object('t', t, 'hr', hr)
            ELSE jsonb_build_object('t', t, 'hr', hr, 'speed', round((speed * (1 + 0.08 * sin(t / 300.0)))::numeric, 2),
                'alt', round((60 + 25 * sin(t / 800.0))::numeric, 1), 'lat', 52 + t / 1e5, 'lon', 13 + t / 1e5) END ORDER BY t) AS curve,
        jsonb_build_object('avg_hr', round(avg(hr)), 'max_hr', max(hr), 'energy_kcal', minutes * 11)
            || CASE WHEN activity = 'strength_training' THEN '{}' ELSE jsonb_build_object('distance_m', round((max(speed) * minutes * 60)::numeric), 'elevation_gain_m', 74) END AS totals
    FROM (SELECT t, speed, round((90 + (effort - 90) * (1 - exp(-t / 150.0)) + t / 500.0 + 6 * sin(t / 200.0 + n)
            + CASE WHEN activity = 'strength_training' THEN 14 * sin(t / 70.0) ELSE 0 END)::numeric) AS hr
        FROM generate_series(0, minutes * 60, step) t, (SELECT CASE activity WHEN 'running' THEN 2.9 ELSE 7.4 END + 0.1 * b AS speed) p
        -- A pause without values.
        WHERE NOT (activity = 'cycling' AND t BETWEEN 2400 AND 2900)) p
) c;
INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
SELECT s.tenant_id, s.source_id, m.id, local_day(s.start_at, NULL, current_setting('seed.zone')), sum(extract(epoch FROM s.end_at - s.start_at)) / 60, count(*)
FROM session s JOIN metric m ON m.name = 'workout_duration' WHERE s.tenant_id = current_tenant() AND s.kind = 'workout' GROUP BY 1, 2, 3, 4;

INSERT INTO insight_setting (tenant_id, max_heart_rate, sleep_target_minutes) VALUES (current_tenant(), 185, 440);

-- What the watch judges itself: scores, goals and ranges.
INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count)
SELECT current_tenant(), watch, m.id, day, CASE WHEN m.kind <> 'total' THEN v END, CASE WHEN m.kind <> 'total' THEN v END, v, 1
FROM (SELECT *, CASE n WHEN 0 THEN 0.4 ELSE 1 END::float8 AS share FROM worn) worn CROSS JOIN src CROSS JOIN LATERAL (VALUES
    ('body_battery_highest', least(round((86 + 6 * e - CASE WHEN odd THEN 30 ELSE 0 END)::numeric), 100)),
    ('body_battery_wake', least(round((83 + 6 * e - CASE WHEN odd THEN 30 ELSE 0 END)::numeric), 97)),
    ('body_battery_lowest', greatest(round((24 + 6 * a)::numeric), 5)),
    ('stress_rest', round((430 + 45 * b) * share)), ('stress_low', round((250 + 30 * a) * share)),
    ('stress_medium', round((95 + 20 * a) * share)), ('stress_high', round(greatest(24 + 14 * c, 0) * share)),
    ('sedentary_time', round((560 + 60 * c) * share)), ('step_goal', 8000), ('intensity_goal', 210),
    ('sleep_need', round((468 + 14 * c)::numeric)),
    ('hrv_week', round((47 + age / 60.0 + 1.6 * b)::numeric)), ('hrv_range_low', round(43 + age / 60.0)), ('hrv_range_high', round(54 + age / 60.0)),
    ('fitness_age', CASE WHEN n % 9 = 1 THEN round((36 - age / 150.0 + 0.2 * b)::numeric, 1) END)
) x (metric, v) JOIN metric m ON m.name = x.metric
WHERE v IS NOT NULL;
INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count)
SELECT s.tenant_id, s.source_id, b.id, s.day, s.min / 3.24, s.max / 3.24, round((s.sum / 3.24)::numeric, 1), 1
FROM summary s JOIN metric w ON w.id = s.metric_id AND w.name = 'weight' JOIN metric b ON b.name = 'bmi' WHERE s.tenant_id = current_tenant();

DROP TABLE d, worn, src;
