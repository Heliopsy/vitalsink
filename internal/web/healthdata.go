package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/insights"
	"github.com/heliopsy/vitalsink/internal/summary"
)

// metric says how a figure of the catalogue is named and written for people.
type metric struct {
	Name, Unit string
	Digits     int
	Page, Icon string
	Total      bool    // counted over the day, so today is not complete
	Divide     float64 // from the unit of the catalogue to the one shown
	Add        float64 // after that, for a scale with another zero
	Span       float64 // least height of the scale of its chart
	Sparse     bool    // not measured every day
	Steps      []float64
	Race       bool // minutes whose seconds matter
}

var metrics = map[string]metric{
	"sleep_duration":           {Name: "Time asleep", Page: "sleep", Icon: "sleep", Total: true, Steps: []float64{30, 60, 120, 180, 240}},
	"sleep_score":              {Name: "Sleep score", Unit: "points", Page: "sleep", Icon: "sleep", Span: 20},
	"resting_heart_rate":       {Name: "Resting pulse", Unit: "bpm", Page: "heart", Icon: "heart", Span: 12},
	"heart_rate":               {Name: "Pulse", Unit: "bpm", Page: "heart", Icon: "heart", Span: 20},
	"hrv_rmssd":                {Name: "HRV", Unit: "ms", Page: "heart", Icon: "wave", Span: 20},
	"hrv_sdnn":                 {Name: "HRV", Unit: "ms", Page: "heart", Icon: "wave", Span: 20},
	"vo2_max":                  {Name: "VO2 max", Digits: 1, Page: "heart", Icon: "heart", Span: 6, Sparse: true},
	"vo2_max_cycling":          {Name: "VO2 max, cycling", Digits: 1, Page: "heart", Icon: "heart", Span: 6, Sparse: true},
	"vo2_max_rowing":           {Name: "VO2 max, rowing", Digits: 1, Page: "heart", Icon: "heart", Span: 6, Sparse: true},
	"fitness_age":              {Name: "Fitness age", Unit: "years", Digits: 1, Page: "heart", Icon: "heart", Span: 6, Sparse: true},
	"hrv_week":                 {Name: "HRV over 7 nights", Unit: "ms", Page: "heart", Icon: "wave", Span: 20},
	"blood_pressure_systolic":  {Name: "Blood pressure, upper value", Unit: "mmHg", Page: "heart", Icon: "heart", Span: 40, Sparse: true},
	"blood_pressure_diastolic": {Name: "Blood pressure, lower value", Unit: "mmHg", Page: "heart", Icon: "heart", Span: 40, Sparse: true},
	"steps":                    {Name: "Steps", Page: "activity", Icon: "activity", Total: true},
	"distance":                 {Name: "Distance", Unit: "km", Digits: 1, Divide: 1000, Page: "activity", Icon: "activity", Total: true},
	"floors":                   {Name: "Floors", Page: "activity", Icon: "activity", Total: true},
	"active_energy":            {Name: "Active energy", Unit: "kcal", Page: "activity", Icon: "activity", Total: true},
	"moderate_activity":        {Name: "Moderate", Page: "activity", Icon: "activity", Total: true, Steps: []float64{15, 30, 60, 120}},
	"vigorous_activity":        {Name: "Vigorous", Page: "activity", Icon: "activity", Total: true, Steps: []float64{15, 30, 60, 120}},
	"workout_duration":         {Name: "Workout time", Page: "activity", Icon: "activity", Total: true, Steps: []float64{15, 30, 60, 120}},
	"readiness_score":          {Name: "Training readiness", Unit: "points", Page: "activity", Icon: "activity", Span: 40},
	"training_load":            {Name: "Load of the last days", Unit: "points", Page: "activity", Icon: "activity", Span: 100},
	"endurance_score":          {Name: "Endurance score", Unit: "points", Page: "activity", Icon: "activity", Span: 500},
	"recovery_time":            {Name: "Recovery time", Page: "activity", Icon: "activity", Steps: []float64{60, 120, 360, 720, 1440}},
	"race_time_5k":             {Name: "Possible time, 5 km", Page: "activity", Icon: "run", Race: true, Span: 2},
	"race_time_10k":            {Name: "Possible time, 10 km", Page: "activity", Icon: "run", Race: true, Span: 4},
	"race_time_half_marathon":  {Name: "Possible time, half marathon", Page: "activity", Icon: "run", Race: true, Span: 8},
	"race_time_marathon":       {Name: "Possible time, marathon", Page: "activity", Icon: "run", Race: true, Span: 16},
	"heat_acclimation":         {Name: "Used to heat", Unit: "%", Page: "activity", Icon: "drop", Span: 100},
	"resting_energy":           {Name: "Energy at rest", Unit: "kcal", Page: "activity", Icon: "activity", Total: true},
	"total_energy":             {Name: "Energy in all", Unit: "kcal", Page: "activity", Icon: "activity", Total: true},
	"sedentary_time":           {Name: "Sitting time", Page: "activity", Icon: "activity", Total: true, Steps: []float64{60, 120, 180, 240, 360}},
	"weight":                   {Name: "Weight", Unit: "kg", Digits: 1, Page: "body", Icon: "body", Span: 3, Sparse: true},
	"body_fat":                 {Name: "Body fat", Unit: "%", Digits: 1, Page: "body", Icon: "body", Span: 4, Sparse: true},
	"muscle_mass":              {Name: "Muscle mass", Unit: "kg", Digits: 1, Page: "body", Icon: "body", Span: 4, Sparse: true},
	"lean_mass":                {Name: "Lean mass", Unit: "kg", Digits: 1, Page: "body", Icon: "body", Span: 4, Sparse: true},
	"body_water":               {Name: "Body water", Unit: "%", Digits: 1, Page: "body", Icon: "body", Span: 4, Sparse: true},
	"bmi":                      {Name: "BMI", Digits: 1, Page: "body", Icon: "body", Span: 2, Sparse: true},
	"bone_mass":                {Name: "Bone mass", Unit: "kg", Digits: 1, Page: "body", Icon: "body", Span: 1, Sparse: true},
	"height":                   {Name: "Height", Unit: "m", Digits: 2, Page: "body", Icon: "body", Span: 0.1, Sparse: true},
	"oxygen_saturation":        {Name: "Blood oxygen", Unit: "%", Digits: 1, Page: "body", Icon: "drop", Span: 6},
	"respiratory_rate":         {Name: "Breathing rate", Unit: "a minute", Digits: 1, Page: "body", Icon: "wave", Span: 5},
	"body_temperature":         {Name: "Body temperature", Unit: "°C", Digits: 1, Page: "body", Icon: "drop", Span: 2, Sparse: true},
	"skin_temperature_change":  {Name: "Skin temperature change", Unit: "°C", Digits: 1, Page: "body", Icon: "drop", Span: 2},
	"blood_glucose":            {Name: "Blood glucose", Unit: "mmol/L", Digits: 1, Page: "body", Icon: "drop", Span: 4, Sparse: true},
	"stress":                   {Name: "Stress", Unit: "points", Page: "body", Icon: "wave", Span: 30},
	"body_battery":             {Name: "Body Battery", Unit: "points", Page: "body", Icon: "wave", Span: 40},
	"body_battery_wake":        {Name: "Body Battery after waking up", Unit: "points", Page: "body", Icon: "wave", Span: 40},
	"stress_rest":              {Name: "Rest, no stress", Page: "body", Icon: "wave", Total: true, Steps: []float64{60, 120, 180, 240, 360, 480}},
	"stress_low":               {Name: "Low stress", Page: "body", Icon: "wave", Total: true, Steps: []float64{60, 120, 180, 240}},
	"stress_medium":            {Name: "Medium stress", Page: "body", Icon: "wave", Total: true, Steps: []float64{60, 120, 180, 240}},
	"stress_high":              {Name: "High stress", Page: "body", Icon: "wave", Total: true, Steps: []float64{60, 120, 180, 240}},
	"hydration":                {Name: "Drinks", Unit: "L", Digits: 1, Divide: 1000, Page: "body", Icon: "drop", Total: true},
}

