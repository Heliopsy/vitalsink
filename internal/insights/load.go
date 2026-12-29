package insights

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"hash"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// input is everything the formulas read, up to and including yesterday.
type input struct {
	off         map[string]bool
	sleepTarget int
	maxHR       int // 0 when not set

	first, last int // first day with data, and yesterday
	metrics     []string
	series      map[string]series
	hasData     map[int]bool // days with any figure
	workouts    []session
	nights      map[int]*night
}

// series holds one figure per day.
type series map[int]float64

type session struct {
	id         int64
	start, end time.Time
	day        int
	activity   string
	seconds    []float32 // workouts, see workout_heart_rate
	from, to   []float64 // sleep, minutes of local time since 1970
}

func load(ctx context.Context, tx pgx.Tx, now time.Time) (*input, error) {
	in := &input{off: map[string]bool{}, series: map[string]series{}, hasData: map[int]bool{}, nights: map[int]*night{}}
	var off []string
	// Today is left out because it is not over.
	err := tx.QueryRow(ctx, `SELECT coalesce(s.turned_off, '{}'), coalesce(s.sleep_target_minutes, $2), coalesce(s.max_heart_rate, 0),
			`+dayNumber("local_day($1, NULL, t.time_zone)")+` - 1
		FROM tenant t LEFT JOIN insight_setting s ON s.tenant_id = t.id`, now, DefaultSleepTarget).
		Scan(&off, &in.sleepTarget, &in.maxHR, &in.last)
	if err != nil {
		return nil, err
	}
	for _, name := range off {
		in.off[name] = true
	}
	in.first = in.last + 1

	var metric string
	var day int
	var value float64
	rows, _ := tx.Query(ctx, `SELECT metric, `+dayNumber("day")+`, coalesce(avg, sum) FROM combined_day WHERE day <= `+toDate("$1"), in.last)
	_, err = pgx.ForEachRow(rows, []any{&metric, &day, &value}, func() error {
		if math.IsInf(value, 0) || math.IsNaN(value) {
			return nil
		}
		if in.series[metric] == nil {
			in.series[metric] = series{}
		}
		in.series[metric][day] = value
		in.hasData[day] = true
		in.first = min(in.first, day)
		return nil
	})
	if err != nil {
		return nil, err
	}
	in.metrics = slices.Sorted(maps.Keys(in.series))

	if in.workouts, err = sessions(ctx, tx, "workout", in.last); err != nil {
		return nil, err
	}
	sleep, err := sessions(ctx, tx, "sleep", in.last)
	if err != nil {
		return nil, err
	}
	in.addNights(sleep)
	for _, w := range in.workouts {
		in.first = min(in.first, w.day)
	}
	for n := range in.nights {
		in.first = min(in.first, n)
	}
	return in, nil
}

// sessions returns each workout or sleep once, even if several sources recorded it. A
// workout with its own heart rate wins, then the source that combined_day shows, then the longer one, which can be a whole triathlon next to its legs.
func sessions(ctx context.Context, tx pgx.Tx, kind string, last int) ([]session, error) {
	day := `local_day(s.start_at, s.offset_minutes, t.time_zone)`
	query := `SELECT s.id, s.start_at, s.end_at, ` + dayNumber(day) + ` AS day,
			coalesce(s.activity, ''), h.seconds, NULL::float8[], NULL::float8[]
		FROM session s JOIN tenant t ON t.id = s.tenant_id
		LEFT JOIN workout_heart_rate h ON h.tenant_id = s.tenant_id AND h.session_id = s.id` + best("workout_duration", day) + `
		WHERE s.kind = 'workout' AND s.deleted_at IS NULL AND ` + day + ` <= ` + toDate("$1") + `
		ORDER BY coalesce(cardinality(h.seconds), 0) = 0 OR h.source_id IS NOT NULL, best.day IS NULL, s.source_id, s.end_at - s.start_at DESC, s.id`
	if kind == "sleep" {
		// Asleep by the same rules as in summary.fromSessions, in local time.
		local := func(at string) string {
			return `extract(epoch FROM CASE WHEN s.offset_minutes IS NULL THEN ` + at + ` AT TIME ZONE t.time_zone
				ELSE ` + at + ` AT TIME ZONE 'UTC' + s.offset_minutes * interval '1 minute' END)::float8 / 60`
		}
		day = `local_day(s.end_at, s.offset_minutes, t.time_zone)`
		query = `SELECT s.id, s.start_at, s.end_at, ` + dayNumber(day) + ` AS day,
			'', NULL::real[], a.starts, a.ends
		FROM session s JOIN tenant t ON t.id = s.tenant_id` + best("sleep_duration", day) + `
		CROSS JOIN LATERAL (
			SELECT array_agg(` + local("lower(r)") + ` ORDER BY r) AS starts, array_agg(` + local("upper(r)") + ` ORDER BY r) AS ends
			FROM (SELECT coalesce(range_agg(tstzrange(start_at, end_at)) FILTER (
						WHERE stage NOT IN ('awake', 'awake_in_bed', 'out_of_bed', 'in_bed', 'unknown')),
						tstzmultirange(tstzrange(s.start_at, s.end_at)))
					- coalesce(range_agg(tstzrange(start_at, end_at)) FILTER (
						WHERE stage IN ('awake', 'awake_in_bed', 'out_of_bed')), '{}') AS asleep
				FROM session_stage g WHERE g.tenant_id = s.tenant_id AND g.session_id = s.id AND g.deleted_at IS NULL) x,
				unnest(x.asleep) r
		) a
		WHERE s.kind = 'sleep' AND s.deleted_at IS NULL AND ` + day + ` <= ` + toDate("$1") + `
		ORDER BY best.day IS NULL, s.source_id, s.end_at - s.start_at DESC, s.id`
	}
	rows, _ := tx.Query(ctx, query, last)
	all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (s session, err error) {
		return s, r.Scan(&s.id, &s.start, &s.end, &s.day, &s.activity, &s.seconds, &s.from, &s.to)
	})
	if err != nil {
		return nil, err
	}
	once := all[:0]
	near := map[int][]session{} // by UTC day, so that years of sessions are not compared
	for _, s := range all {
		days := []int{}
		for d := dayOf(s.start); d <= dayOf(s.end); d++ {
			days = append(days, d)
		}
		if slices.ContainsFunc(days, func(d int) bool {
			return slices.ContainsFunc(near[d], func(o session) bool { return same(s, o) })
		}) {
			continue
		}
		once = append(once, s)
		for _, d := range days {
			near[d] = append(near[d], s)
		}
	}
	slices.SortFunc(once, func(a, b session) int { return a.start.Compare(b.start) })
	return once, nil
}

