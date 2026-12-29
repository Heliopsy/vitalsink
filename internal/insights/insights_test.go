package insights

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

// Everything below happens on this Tuesday, so the last full day is Monday 2026-06-15 and
// the last full week starts on 2026-06-08.
var now = time.Date(2026, 6, 16, 10, 0, 0, 0, time.UTC)

const yesterday = "2026-06-15"

// person inserts rows as the owner and calculates as the service.
type person struct {
	testing.TB
	owner, app, admin *pgxpool.Pool
	id, name          string
}

func setup(t testing.TB) person {
	t.Helper()
	tt, ok := t.(*testing.T)
	if !ok {
		t.Fatal("needs a test")
	}
	tt.Parallel()
	d := testdb.New(tt)
	return person{TB: t, owner: testdb.Pool(tt, d.OwnerURL), app: testdb.Pool(tt, d.AppURL), admin: testdb.Pool(tt, d.AdminURL)}.person("anna")
}

func (p person) person(name string) person {
	p.Helper()
	p.name = name
	p.scan("INSERT INTO tenant (name, time_zone) VALUES ($1, 'Europe/Berlin') RETURNING id::text", []any{name}, &p.id)
	return p
}

func (p person) exec(sql string, args ...any) {
	p.Helper()
	if _, err := p.owner.Exec(p.Context(), sql, args...); err != nil {
		p.Fatalf("%s: %v", sql, err)
	}
}

func (p person) scan(sql string, args []any, to ...any) {
	p.Helper()
	if err := p.owner.QueryRow(p.Context(), sql, args...).Scan(to...); err != nil {
		p.Fatalf("%s: %v", sql, err)
	}
}

func (p person) source(device string) (id int64) {
	p.Helper()
	p.scan("INSERT INTO source (tenant_id, provider, device) VALUES ($1, 'test', $2) RETURNING id", []any{p.id, device}, &id)
	return id
}

// daily stores the summaries of days that end with last. NaN is a day without data.
func (p person) daily(source int64, metric, last string, values []float64) {
	p.Helper()
	end, err := time.Parse(time.DateOnly, last)
	if err != nil {
		p.Fatal(err)
	}
	var days []time.Time
	var kept []float64
	for i, v := range values {
		if !math.IsNaN(v) {
			days, kept = append(days, end.AddDate(0, 0, i-len(values)+1)), append(kept, v)
		}
	}
	p.exec(`INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
		SELECT $1, $2, m.id, d, v, 1 FROM metric m, unnest($4::date[], $5::float8[]) u (d, v) WHERE m.name = $3
		ON CONFLICT (tenant_id, metric_id, day, source_id, hour_at) DO UPDATE SET sum = excluded.sum`, p.id, source, metric, days, kept)
}

func (p person) session(source int64, kind string, start time.Time, length time.Duration, details any) (id int64) {
	p.Helper()
	p.scan(`INSERT INTO session (tenant_id, source_id, kind, activity, start_at, end_at, details, record_id, record_version)
		VALUES ($1, $2, $3, 'running', $4, $5, $6, gen_random_uuid()::text, now()) RETURNING id`,
		[]any{p.id, source, kind, start, start.Add(length), details}, &id)
	return id
}

func (p person) run() {
	p.Helper()
	if err := run(p.Context(), p.app, now); err != nil {
		p.Fatal(err)
	}
}

// results returns the insights of one name by "subject day", as the service sees them.
func (p person) results(name string) map[string]map[string]any {
	p.Helper()
	out := map[string]map[string]any{}
	err := db.InTenant(p.Context(), p.app, p.id, func(tx pgx.Tx) error {
		rows, _ := tx.Query(p.Context(), "SELECT subject || ' ' || day, result FROM insight WHERE name = $1", name)
		var key string
		var result []byte
		_, err := pgx.ForEachRow(rows, []any{&key, &result}, func() error {
			var r map[string]any
			err := json.Unmarshal(result, &r)
			out[key] = r
			return err
		})
		return err
	})
	if err != nil {
		p.Fatal(err)
	}
	return out
}

