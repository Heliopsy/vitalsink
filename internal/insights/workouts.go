package insights

import (
	"cmp"
	"context"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/db"
)

const (
	// Raise it when secondsPerRate changes.
	curveVersion = "1"
	// Longer pauses between two values of a curve are gaps, not time at that heart rate.
	maxGap = 120.0
	// A workout needs heart rate for this share of its time.
	minCovered = 0.5
	curveBatch = 20
)

type point struct {
	T  *float64 `json:"t"`
	HR *float64 `json:"hr"`
}

// readCurves turns every new or changed workout curve into seconds per heart rate. A few
// at a time, so an interrupted first run continues where it stopped. A workout without a
// curve gets the pulse that another source measured meanwhile. It is looked at again when
// the hourly figures of that time change, because a watch often sends later.
func readCurves(ctx context.Context, pool *pgxpool.Pool, tenant string) error {
	for {
		n := 0
		err := db.InTenant(ctx, pool, tenant, func(tx pgx.Tx) error {
			if err := lock(ctx, tx, tenant); err != nil {
				return err
			}
			type curve struct {
				id              int64
				version, others string
				start, end      time.Time
				body            []byte
			}
			// PostgreSQL gives a row a new xmin whenever it changes.
			rows, _ := tx.Query(ctx, `SELECT s.id, $1 || ':' || s.xmin::text, o.version, s.start_at, s.end_at, s.details->'curve'
				FROM session s LEFT JOIN workout_heart_rate h ON h.tenant_id = s.tenant_id AND h.session_id = s.id
				CROSS JOIN LATERAL (SELECT coalesce(sum(y.count) || '/' || sum(y.sum::numeric), '0') AS version FROM summary y
					WHERE y.metric_id = (SELECT id FROM metric WHERE name = 'heart_rate') AND y.hour_at IS NOT NULL
						AND y.day BETWEEN (s.start_at AT TIME ZONE 'UTC')::date - 1 AND (s.end_at AT TIME ZONE 'UTC')::date + 1
						AND y.hour_at > s.start_at - interval '1 hour' AND y.hour_at < s.end_at) o
				WHERE s.kind = 'workout' AND s.deleted_at IS NULL AND h.version IS DISTINCT FROM $1 || ':' || s.xmin::text ||
					CASE WHEN h.source_id IS NULL AND cardinality(h.seconds) > 0 THEN '' ELSE ':' || o.version END
				ORDER BY s.id LIMIT $2`, curveVersion, curveBatch)
			curves, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (c curve, err error) {
				return c, r.Scan(&c.id, &c.version, &c.others, &c.start, &c.end, &c.body)
			})
			if err != nil {
				return err
			}
			n = len(curves)
			for _, c := range curves {
				seconds, source := secondsPerRate(c.body), (*int64)(nil)
				if len(seconds) == 0 {
					c.version += ":" + c.others
					if seconds, source, err = pulseOfOthers(ctx, tx, c.start, c.end); err != nil {
						return err
					}
				}
				_, err := tx.Exec(ctx, `INSERT INTO workout_heart_rate (tenant_id, session_id, version, seconds, source_id) VALUES ($1, $2, $3, $4, $5)
					ON CONFLICT (tenant_id, session_id) DO UPDATE SET version = excluded.version, seconds = excluded.seconds, source_id = excluded.source_id`,
					tenant, c.id, c.version, seconds, source)
				if err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil || n < curveBatch {
			return err
		}
	}
}

// PulseReadings selects source, seconds since $1 and value of the pulse between $1 and $2,
// in the order of sources that the person chose. Averages over a longer time are no curve.
const PulseReadings = `SELECT r.source_id, extract(epoch FROM r.start_at - $1::timestamptz)::float8, r.value
	FROM source o JOIN reading r ON r.tenant_id = o.tenant_id AND r.source_id = o.id
	LEFT JOIN source_priority p ON p.tenant_id = r.tenant_id AND p.metric_id = r.metric_id AND p.source_id = r.source_id
	WHERE r.metric_id = (SELECT id FROM metric WHERE name = 'heart_rate') AND r.deleted_at IS NULL
		AND r.start_at >= $1 AND r.start_at < $2 AND r.end_at - r.start_at <= interval '2 minutes'
	ORDER BY p.rank NULLS LAST, source_order(o.provider, o.app), r.source_id, r.start_at`

// pulseOfOthers returns the first source that measured for at least half of the time. Less
// would make an average that says little about the workout.
func pulseOfOthers(ctx context.Context, tx pgx.Tx, start, end time.Time) ([]float32, *int64, error) {
	length := end.Sub(start)
	if length <= 0 || length > 24*time.Hour {
		return []float32{}, nil, nil
	}
	rows, _ := tx.Query(ctx, PulseReadings, start, end)
	var order []int64
	points := map[int64][]point{}
	var source int64
	var at, rate float64
	if _, err := pgx.ForEachRow(rows, []any{&source, &at, &rate}, func() error {
		if points[source] == nil {
			order = append(order, source)
		}
		t, hr := at, rate
		points[source] = append(points[source], point{&t, &hr})
		return nil
	}); err != nil {
		return nil, nil, err
	}
	for _, id := range order {
		seconds, covered := perRate(points[id]), 0.0
		for _, s := range seconds {
			covered += float64(s)
		}
		if covered > 0 && covered >= minCovered*length.Seconds() {
			return seconds, &id, nil
		}
	}
	return []float32{}, nil, nil
}

// secondsPerRate returns the seconds at 1 bpm, 2 bpm and so on. Each value counts until
// the next one. It is empty for a curve without heart rate or in an unknown form.
func secondsPerRate(curve []byte) []float32 {
	var all []point
	if json.Unmarshal(curve, &all) != nil {
		return []float32{}
	}
	return perRate(all)
}

func perRate(all []point) []float32 {
	all = slices.DeleteFunc(all, func(p point) bool { return p.T == nil || p.HR == nil || *p.HR < 25 || *p.HR > 250 })
	slices.SortStableFunc(all, func(a, b point) int { return cmp.Compare(*a.T, *b.T) })
	seconds, sum := make([]float32, 250), 0.0
	for i := 1; i < len(all); i++ {
		if d := *all[i].T - *all[i-1].T; d <= maxGap {
			seconds[int(math.Round(*all[i-1].HR))-1] += float32(d)
			sum += d
		}
	}
	if sum == 0 {
		return []float32{}
	}
	return seconds
}

// zones holds minutes: below 50 % of the maximum heart rate, then zones 1 to 5.
type zones [6]float64

// zones is false without heart rate for at least half of the workout.
func (s session) zones(maxHR int) (z zones, ok bool) {
	covered := 0.0
	for i, sec := range s.seconds {
		zone := (i+1)*10/maxHR - 4 // whole tenths of the maximum
		z[min(max(zone, 0), 5)] += float64(sec) / 60
		covered += float64(sec)
	}
	return z, covered > 0 && covered >= minCovered*s.end.Sub(s.start).Seconds()
}

// load is the sum of minutes times zone number, after Edwards.
func (z zones) load() (sum float64) {
	for i, minutes := range z {
		sum += float64(i) * minutes
	}
	return sum
}

// inZones leaves out the time below zone 1.
func (z zones) inZones() []float64 {
	var out []float64
	for _, minutes := range z[1:] {
		out = append(out, math.Round(minutes*10)/10)
	}
	return out
}

func (in *input) addWorkouts(h hasher, from, to int) bool {
	h.number(in.maxHR)
	found := false
	for _, w := range in.workouts {
		if w.day < from || w.day > to {
			continue
		}
		found = true
		h.number(int(w.id), int(w.start.UnixMicro()), int(w.end.UnixMicro()), w.day, len(w.seconds))
		h.text(w.activity)
		for _, s := range w.seconds {
			h.number(int(math.Float32bits(s)))
		}
	}
	return found
}

// needMaxHR says what is missing. A guessed maximum would move every zone.
func (in *input) needMaxHR() []part {
	return in.latest(func(hasher) bool { return len(in.workouts) > 0 }, func() []row {
		return []row{{"max_heart_rate", in.last, object{"missing_setting": "max-heart-rate"}}}
	})
}

// workoutZones has one result per workout with a pulse.
func workoutZones(in *input) []part {
	if in.maxHR == 0 {
		return in.needMaxHR()
	}
	return in.months(0, 0, in.addWorkouts, func(from, to int) (out []row) {
		for _, w := range in.workouts {
			z, ok := w.zones(in.maxHR)
			if !ok || w.day < from || w.day > to {
				continue
			}
			out = append(out, row{strconv.FormatInt(w.id, 10), w.day, object{
				"activity": w.activity, "start": w.start.UTC().Format(time.RFC3339), "max_heart_rate": in.maxHR,
				"duration_min": math.Round(w.end.Sub(w.start).Minutes()), "below_min": math.Round(z[0]*10) / 10,
				"zone_min": z.inZones(), "load": math.Round(z.load())}})
		}
		return out
	})
}

// trainingLoad adds up the workouts of each full week. A week belongs to its Monday.
func trainingLoad(in *input) []part {
	if in.maxHR == 0 {
		return in.needMaxHR()
	}
	if len(in.workouts) == 0 {
		return nil
	}
	first := in.workouts[0].day // weeks of rest count from here
	add := func(h hasher, from, to int) bool {
		h.number(first)
		in.addWorkouts(h, from, to)
		found := false
		for d := from; d <= to; d++ {
			if in.hasData[d] {
				h.number(d)
				found = true
			}
		}
		return found
	}
	return in.months(0, 6, add, func(from, to int) (out []row) {
		for week := monday(from + 6); week <= to && week+6 <= in.last; week += 7 {
			var sum zones
			workouts, without, data := 0, 0, false
			for d := week; d < week+7; d++ {
				data = data || in.hasData[d]
			}
			for _, w := range in.workouts {
				if w.day < week || w.day >= week+7 {
					continue
				}
				workouts++
				z, ok := w.zones(in.maxHR)
				if !ok {
					without++
					continue
				}
				for i := range sum {
					sum[i] += z[i]
				}
			}
			// A week without any data is unknown, not a week of rest.
			if workouts == 0 && (!data || first > week) {
				continue
			}
			r := object{"workouts": workouts, "without_heart_rate": without}
			if workouts == 0 || without < workouts {
				r["zone_min"], r["load"] = sum.inZones(), math.Round(sum.load())
			}
			out = append(out, row{"week", week, r})
		}
		return out
	})
}