// best finds the source that combined_day chose for the day of a session, which is the
// only place that knows the order of sources.
func best(metric, day string) string {
	return ` LEFT JOIN (SELECT c.day, c.source_id FROM combined_day c WHERE c.metric = '` + metric + `') best
			ON best.source_id = s.source_id AND best.day = ` + day
}

// same is true when two sessions share more than half of the shorter one.
func same(a, b session) bool {
	from, to := a.start, a.end
	if b.start.After(from) {
		from = b.start
	}
	if b.end.Before(to) {
		to = b.end
	}
	shorter := min(a.end.Sub(a.start), b.end.Sub(b.start))
	return to.Sub(from) > shorter/2
}

// input hashing

type hasher struct{ hash.Hash }

func (h hasher) number(n ...int) {
	for _, v := range n {
		_ = binary.Write(h, binary.LittleEndian, int64(v))
	}
}

func (h hasher) text(s string) {
	h.number(len(s))
	_, _ = h.Write([]byte(s))
}

// series adds the days of one metric and reports whether there are any.
func (h hasher) series(name string, s series, from, to int) bool {
	found := false
	buf := make([]byte, 0, 16*128)
	for d := from; d <= to; d++ {
		if v, ok := s[d]; ok {
			buf = binary.LittleEndian.AppendUint64(buf, uint64(d)) //nolint:gosec // only hashed
			buf = binary.LittleEndian.AppendUint64(buf, math.Float64bits(v))
			found = true
		}
	}
	if found {
		h.text(name)
		h.number(len(buf))
		_, _ = h.Write(buf)
	}
	return found
}

// months splits the past into calendar months. The results of a month depend on days from
// back days before it to ahead days after it. add hashes them and reports whether there
// are any, months without get no part.
func (in *input) months(back, ahead int, add func(h hasher, from, to int) bool, rows func(from, to int) []row) []part {
	var parts []part
	t := dateOf(in.first)
	for t = time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC); dayOf(t) <= in.last; t = t.AddDate(0, 1, 0) {
		first, last := dayOf(t), dayOf(t.AddDate(0, 1, 0))-1
		h := hasher{sha256.New()}
		if !add(h, first-back, min(last+ahead, in.last)) {
			continue
		}
		// The current month says what is missing as of yesterday, so it changes every day.
		if last+ahead >= in.last {
			h.number(in.last)
		}
		parts = append(parts, part{first, last, h.Sum(nil), func() []row { return rows(first, min(last, in.last)) }})
	}
	return parts
}

// latest is a single part for results that describe the present.
func (in *input) latest(add func(h hasher) bool, rows func() []row) []part {
	h := hasher{sha256.New()}
	if !add(h) {
		return nil
	}
	h.number(in.last)
	return []part{{in.last, in.last, h.Sum(nil), rows}}
}