// want compares some fields of one result. An empty value means that the field is absent.
func (p person) want(all map[string]map[string]any, key string, fields ...string) {
	p.Helper()
	r, ok := all[key]
	if !ok {
		p.Errorf("no result %q", key)
		return
	}
	for _, f := range fields {
		path, want, _ := strings.Cut(f, "=")
		var v any = r
		for name := range strings.SplitSeq(path, ".") {
			m, _ := v.(map[string]any)
			v = m[name]
		}
		got := ""
		if v != nil {
			b, _ := json.Marshal(v)
			got = strings.Trim(string(b), `"`)
		}
		if got != want {
			p.Errorf("%s: %s is %q, want %q", key, path, got, want)
		}
	}
}

func keys(m map[string]map[string]any) []string {
	var k []string
	for key := range m {
		k = append(k, key)
	}
	slices.Sort(k)
	return k
}

// cycle repeats 58, 59, 60, 61, 62.
func cycle(n int) []float64 {
	v := make([]float64, n)
	for i := range v {
		v[i] = float64(58 + i%5)
	}
	return v
}

func noise(seed uint64, n int, mean, spread float64) []float64 {
	r := rand.New(rand.NewPCG(seed, 0)) //nolint:gosec // must be repeatable, not secret
	v := make([]float64, n)
	for i := range v {
		v[i] = mean + spread*r.NormFloat64()
	}
	return v
}