// minutes reports whether the figure is a length of time.
func (m metric) minutes() bool { return m.Steps != nil }

func (m metric) shown(v float64) float64 { return m.size(v) + m.Add }

// size is for differences, which have no zero point.
func (m metric) size(v float64) float64 {
	if m.Divide != 0 {
		return v / m.Divide
	}
	return v
}

// plain writes a value without its unit, format with it.
func (m metric) plain(v float64) string {
	if m.minutes() {
		return duration(v)
	}
	if m.Race {
		return raceTime(v)
	}
	return number(m.shown(v), m.Digits)
}

func (m metric) format(v float64) string {
	return m.plain(v) + m.ending()
}

func (m metric) ending() string {
	if m.Unit == "%" || m.Unit == "" {
		return m.Unit
	}
	return " " + m.Unit
}

func (m metric) axis(v, most float64) string {
	if m.minutes() {
		return hours(v)
	}
	if m.Race {
		return raceTime(v)
	}
	return short(v, most)
}

// about writes the size of a change with two digits that count.
func (m metric) about(v float64) string {
	v = math.Abs(v)
	if m.minutes() {
		return duration(max(v, 1))
	}
	if m.Race {
		return raceTime(v)
	}
	v = m.size(v)
	digits := 0
	if v > 0 {
		digits = max(1-int(math.Floor(math.Log10(v))), 0)
		// One digit more than the metric is measured with is the most that makes sense.
		digits = min(digits, m.Digits+1)
		p := math.Pow10(max(digits, 0))
		if v >= 100 {
			p = math.Pow10(1 - int(math.Floor(math.Log10(v))))
		}
		v = math.Round(v*p) / p
	}
	s := number(v, digits)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s + m.ending()
}