// spec: insights/Normal range, trends and unusual days
func TestNormalRangeAndUnusualDays(t *testing.T) {
	p := setup(t)
	s := p.source("watch")
	rates := cycle(120)
	rates[119-20], rates[119-40] = 75, 45 // 2026-05-26 and 2026-05-06
	p.daily(s, "resting_heart_rate", yesterday, rates)
	p.daily(s, "weight", yesterday, []float64{80, 81, 80, 82, 81, 80, 81, 82, 80, 81})
	p.daily(s, "steps", "2026-06-10", []float64{4000, 5000})
	// Today is not over, however strange it looks.
	p.daily(s, "resting_heart_rate", "2026-06-16", []float64{190})
	p.run()

	usual := p.results("normal_range")
	// Both outliers are in the 90 days, and neither moves the middle or the range.
	p.want(usual, "resting_heart_rate 2026-06-15", "value=62", "days_30.median=60", "days_30.low=58", "days_30.high=62",
		"days_90.median=60", "days_90.low=58", "days_90.high=62", "days_90.days=90")
	// The first day has nothing to compare with, the 15th has 14 days.
	p.want(usual, "resting_heart_rate 2026-02-16", "days_30.missing_days=14", "days_90.missing_days=30", "days_30.median=")
	p.want(usual, "resting_heart_rate 2026-03-02", "days_30.days=14", "days_30.median=60", "days_90.missing_days=16")
	p.want(usual, "weight 2026-06-15", "days_30.missing_days=5", "days_30.low=", "days_90.missing_days=21")
	p.want(usual, "steps 2026-06-15", "value=", "days_30.missing_days=12")
	if _, ok := usual["resting_heart_rate 2026-06-16"]; ok {
		t.Error("today was used")
	}

	unusual := p.results("unusual_days")
	if got, want := keys(unusual), []string{"resting_heart_rate 2026-05-06", "resting_heart_rate 2026-05-26",
		"steps 2026-06-15", "weight 2026-06-15"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	// The MAD of the cycle is 1.
	p.want(unusual, "resting_heart_rate 2026-05-26", "direction=high", "median=60", "score=10.118", "window=90")
	p.want(unusual, "resting_heart_rate 2026-05-06", "direction=low", "value=45")
	p.want(unusual, "weight 2026-06-15", "missing_days=5", "value=")
}

// spec: insights/Normal range, trends and unusual days
func TestTrends(t *testing.T) {
	p := setup(t)
	s := p.source("watch")
	up, down := noise(1, 100, 0, 0.3), noise(2, 100, 0, 0.3)
	for i := range up {
		up[i] += 50 + float64(i)/7*0.5
		down[i] += 80 - float64(i)/7*0.2
	}
	up[40], up[60], up[90] = 500, 500, 0
	p.daily(s, "hrv_rmssd", yesterday, up)
	p.daily(s, "weight", yesterday, down)
	p.daily(s, "steps", yesterday, noise(3, 100, 8000, 2000))
	p.daily(s, "stress", yesterday, noise(4, 100, 30, 5))
	p.daily(s, "respiratory_rate", yesterday, noise(5, 36, 14, 1)) // five full weeks and a day
	p.run()
	got := p.results("trend")
	p.want(got, "hrv_rmssd 2026-06-15", "direction=rising", "weeks=12")
	p.want(got, "weight 2026-06-15", "direction=falling")
	near(t, "rise per week", got["hrv_rmssd 2026-06-15"]["per_week"].(float64), 0.5, 0.06)
	near(t, "fall per week", got["weight 2026-06-15"]["per_week"].(float64), -0.2, 0.06)
	p.want(got, "steps 2026-06-15", "direction=none", "per_week=")
	p.want(got, "stress 2026-06-15", "direction=none", "per_week=")
	p.want(got, "respiratory_rate 2026-06-15", "missing_weeks=5", "direction=", "per_week=")
}

// spec: insights/Links between metrics
func TestLinks(t *testing.T) {
	p := setup(t)
	s := p.source("watch")
	sleep := noise(1, 180, 420, 50)
	rate, extra := noise(2, 180, 0, 1), noise(3, 180, 0, 1)
	energy := noise(4, 180, 500, 100)
	hrv := make([]float64, 180)
	for i := range sleep {
		rate[i] += 60 - (sleep[i]-420)/50*1.5 // less sleep, higher rate on the same day
		hrv[i] = 50 + extra[i]
		if i > 0 {
			hrv[i] -= (energy[i-1] - 500) / 100 * 1.5 // seen one day later
		}
	}
	rate[100], sleep[50] = 180, 5 // outliers do not matter to ranks
	p.daily(s, "sleep_duration", yesterday, sleep)
	p.daily(s, "resting_heart_rate", yesterday, rate)
	p.daily(s, "hrv_rmssd", yesterday, hrv)
	p.daily(s, "active_energy", yesterday, energy)
	p.daily(s, "steps", yesterday, noise(5, 180, 8000, 2000))
	p.daily(s, "stress", yesterday, noise(6, 41, 30, 5))
	p.run()
	got := p.results("links")
	p.want(got, "sleep_duration/resting_heart_rate 2026-06-15", "link=true", "days=180", "days_later=0")
	p.want(got, "active_energy/hrv_rmssd 2026-06-15", "link=true", "days=179", "days_later=1")
	for _, key := range []string{"sleep_duration/resting_heart_rate 2026-06-15", "active_energy/hrv_rmssd 2026-06-15"} {
		if rho := got[key]["rho"].(float64); rho > -0.7 || rho < -0.9 {
			t.Errorf("%s: rho is %v, planted was about -0.8", key, rho)
		}
	}
	for _, noise := range []string{"sleep_duration/hrv_rmssd", "sleep_duration/steps", "steps/sleep_duration",
		"active_energy/resting_heart_rate", "active_energy/sleep_duration"} {
		p.want(got, noise+" 2026-06-15", "link=false", "rho=", "p=")
	}
	p.want(got, "sleep_duration/stress 2026-06-15", "missing_days=19", "days=41", "link=", "rho=")
	if len(got) != len(pairs) {
		t.Errorf("got %d pairs", len(got))
	}
}

// curve has one value every five seconds: ten minutes for each rate.
func curve(rates ...int) string {
	var b strings.Builder
	for i := range len(rates)*120 + 1 {
		fmt.Fprintf(&b, `,{"t":%d,"hr":%d,"speed":2.5}`, i*5, rates[min(i/120, len(rates)-1)])
	}
	return `{"curve":[` + b.String()[1:] + `],"totals":{"distance_m":5000}}`
}

func utc(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", s)
	if err != nil {
		panic(err)
	}
	return t
}

// spec: insights/Workout and sleep insights
func TestWorkouts(t *testing.T) {
	p := setup(t)
	phone, watch := p.source("phone"), p.source("watch")
	p.daily(watch, "steps", yesterday, noise(1, 60, 8000, 100))
	// With a maximum of 200: below, zones 1 to 5 and the edges between them.
	run1 := p.session(watch, "workout", utc("2026-06-09 16:00"), time.Hour, curve(99, 100, 120, 140, 160, 180))
	// The phone knows the same run and comes first, but has no heart rate.
	p.session(phone, "workout", utc("2026-06-09 16:02"), time.Hour, `{"totals":{"avg_hr":150}}`)
	// 22:30 UTC on Sunday is Monday in Berlin.
	run2 := p.session(watch, "workout", utc("2026-06-07 22:30"), 20*time.Minute, curve(150, 150))
	p.session(watch, "workout", utc("2026-06-12 16:00"), time.Hour, nil)
	p.session(watch, "workout", utc("2026-06-13 16:00"), time.Hour, curve(150)) // ten minutes of an hour
	p.session(watch, "workout", utc("2026-05-27 16:00"), 10*time.Minute, `{"curve":"odd"}`)
	p.session(watch, "workout", utc("2026-06-16 06:00"), 20*time.Minute, curve(150, 150)) // today
	p.exec("UPDATE session SET deleted_at = now() WHERE id = $1", p.session(watch, "workout", utc("2026-06-10 16:00"), 10*time.Minute, curve(150)))

	p.run()
	for _, name := range []string{"workout_zones", "training_load"} {
		got := p.results(name)
		p.want(got, "max_heart_rate 2026-06-15", "missing_setting=max-heart-rate")
		if len(got) != 1 {
			t.Errorf("%s without a maximum heart rate: %v", name, keys(got))
		}
	}

	rate := 200
	if err := SetMaxHeartRate(t.Context(), p.admin, p.name, &rate); err != nil {
		t.Fatal(err)
	}
	p.run()
	zones := p.results("workout_zones")
	one, two := fmt.Sprint(run1, " 2026-06-09"), fmt.Sprint(run2, " 2026-06-08")
	p.want(zones, one, "below_min=10", "zone_min=[10,10,10,10,10]", "load=150", "duration_min=60", "activity=running", "max_heart_rate=200")
	p.want(zones, two, "zone_min=[0,0,20,0,0]", "load=60")
	if len(zones) != 2 {
		t.Errorf("got zones for %v", keys(zones))
	}
	load := p.results("training_load")
	p.want(load, "week 2026-06-08", "load=210", "workouts=4", "without_heart_rate=2", "zone_min=[10,10,30,10,10]")
	p.want(load, "week 2026-06-01", "load=0", "workouts=0")
	p.want(load, "week 2026-05-25", "load=", "workouts=1", "without_heart_rate=1")
	if len(load) != 3 {
		t.Errorf("got weeks %v", keys(load))
	}

	// A corrected curve counts, and a deleted workout goes.
	p.exec("UPDATE session SET details = $2::jsonb WHERE id = $1", run2, curve(190, 190))
	p.exec("UPDATE session SET deleted_at = now() WHERE id = $1", run1)
	p.run()
	zones = p.results("workout_zones")
	p.want(zones, two, "load=100")
	if len(zones) != 1 {
		t.Errorf("got zones for %v", keys(zones))
	}
	// Now the phone's copy stands in for it.
	p.want(p.results("training_load"), "week 2026-06-08", "load=100", "workouts=4", "without_heart_rate=3")
}

// spec: insights/Workout and sleep insights
func TestSleep(t *testing.T) {
	p := setup(t)
	phone, watch := p.source("phone"), p.source("watch")
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	night := func(source int64, month time.Month, day, hour int) int64 {
		start := time.Date(2026, month, day-1, hour, 0, 0, 0, berlin)
		return p.session(source, "sleep", start, time.Date(2026, month, day, hour-24+8, 0, 0, 0, berlin).Sub(start), nil)
	}
	// 23:00 to 07:00 every night, also when the clocks change on March 29.
	for d := 1; d <= 31; d++ {
		night(watch, 3, d, 23)
		night(phone, 3, d, 23)
	}
	// From May 1 it alternates by two hours, so 4 of 24 hours differ from the day before.
	for d := 1; d <= 40; d++ {
		night(watch, 5, d, 23+d%2*2)
	}
	// A nap on a day without a night is no reason to think the person was up all night.
	p.session(watch, "sleep", utc("2026-06-12 12:00"), time.Hour, nil)
	for i, v := range []float64{430, 410, 390, math.NaN(), 400, 360} { // ends on June 14
		p.daily(watch, "sleep_duration", time.Date(2026, 6, 9+i, 0, 0, 0, 0, time.UTC).Format(time.DateOnly), []float64{v})
	}
	p.run()

	got := p.results("sleep_regularity")
	p.want(got, "sleep 2026-03-14", "pairs=13", "missing_days=1", "index=")
	p.want(got, "sleep 2026-03-15", "pairs=14", "index=100", "missing_days=")
	p.want(got, "sleep 2026-03-31", "pairs=27", "index=100")
	p.want(got, "sleep 2026-06-09", "pairs=27", "index=67")
	p.want(got, "sleep 2026-06-15", "pairs=21", "index=67")
	if _, ok := got["sleep 2026-06-12"]; ok {
		t.Error("a nap counted as a night")
	}

	target := p.results("sleep_target")
	p.want(target, "sleep 2026-06-11", "difference_min=-30", "target_min=420", "missing_days=2", "week_difference_min=")
	// The average of 430, 410, 390, 400 and 360 is 398.
	p.want(target, "sleep 2026-06-14", "difference_min=-60", "week_difference_min=-22", "nights=5")
	p.want(target, "sleep 2026-06-15", "sleep_min=", "difference_min=", "nights=5")
	eight := 480
	if err := SetSleepTarget(t.Context(), p.admin, p.name, &eight); err != nil {
		t.Fatal(err)
	}
	p.run()
	p.want(p.results("sleep_target"), "sleep 2026-06-14", "difference_min=-120", "target_min=480")
}

// state lists every result with the transaction that wrote it.
func (p person) state(table string) map[string]string {
	p.Helper()
	rows, err := p.owner.Query(p.Context(), "SELECT to_jsonb(t)::text, xmin::text FROM "+table+" t")
	if err != nil {
		p.Fatal(err)
	}
	out := map[string]string{}
	var row, by string
	if _, err := pgx.ForEachRow(rows, []any{&row, &by}, func() error { out[row] = by; return nil }); err != nil {
		p.Fatal(err)
	}
	return out
}

func equal(a, b map[string]string) bool {
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return len(a) == len(b)
}

// spec: insights/Source data stays unchanged
// spec: insights/Selectable insights
func TestOnlyChangesAreCalculated(t *testing.T) {
	p := setup(t)
	s := p.source("watch")
	p.daily(s, "resting_heart_rate", yesterday, noise(1, 300, 60, 3))
	p.daily(s, "sleep_duration", yesterday, noise(2, 300, 420, 30))
	p.session(s, "workout", utc("2026-06-09 16:00"), 10*time.Minute, curve(150))
	rate := 200
	if err := SetMaxHeartRate(t.Context(), p.admin, p.name, &rate); err != nil {
		t.Fatal(err)
	}
	other := p.person("ben")
	other.daily(other.source("watch"), "resting_heart_rate", yesterday, cycle(100))
	sources := []string{"summary", "session", "session_stage", "reading", "raw_message", "source"}
	before := map[string]map[string]string{}
	for _, table := range sources {
		before[table] = p.state(table)
	}

	// Two copies of the service at once.
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := run(t.Context(), p.app, now); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for _, table := range sources {
		if !equal(before[table], p.state(table)) {
			t.Errorf("%s changed", table)
		}
	}
	first := p.state("insight")
	p.run()
	if !equal(first, p.state("insight")) {
		t.Error("a second run without new data wrote results")
	}
	if got := other.results("normal_range"); len(got) != 100 || got["sleep_duration 2026-06-15"] != nil {
		t.Errorf("ben has %d results", len(got))
	}

	// Late data for February 1 touches at most the days from there to 90 days later.
	p.daily(s, "resting_heart_rate", "2026-02-01", []float64{90})
	p.run()
	changed := 0
	for row, by := range p.state("insight") {
		if first[row] == by {
			continue
		}
		changed++
		var r struct{ Name, Subject, Day string }
		if err := json.Unmarshal([]byte(row), &r); err != nil {
			t.Fatal(err)
		}
		if r.Subject != "resting_heart_rate" || r.Day < "2026-02-01" || r.Day > "2026-05-02" {
			t.Errorf("%s of %s on %s was written", r.Name, r.Subject, r.Day)
		}
	}
	if changed == 0 {
		t.Error("late data changed nothing")
	}
	p.want(p.results("unusual_days"), "resting_heart_rate 2026-02-01", "direction=high", "value=90")

	// Results of an older formula are replaced, although no data changed.
	p.exec(`UPDATE insight SET formula_version = 0, result = '{"old": true}'`)
	p.exec("UPDATE insight_part SET formula_version = 0")
	p.run()
	var old int
	p.scan("SELECT count(*) FROM insight WHERE formula_version = 0 OR result ? 'old'", nil, &old)
	if old != 0 {
		t.Errorf("%d results of the old formula are left", old)
	}

	// Off removes at once and stays off, only for this tenant and insight.
	all := len(p.results("normal_range"))
	for _, on := range []bool{false, true} {
		if err := Turn(t.Context(), p.admin, p.name, "normal_range", on); err != nil {
			t.Fatal(err)
		}
		if n := len(p.results("normal_range")); n != 0 {
			t.Errorf("on is %v: %d results before the next run", on, n)
		}
		p.run()
		want := 0
		if on {
			want = all
		}
		if n := len(p.results("normal_range")); n != want {
			t.Errorf("on is %v: got %d results, want %d", on, n, want)
		}
		if len(p.results("workout_zones")) != 1 || len(other.results("normal_range")) != 100 {
			t.Error("something else was turned off")
		}
	}

	// Data that is gone takes its results with it.
	p.exec("DELETE FROM summary WHERE tenant_id = $1", p.id)
	p.run()
	if got := p.results("normal_range"); len(got) != 0 {
		t.Errorf("%d results without data", len(got))
	}
}

// One tenant with a year, or what VITALSINK_BENCH_YEARS says, of 34 metrics, nights with
// stages and four workouts a week with a value every second.
func TestLongHistory(t *testing.T) {
	years := 0
	if v := os.Getenv("VITALSINK_BENCH_YEARS"); v != "" {
		years, _ = strconv.Atoi(v)
	}
	if years == 0 {
		t.Skip("set VITALSINK_BENCH_YEARS to measure")
	}
	p := setup(t)
	s := p.source("watch")
	n := 365 * years
	p.exec(`INSERT INTO summary (tenant_id, source_id, metric_id, day, hour_at, min, max, sum, count)
		SELECT $1, $2, m.id, d, h, 1, 100, 100 * random(), 1 FROM metric m, generate_series($3::date - $4::int + 1, $3::date, '1 day') d,
			LATERAL (SELECT NULL::timestamptz UNION ALL SELECT d + g * interval '1 hour' FROM generate_series(0, 23) g WHERE m.id < 8) x (h)`,
		p.id, s, yesterday, n)
	p.exec(`WITH s AS (INSERT INTO session (tenant_id, source_id, kind, start_at, end_at, record_id, record_version)
			SELECT $1, $2, 'sleep', d - interval '1 hour', d + interval '7 hours', d::text, d
			FROM generate_series($3::date - $4::int + 1, $3::date, '1 day') d RETURNING tenant_id, id, start_at)
		INSERT INTO session_stage SELECT tenant_id, id, start_at + g * interval '15 min', start_at + (g + 1) * interval '15 min',
			(ARRAY['light', 'deep', 'rem', 'awake'])[1 + g % 4], start_at FROM s, generate_series(0, 31) g`, p.id, s, yesterday, n)
	p.exec(`INSERT INTO session (tenant_id, source_id, kind, start_at, end_at, details, record_id, record_version)
		SELECT $1, $2, 'workout', d + interval '16 hours', d + interval '17 hours', c, 'w' || d, d
		FROM generate_series($3::date - $4::int + 1, $3::date, '42 hours') d,
			(SELECT jsonb_build_object('curve', jsonb_agg(jsonb_build_object('t', g, 'hr', 100 + g % 80, 'speed', 2.5, 'power', 200,
				'cadence', 80, 'lat', 1.5, 'lon', 2.5, 'alt', 100))) c FROM generate_series(0, 3600) g)`, p.id, s, yesterday, n)
	p.exec("ANALYZE")
	rate := 190
	if err := SetMaxHeartRate(t.Context(), p.admin, p.name, &rate); err != nil {
		t.Fatal(err)
	}
	measure := func(what string) {
		start := time.Now()
		p.run()
		t.Logf("%d years, %s: %v, %d results", years, what, time.Since(start).Round(time.Millisecond), len(p.state("insight")))
	}
	measure("first run")
	measure("no change")
	p.daily(s, "resting_heart_rate", yesterday, []float64{99})
	measure("one new value yesterday")
	now := now.AddDate(0, 0, 1)
	start := time.Now()
	if err := run(t.Context(), p.app, now); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d years, next day: %v", years, time.Since(start).Round(time.Millisecond))
}

// query returns the rows of a query as the service sees them.
func (p person) query(sql string) (out [][]any) {
	p.Helper()
	err := db.InTenant(p.Context(), p.app, p.id, func(tx pgx.Tx) error {
		rows, _ := tx.Query(p.Context(), sql)
		var err error
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) ([]any, error) { return r.Values() })
		return err
	})
	if err != nil {
		p.Fatalf("%s: %v", sql, err)
	}
	return out
}

// spec: web-app/Pulse of another device
func TestPulseOfAnotherSource(t *testing.T) {
	p := setup(t)
	pad, watch, second := p.source("pad"), p.source("watch"), p.source("second watch")
	start := utc("2026-06-09 16:00")
	p.exec("SELECT ensure_month('reading', $1)", start)
	own := p.session(pad, "workout", start.Add(-5*time.Hour), 30*time.Minute, curve(100, 100, 100, 100))
	walk := p.session(pad, "workout", start, 30*time.Minute, `{"totals":{"steps":3000}}`)
	// measure adds a pulse every two minutes and the figures of the hour, as the summary job does.
	measure := func(source int64, from time.Time, minutes int, rate float64) {
		p.exec(`INSERT INTO reading (tenant_id, source_id, metric_id, start_at, end_at, value, record_id, record_version)
			SELECT $1, $2, m.id, t, t, $5, t::text, now() FROM metric m, generate_series($3::timestamptz, $3::timestamptz + $4 * interval '1 minute', '2 minutes') t WHERE m.name = 'heart_rate'`,
			p.id, source, from, minutes, rate)
		p.exec(`INSERT INTO summary (tenant_id, source_id, metric_id, day, hour_at, sum, count) SELECT $1, $2, m.id, $3::timestamptz::date, date_trunc('hour', $3::timestamptz), $4, 1 FROM metric m WHERE m.name = 'heart_rate'`,
			p.id, source, from, rate)
	}
	check := func(when string, id int64, source any, rate int) {
		t.Helper()
		got := fmt.Sprint(p.query(fmt.Sprintf(`SELECT source_id, (SELECT max(i) FROM unnest(seconds) WITH ORDINALITY u (x, i) WHERE x > 0) FROM workout_heart_rate WHERE session_id = %d`, id)))
		want := fmt.Sprintf("[[%v %d]]", source, rate)
		if rate == 0 {
			want = "[[<nil> <nil>]]"
		}
		if got != want {
			t.Errorf("%s: got %s, want %s", when, got, want)
		}
	}
	measure(second, start.Add(-5*time.Hour), 30, 77)
	p.run()
	check("nothing measured", walk, nil, 0)
	check("own curve", own, nil, 100)

	measure(watch, start, 10, 120) // too short
	p.run()
	check("a third of the walk", walk, nil, 0)

	measure(second, start, 30, 130) // arrives later
	p.run()
	check("the other watch", walk, second, 130)
	before := p.state("workout_heart_rate")
	p.run()
	if !equal(before, p.state("workout_heart_rate")) {
		t.Error("calculated again without a change")
	}
	check("own curve", own, nil, 100)

	// Its own curve wins as soon as there is one.
	p.exec("UPDATE session SET details = $2::jsonb WHERE id = $1", walk, curve(140, 140, 140))
	p.run()
	check("own curve later", walk, nil, 140)
	p.run()
}