// query reads for one page. Days are counted from today: 0 is today, -1 yesterday.
type query struct {
	ctx   context.Context
	tx    pgx.Tx
	today time.Time // the date of the person, as midnight UTC, or the earlier day that is shown
	zone  *time.Location
	past  bool // today is an earlier day and over
	show  region
}

func newQuery(ctx context.Context, tx pgx.Tx, v visitor) query {
	zone := v.location()
	y, m, d := time.Now().In(zone).Date()
	return query{ctx, tx, time.Date(y, m, d, 0, 0, 0, 0, time.UTC), zone, false, v.show}
}

// on moves the query to an earlier day, as if that day had just ended. All else is counted
// from there, so nothing later can be read. A day that cannot be leaves today.
func (q query) on(text string) query {
	day, err := time.Parse(time.DateOnly, text)
	if err != nil || !day.Before(q.today) || day.Year() < 1970 {
		return q
	}
	q.today, q.past = day, true
	return q
}

// unfinished reports whether the figure still grows.
func (q query) unfinished(m metric, day int) bool { return day == 0 && !q.past && m.growing() }

func (q query) date(day int) time.Time { return q.today.AddDate(0, 0, day) }

type figure struct{ Value, Min, Max float64 }

type days map[int]figure

func (d days) value(day int) float64 {
	if f, ok := d[day]; ok {
		return f.Value
	}
	return none
}

// daily returns the figures of the source that is shown for each day.
func (q query) daily(from, to int, names ...string) (map[string]days, error) {
	rows, _ := q.tx.Query(q.ctx, `SELECT metric, day - $1::date, coalesce(avg, sum), coalesce(min, sum), coalesce(max, sum)
		FROM combined_day WHERE metric = ANY($2) AND day BETWEEN $3::date AND $4::date`, q.today, names, q.date(from), q.date(to))
	out := map[string]days{}
	for _, n := range names {
		out[n] = days{}
	}
	var name string
	var day int
	var f figure
	_, err := pgx.ForEachRow(rows, []any{&name, &day, &f.Value, &f.Min, &f.Max}, func() error {
		out[name][day] = f
		return nil
	})
	return out, err
}

// latest returns the last day with data of each metric.
func (q query) latest(names ...string) (map[string]int, error) {
	rows, _ := q.tx.Query(q.ctx, `SELECT m.name, x.day - $1::date FROM metric m CROSS JOIN LATERAL (
			SELECT day FROM summary s WHERE s.metric_id = m.id AND s.hour_at IS NULL AND s.day <= $1::date ORDER BY day DESC LIMIT 1) x
		WHERE m.name = ANY($2)`, q.today, names)
	out := map[string]int{}
	var name string
	var day int
	_, err := pgx.ForEachRow(rows, []any{&name, &day}, func() error {
		out[name] = day
		return nil
	})
	return out, err
}

// earliest returns the first day with data of any of the metrics.
func (q query) earliest(names ...string) (day int, found bool, err error) {
	var first *int
	err = q.tx.QueryRow(q.ctx, `SELECT min(x.day) - $1::date FROM metric m CROSS JOIN LATERAL (
			SELECT day FROM summary s WHERE s.metric_id = m.id AND s.hour_at IS NULL ORDER BY day LIMIT 1) x
		WHERE m.name = ANY($2)`, q.today, names).Scan(&first)
	if err != nil || first == nil {
		return 0, false, err
	}
	return *first, true, nil
}

// usual is the normal range of one metric, from the insight of that name.
type usual struct {
	Low, Median, High float64
	Missing           int // more days needed until there is one
}

// normal returns the range that belongs to each day, calculated from the 30 days before it.
func (q query) normal(from, to int, names ...string) (map[string]map[int]usual, error) {
	rows, _ := q.tx.Query(q.ctx, `SELECT subject, day - $1::date, (r->>'low')::float8, (r->>'median')::float8, (r->>'high')::float8, coalesce((r->>'missing_days')::int, 0)
		FROM (SELECT subject, day, result->'days_30' AS r FROM insight
			WHERE name = 'normal_range' AND subject = ANY($2) AND day BETWEEN $3::date AND $4::date) x`, q.today, names, q.date(from), q.date(to))
	out := map[string]map[int]usual{}
	for _, n := range names {
		out[n] = map[int]usual{}
	}
	var name string
	var day int
	var low, median, high *float64
	var u usual
	_, err := pgx.ForEachRow(rows, []any{&name, &day, &low, &median, &high, &u.Missing}, func() error {
		if low != nil && median != nil && high != nil {
			u.Low, u.Median, u.High = *low, *median, *high
			out[name][day] = u
		} else if u.Missing > 0 {
			out[name][day] = usual{Low: none, Median: none, High: none, Missing: u.Missing}
		}
		return nil
	})
	return out, err
}

// trends returns the change per week of the metrics with a clear direction.
func (q query) trends() (map[string]float64, error) {
	if q.past {
		return nil, nil // only the present one is stored
	}
	rows, _ := q.tx.Query(q.ctx, `SELECT subject, (result->>'per_week')::float8 FROM insight
		WHERE name = 'trend' AND day > $1::date - 4 AND result->>'direction' IN ('rising', 'falling') AND result->>'per_week' IS NOT NULL
		ORDER BY day`, q.today)
	out := map[string]float64{}
	var name string
	var v float64
	_, err := pgx.ForEachRow(rows, []any{&name, &v}, func() error {
		out[name] = v
		return nil
	})
	return out, err
}

func (m metric) trend(perWeek float64) string {
	word := "Falling"
	if perWeek > 0 {
		word = "Rising"
	}
	return fmt.Sprintf("%s over the last 12 weeks, by about %s a week.", word, m.about(perWeek))
}

type unusual struct {
	Metric        string
	Day           int
	Value, Median float64
	High          bool
}

func (q query) unusual(from int) ([]unusual, error) {
	rows, _ := q.tx.Query(q.ctx, `SELECT subject, day - $1::date, (result->>'value')::float8, (result->>'median')::float8, result->>'direction' = 'high'
		FROM insight WHERE name = 'unusual_days' AND day BETWEEN $2::date AND $1::date AND result ? 'direction' ORDER BY day DESC`, q.today, q.date(from))
	return pgx.CollectRows(rows, pgx.RowToStructByPos[unusual])
}

// session is a night or a workout. The times are what the clock of the person showed.
type session struct {
	ID         int64
	Source     int64
	Activity   string
	Day        int
	From, To   time.Time
	Start, End time.Time
	Curve      bool
	Totals     map[string]float64
	Stages     map[string]float64 // minutes
}

func (s session) minutes() float64 { return s.End.Sub(s.Start).Minutes() }

const localTimes = `CASE WHEN s.offset_minutes IS NULL THEN s.start_at AT TIME ZONE t.time_zone ELSE s.start_at AT TIME ZONE 'UTC' + s.offset_minutes * interval '1 minute' END,
	CASE WHEN s.offset_minutes IS NULL THEN s.end_at AT TIME ZONE t.time_zone ELSE s.end_at AT TIME ZONE 'UTC' + s.offset_minutes * interval '1 minute' END`

// once removes what a second device recorded of the same night or workout. The first one
// stays, so sort by preference before. The rule is the one of the insights.
func once(all []session) []session {
	out := all[:0:0]
	near := map[int][]session{}
	for _, s := range all {
		same := func(o session) bool {
			shorter := min(s.End.Sub(s.Start), o.End.Sub(o.Start))
			from, to := s.Start, s.End
			if o.Start.After(from) {
				from = o.Start
			}
			if o.End.Before(to) {
				to = o.End
			}
			return to.Sub(from) > shorter/2
		}
		if slices.ContainsFunc(near[s.Day-1], same) || slices.ContainsFunc(near[s.Day], same) || slices.ContainsFunc(near[s.Day+1], same) {
			continue
		}
		near[s.Day] = append(near[s.Day], s)
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b session) int { return b.Start.Compare(a.Start) })
	return out
}

// byPreference sorts what several sources recorded: with a pulse curve first, then from the
// source that is shown for the day, then the longer one. This is not part of the queries,
// because PostgreSQL expects too few sessions and would search the days again for each.
func (q query) byPreference(list []session, metric string, from, to int) error {
	rows, _ := q.tx.Query(q.ctx, "SELECT day - $1::date, source_id FROM combined_day WHERE metric = $2 AND day BETWEEN $3::date AND $4::date",
		q.today, metric, q.date(from), q.date(to))
	shown := map[int]int64{}
	var day int
	var source int64
	if _, err := pgx.ForEachRow(rows, []any{&day, &source}, func() error {
		shown[day] = source
		return nil
	}); err != nil {
		return err
	}
	last := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	slices.SortFunc(list, func(a, b session) int {
		return cmp.Or(last(!a.Curve)-last(!b.Curve), last(shown[a.Day] != a.Source)-last(shown[b.Day] != b.Source),
			cmp.Compare(a.Source, b.Source), cmp.Compare(b.minutes(), a.minutes()), cmp.Compare(a.ID, b.ID))
	})
	return nil
}

// nights returns the sleep that ended on the given days, naps included, newest first.
func (q query) nights(from, to int) ([]session, error) {
	const day = "local_day(s.end_at, s.offset_minutes, t.time_zone)"
	rows, _ := q.tx.Query(q.ctx, `SELECT s.id, s.source_id, `+day+` - $1::date, `+localTimes+`, s.start_at, s.end_at, s.details->'totals', g.names, g.minutes
		FROM session s JOIN tenant t ON t.id = s.tenant_id
		CROSS JOIN LATERAL (SELECT array_agg(stage) AS names, array_agg(m) AS minutes FROM (
			SELECT stage, sum(extract(epoch FROM end_at - start_at))::float8 / 60 AS m FROM session_stage g
			WHERE g.tenant_id = s.tenant_id AND g.session_id = s.id AND g.deleted_at IS NULL GROUP BY stage) x) g
		WHERE s.kind = 'sleep' AND s.deleted_at IS NULL AND s.end_at > $2::date - 1 AND s.end_at < $3::date + 2 AND `+day+` BETWEEN $2::date AND $3::date`, q.today, q.date(from), q.date(to))
	all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (s session, err error) {
		var totals []byte
		var names []string
		var minutes []float64
		if err := r.Scan(&s.ID, &s.Source, &s.Day, &s.From, &s.To, &s.Start, &s.End, &totals, &names, &minutes); err != nil {
			return s, err
		}
		s.Totals, s.Stages = numbers(totals), map[string]float64{}
		for i, n := range names {
			s.Stages[n] = minutes[i]
		}
		if len(names) == 0 {
			// Some sources give the sum of each stage but not when it was.
			for _, n := range []string{"deep", "light", "rem", "awake"} {
				if v, ok := s.Totals[n+"_s"]; ok {
					s.Stages[n] = v / 60
				}
			}
		}
		return s, nil
	})
	if err == nil {
		err = q.byPreference(all, "sleep_duration", from, to)
	}
	return once(all), err
}

// numbers reads the totals of a session. A source could send anything, so all but numbers is left out.
func numbers(body []byte) map[string]float64 {
	var all map[string]any
	out := map[string]float64{}
	if json.Unmarshal(body, &all) != nil {
		return out
	}
	for k, v := range all {
		if f, ok := v.(float64); ok {
			out[k] = f
		}
	}
	return out
}

// raceTime writes minutes as a stopwatch does: 24:05 or 1:52:30.
func raceTime(minutes float64) string {
	s := int(math.Round(minutes * 60))
	if s < 3600 {
		return fmt.Sprintf("%d:%02d", s/60, s%60)
	}
	return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
}

type stagePart struct {
	Stage         string
	From, Minutes float64 // from the start of the night
}

// stages returns when each stage was. Garmin gives a key only the sums, and its file has the
// rest. Two devices never agree on the start and the end of a night to the minute, so a night
// for which both are the same is the same recording.
func (q query) stages(id int64) ([]stagePart, error) {
	rows, _ := q.tx.Query(q.ctx, `SELECT g.stage, extract(epoch FROM g.start_at - s.start_at)::float8 / 60, extract(epoch FROM g.end_at - g.start_at)::float8 / 60
		FROM session s JOIN session_stage g ON g.tenant_id = s.tenant_id AND g.session_id = (
			SELECT c.id FROM session c WHERE c.tenant_id = s.tenant_id AND c.kind = 'sleep' AND c.deleted_at IS NULL
				AND c.start_at BETWEEN s.start_at - interval '1 minute' AND s.start_at + interval '1 minute'
				AND c.end_at BETWEEN s.end_at - interval '1 minute' AND s.end_at + interval '1 minute'
				AND EXISTS (SELECT FROM session_stage x WHERE x.tenant_id = c.tenant_id AND x.session_id = c.id AND x.deleted_at IS NULL)
			ORDER BY c.id <> s.id, c.id LIMIT 1)
		WHERE s.id = $1 AND g.deleted_at IS NULL ORDER BY g.start_at`, id)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[stagePart])
}

// workouts returns those that started on the given days, newest first, without their totals:
// these are stored together with the curve and slow to read.
func (q query) workouts(from, to int) ([]session, error) {
	all, err := q.recorded(from, to)
	return once(all), err
}

// recorded returns what every device recorded, the one to show first.
func (q query) recorded(from, to int) ([]session, error) {
	const day = "local_day(s.start_at, s.offset_minutes, t.time_zone)"
	rows, _ := q.tx.Query(q.ctx, `SELECT s.id, s.source_id, coalesce(s.activity, ''), `+day+` - $1::date, `+localTimes+`, s.start_at, s.end_at,
			coalesce(cardinality(h.seconds), 0) > 0 AND h.source_id IS NULL AS curve
		FROM session s JOIN tenant t ON t.id = s.tenant_id
		LEFT JOIN workout_heart_rate h ON h.tenant_id = s.tenant_id AND h.session_id = s.id
		WHERE s.kind = 'workout' AND s.deleted_at IS NULL AND s.start_at > $2::date - 1 AND s.start_at < $3::date + 2 AND `+day+` BETWEEN $2::date AND $3::date`, q.today, q.date(from), q.date(to))
	all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (s session, err error) {
		return s, r.Scan(&s.ID, &s.Source, &s.Activity, &s.Day, &s.From, &s.To, &s.Start, &s.End, &s.Curve)
	})
	if err == nil {
		err = q.byPreference(all, "workout_duration", from, to)
	}
	return all, err
}

func (q query) addTotals(list []session) error {
	ids := []int64{}
	for _, s := range list {
		ids = append(ids, s.ID)
	}
	rows, _ := q.tx.Query(q.ctx, `SELECT s.id, s.details->'totals', `+pulseFigures+`
		FROM session s LEFT JOIN workout_heart_rate h ON h.tenant_id = s.tenant_id AND h.session_id = s.id WHERE s.id = ANY($1)`, ids)
	totals := map[int64]map[string]float64{}
	var id int64
	var body []byte
	var average, highest float64
	_, err := pgx.ForEachRow(rows, []any{&id, &body, &average, &highest}, func() error {
		totals[id] = withPulse(numbers(body), average, highest)
		return nil
	})
	for i := range list {
		list[i].Totals = totals[list[i].ID]
	}
	return err
}

// pulseFigures are the average and highest pulse of a workout, 0 if nothing measured it.
const pulseFigures = `coalesce((SELECT sum(i * x) / nullif(sum(x), 0) FROM unnest(h.seconds) WITH ORDINALITY u (x, i)), 0)::float8,
	coalesce((SELECT max(i) FROM unnest(h.seconds) WITH ORDINALITY u (x, i) WHERE x > 0), 0)::float8`

// withPulse adds what the source did not send itself.
func withPulse(totals map[string]float64, average, highest float64) map[string]float64 {
	if totals["avg_hr"] <= 0 && average > 0 {
		totals["avg_hr"] = average
	}
	if totals["max_hr"] <= 0 && highest > 0 {
		totals["max_hr"] = highest
	}
	return totals
}

type moment struct {
	T     *float64 `json:"t"`
	HR    *float64 `json:"hr"`
	Speed *float64 `json:"speed"`
	Alt   *float64 `json:"alt"`
	Lat   *float64 `json:"lat"`
	Lon   *float64 `json:"lon"`
}

type workout struct {
	session
	Device string
	Pulse  string // the device whose pulse stands in, empty for its own
	Points []moment
	Zones  []float64 // minutes in zones 1 to 5
	MaxHR  int
}

// workout returns false if the person has no workout with this id.
func (q query) workout(id int64) (w workout, ok bool, err error) {
	var totals, points, zones []byte
	var o, other summary.Source
	var average, highest float64
	err = q.tx.QueryRow(q.ctx, `SELECT s.id, coalesce(s.activity, ''), local_day(s.start_at, s.offset_minutes, t.time_zone) - $2::date, `+localTimes+`, s.start_at, s.end_at,
			o.provider, o.device, o.app, s.details->'totals', s.details->'curve',
			(SELECT i.result FROM insight i WHERE i.name = 'workout_zones' AND i.subject = s.id::text ORDER BY i.day DESC LIMIT 1),
			`+pulseFigures+`, coalesce(p.id, 0), coalesce(p.provider, ''), coalesce(p.device, ''), coalesce(p.app, '')
		FROM session s JOIN tenant t ON t.id = s.tenant_id JOIN source o ON o.tenant_id = s.tenant_id AND o.id = s.source_id
		LEFT JOIN workout_heart_rate h ON h.tenant_id = s.tenant_id AND h.session_id = s.id
		LEFT JOIN source p ON p.tenant_id = h.tenant_id AND p.id = h.source_id
		WHERE s.id = $1 AND s.kind = 'workout' AND s.deleted_at IS NULL`, id, q.today).
		Scan(&w.ID, &w.Activity, &w.Day, &w.From, &w.To, &w.Start, &w.End, &o.Provider, &o.Device, &o.App, &totals, &points, &zones,
			&average, &highest, &other.ID, &other.Provider, &other.Device, &other.App)
	if errors.Is(err, pgx.ErrNoRows) {
		return w, false, nil
	}
	if err != nil {
		return w, false, err
	}
	names, err := phones(q.ctx, q.tx)
	if err != nil {
		return w, false, err
	}
	w.Totals, w.Device = withPulse(numbers(totals), average, highest), names.short(o)
	// A curve in an unknown form is shown as no curve.
	if json.Unmarshal(points, &w.Points) != nil {
		w.Points = nil
	}
	if other.ID != 0 {
		w.Pulse = names.short(other)
		pulse, err := q.pulseOf(other.ID, w.Start, w.End)
		if err != nil {
			return w, false, err
		}
		w.Points = append(w.Points, pulse...)
	}
	w.Points = slices.DeleteFunc(w.Points, func(p moment) bool { return p.T == nil || *p.T < 0 })
	slices.SortStableFunc(w.Points, func(a, b moment) int { return cmp.Compare(*a.T, *b.T) })
	var z struct {
		Max     int       `json:"max_heart_rate"`
		Minutes []float64 `json:"zone_min"`
	}
	if json.Unmarshal(zones, &z) == nil && len(z.Minutes) == 5 {
		w.Zones, w.MaxHR = z.Minutes, z.Max
	}
	return w, true, nil
}

// pulseOf returns what a source measured between two times.
func (q query) pulseOf(source int64, from, to time.Time) ([]moment, error) {
	rows, _ := q.tx.Query(q.ctx, insights.PulseReadings, from, to)
	var out []moment
	var id int64
	var at, rate float64
	_, err := pgx.ForEachRow(rows, []any{&id, &at, &rate}, func() error {
		if id == source {
			t, hr := at, rate
			out = append(out, moment{T: &t, HR: &hr})
		}
		return nil
	})
	return out, err
}

// problems returns what stops new data from arriving, in short sentences.
func (q query) problems() ([]string, error) {
	now := time.Now()
	list, err := supplies(q.ctx, q.tx, visitor{TimeZone: q.zone.String(), show: q.show}, now)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, s := range list {
		switch {
		case !s.Stale || s.Old:
		case s.Daily:
			out = append(out, stop(fmt.Sprintf("Nothing new from %s since %s", s.Name, q.show.longDay(s.Last))))
		default:
			out = append(out, fmt.Sprintf("%s is silent, its last data came %s.", s.Name, ago(now.Sub(s.Last))))
		}
	}
	var paused bool
	var ends time.Time
	err = q.tx.QueryRow(q.ctx, "SELECT paused, key_expires_at FROM garmin_account").Scan(&paused, &ends)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return nil, err
	case !ends.After(time.Now()):
		out = append(out, "The Garmin key has ended.")
	case paused:
		out = append(out, "Garmin is paused until you enter a new key.")
	case time.Until(ends) < 14*24*time.Hour:
		left := int(math.Ceil(time.Until(ends).Hours() / 24))
		out = append(out, "The Garmin key ends in "+plural(left, "day")+".")
	}
	return out, nil
}

func plural(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return strconv.Itoa(n) + " " + word
}

// state says whether there is any data up to the day, before it, or data that waits for its
// first summary.
func (q query) state() (some, before, waiting bool, err error) {
	err = q.tx.QueryRow(q.ctx, `SELECT b OR EXISTS (SELECT FROM summary WHERE hour_at IS NULL AND day = $1) OR EXISTS (
			SELECT FROM session s JOIN tenant t ON t.id = s.tenant_id
			WHERE s.deleted_at IS NULL AND local_day(s.start_at, s.offset_minutes, t.time_zone) <= $1), b,
		EXISTS (SELECT FROM dirty_period) FROM (SELECT EXISTS (SELECT FROM summary WHERE hour_at IS NULL AND day < $1) AS b) x`, q.today).Scan(&some, &before, &waiting)
	return some, before, waiting, err
}
