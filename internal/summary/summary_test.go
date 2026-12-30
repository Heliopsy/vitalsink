package summary

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

// fixture inserts rows as the owner and rebuilds as the service.
type fixture struct {
	*testing.T
	owner, app, admin *pgxpool.Pool
}

type person struct {
	fixture
	id, name string
}

func setup(t *testing.T) fixture {
	t.Helper()
	t.Parallel()
	d := testdb.New(t)
	return fixture{t, testdb.Pool(t, d.OwnerURL), testdb.Pool(t, d.AppURL), testdb.Pool(t, d.AdminURL)}
}

func (f fixture) exec(sql string, args ...any) {
	f.Helper()
	if _, err := f.owner.Exec(f.Context(), sql, args...); err != nil {
		f.Fatalf("%s: %v", sql, err)
	}
}

func (f fixture) count(sql string, args ...any) (n int) {
	f.Helper()
	if err := f.owner.QueryRow(f.Context(), sql, args...).Scan(&n); err != nil {
		f.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (f fixture) rebuild() {
	f.Helper()
	if err := Rebuild(f.Context(), f.app); err != nil {
		f.Fatal(err)
	}
}

func (f fixture) person(name, zone string) person {
	f.Helper()
	p := person{f, "", name}
	if err := f.owner.QueryRow(f.Context(), "INSERT INTO tenant (name, time_zone) VALUES ($1, $2) RETURNING id::text", name, zone).Scan(&p.id); err != nil {
		f.Fatal(err)
	}
	return p
}

func (p person) source(device string) (id int64) {
	p.Helper()
	if err := p.owner.QueryRow(p.Context(), "INSERT INTO source (tenant_id, provider, device) VALUES ($1, 'test', $2) RETURNING id", p.id, device).Scan(&id); err != nil {
		p.Fatal(err)
	}
	return id
}

func at(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04Z07:00", s)
	if err != nil {
		panic(err)
	}
	return t
}

const insertReading = `INSERT INTO reading (tenant_id, source_id, metric_id, start_at, end_at, value, offset_minutes, record_id, record_version)
	SELECT $1, $2, id, $4, $5, $6, $7, 'r', $4 FROM metric WHERE name = $3`

// What the ingest code does for each changed day.
const mark = `INSERT INTO dirty_period (tenant_id, source_id, metric_id, day)
	SELECT $1, $2, id, $4::text::date FROM metric WHERE name = $3 ON CONFLICT DO NOTHING`

func (p person) reading(source int64, metric, start string, length time.Duration, value float64, offset any) {
	p.Helper()
	if err := db.EnsureMonths(p.Context(), p.app, "reading", at(start)); err != nil {
		p.Fatal(err)
	}
	p.exec(insertReading, p.id, source, metric, at(start), at(start).Add(length), value, offset)
}

func (p person) mark(source int64, metric string, days ...string) {
	p.Helper()
	for _, day := range days {
		p.exec(mark, p.id, source, metric, day)
	}
}

// list runs a query as the service for this tenant and joins each row with spaces.
func (p person) list(sql string, args ...any) []string {
	p.Helper()
	got := []string{}
	err := db.InTenant(p.Context(), p.app, p.id, func(tx pgx.Tx) error {
		rows, _ := tx.Query(p.Context(), sql, args...)
		var err error
		got, err = pgx.AppendRows(got, rows, func(r pgx.CollectableRow) (string, error) {
			v, err := r.Values()
			return strings.TrimSpace(fmt.Sprintln(v...)), err
		})
		return err
	})
	if err != nil {
		p.Fatalf("%s: %v", sql, err)
	}
	return got
}

func (p person) want(what, sql string, want ...string) {
	p.Helper()
	if got := p.list(sql); !slices.Equal(got, want) {
		p.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

const (
	daily  = `SELECT m.name, day::text, min, max, sum, count FROM summary s JOIN metric m ON m.id = metric_id WHERE hour_at IS NULL ORDER BY 1, 2, source_id`
	hourly = `SELECT m.name, day::text, to_char(hour_at AT TIME ZONE 'UTC', 'HH24:MI'), min, max, sum, count FROM summary s JOIN metric m ON m.id = metric_id WHERE hour_at IS NOT NULL ORDER BY 1, hour_at, source_id`
	marks  = "SELECT count(*) FROM dirty_period"
)

// spec: summaries/Correct figures
// spec: summaries/Late data
func TestFigures(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "UTC")
	s := p.source("watch")
	p.reading(s, "heart_rate", "2026-03-10 08:00Z", 0, 60, nil)
	p.reading(s, "heart_rate", "2026-03-10 08:30Z", 0, 80, nil)
	p.reading(s, "heart_rate", "2026-03-10 09:00Z", 0, 100, nil)
	p.reading(s, "steps", "2026-03-10 00:00Z", 24*time.Hour, 5000, nil)
	p.reading(s, "floors", "2026-03-10 08:00Z", time.Hour, 3, nil)
	p.reading(s, "floors", "2026-03-10 09:00Z", 61*time.Minute, 4, nil)
	p.reading(s, "sleep_score", "2026-03-10 07:00Z", 0, 77, nil)
	for _, m := range []string{"heart_rate", "steps", "floors", "sleep_score"} {
		p.mark(s, m, "2026-03-10")
	}
	f.rebuild()
	p.want("daily", daily,
		"floors 2026-03-10 <nil> <nil> 7 2",
		"heart_rate 2026-03-10 60 100 240 3",
		"sleep_score 2026-03-10 77 77 77 1",
		"steps 2026-03-10 <nil> <nil> 5000 1")
	p.want("hourly", hourly,
		"floors 2026-03-10 08:00 <nil> <nil> 3 1",
		"heart_rate 2026-03-10 08:00 60 80 140 2",
		"heart_rate 2026-03-10 09:00 100 100 100 1")
	if n := f.count(marks); n != 0 {
		t.Errorf("%d marks left", n)
	}

	// Deleted readings do not count, and a day without any loses its summary.
	f.exec("UPDATE reading SET deleted_at = now() WHERE value IN (100, 5000)")
	p.mark(s, "heart_rate", "2026-03-10")
	p.mark(s, "steps", "2026-03-10")
	// Late data for a day before.
	p.reading(s, "heart_rate", "2026-03-07 10:00Z", 0, 50, nil)
	p.mark(s, "heart_rate", "2026-03-07")
	f.rebuild()
	p.want("daily after changes", daily,
		"floors 2026-03-10 <nil> <nil> 7 2",
		"heart_rate 2026-03-07 50 50 50 1",
		"heart_rate 2026-03-10 60 80 140 2",
		"sleep_score 2026-03-10 77 77 77 1")
}

// spec: health-data/Local time
func TestEveryReadingCountsOnce(t *testing.T) {
	f := setup(t)
	for i, c := range []struct {
		zone, from string
		offset     any
		day        string
		hours, sum int
	}{
		{"Europe/Berlin", "2026-03-27 00:00Z", nil, "2026-03-29", 23, 23 * 6},
		{"Europe/Berlin", "2025-10-24 00:00Z", nil, "2025-10-26", 25, 25 * 6},
		{"Asia/Kolkata", "2026-01-30 00:00Z", nil, "2026-02-01", 24, 24 * 6},
		{"UTC", "2026-01-30 00:00Z", -1080, "2026-02-01", 24, 24 * 6},
		{"UTC", "2026-01-30 00:00Z", 1080, "2026-02-01", 24, 24 * 6},
		// The offset of the source splits an hour of the tenant between two days.
		{"UTC", "2026-01-30 00:00Z", 330, "2026-02-01", 25, 24 * 6},
		{"Australia/Lord_Howe", "2026-04-03 00:00Z", nil, "2026-04-05", 25, 24*6 + 3},
	} {
		p := f.person(fmt.Sprint("p", i), c.zone)
		s := p.source("watch")
		if err := db.EnsureMonths(t.Context(), f.app, "reading", at(c.from), at(c.from).AddDate(0, 0, 5)); err != nil {
			t.Fatal(err)
		}
		// One reading of 1 every ten minutes for five days.
		f.exec(`INSERT INTO reading (tenant_id, source_id, metric_id, start_at, end_at, value, offset_minutes, record_id, record_version)
			SELECT $1, $2, (SELECT id FROM metric WHERE name = 'steps'), g, g + interval '10 min', 1, $4, 'r', g
			FROM generate_series($3::timestamptz, $3::timestamptz + interval '5 days' - interval '1 min', '10 min') g`, p.id, s, at(c.from), c.offset)
		for d := -1; d < 7; d++ {
			p.mark(s, "steps", at(c.from).AddDate(0, 0, d).Format(time.DateOnly))
		}
		f.rebuild()
		p.want(c.zone+" all", "SELECT sum(sum) FILTER (WHERE hour_at IS NULL), sum(sum) FILTER (WHERE hour_at IS NOT NULL) FROM summary", "720 720")
		p.want(c.zone+" day", "SELECT count(hour_at), sum(sum) FILTER (WHERE hour_at IS NULL) FROM summary WHERE day = '"+c.day+"'", fmt.Sprint(c.hours, " ", c.sum))
	}
	p := person{f, "", ""}
	if err := f.owner.QueryRow(t.Context(), "SELECT id::text FROM tenant WHERE name = 'p2'").Scan(&p.id); err != nil {
		t.Fatal(err)
	}
	p.want("hours in Kolkata", "SELECT DISTINCT extract(minute FROM hour_at AT TIME ZONE 'UTC')::int FROM summary WHERE hour_at IS NOT NULL", "30")
}

func (p person) session(source int64, kind, start, end string, stages ...string) {
	p.Helper()
	var id int64
	if err := p.owner.QueryRow(p.Context(), `INSERT INTO session (tenant_id, source_id, kind, start_at, end_at, record_id, record_version)
		VALUES ($1, $2, $3, $4, $5, gen_random_uuid()::text, now()) RETURNING id`, p.id, source, kind, at(start), at(end)).Scan(&id); err != nil {
		p.Fatal(err)
	}
	for _, s := range stages {
		v := strings.Split(s, "|")
		p.exec(`INSERT INTO session_stage (tenant_id, session_id, start_at, end_at, stage, record_version, deleted_at)
			VALUES ($1, $2, $3, $4, $5, now(), $6)`, p.id, id, at(v[1]), at(v[2]), strings.TrimPrefix(v[0], "deleted "),
			map[bool]any{true: time.Now()}[strings.HasPrefix(v[0], "deleted ")])
	}
}

// spec: summaries/Correct figures
func TestSessions(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "Europe/Berlin")
	s, other := p.source("watch"), p.source("ring")
	// 8 hours with one hour awake, and an in_bed stage over everything.
	p.session(s, "sleep", "2026-03-09 21:00Z", "2026-03-10 05:00Z",
		"in_bed|2026-03-09 20:59Z|2026-03-10 05:00Z", "light|2026-03-09 21:00Z|2026-03-10 01:00Z",
		"awake|2026-03-10 01:00Z|2026-03-10 02:00Z", "deep|2026-03-10 02:00Z|2026-03-10 05:00Z",
		"deleted awake|2026-03-10 03:00Z|2026-03-10 04:00Z")
	// The same night again without stages, and half an hour longer.
	p.session(s, "sleep", "2026-03-09 21:00Z", "2026-03-10 05:30Z")
	// A nap without stages.
	p.session(s, "sleep", "2026-03-10 13:00Z", "2026-03-10 13:20Z")
	// The next night, awake all the time.
	p.session(s, "sleep", "2026-03-10 22:00Z", "2026-03-10 23:00Z", "awake|2026-03-10 22:00Z|2026-03-10 23:00Z")
	p.session(other, "sleep", "2026-03-09 21:00Z", "2026-03-10 05:00Z")
	// Two workouts that overlap and start just before midnight.
	p.session(s, "workout", "2026-03-10 22:30Z", "2026-03-10 23:30Z")
	p.session(s, "workout", "2026-03-10 22:45Z", "2026-03-10 23:45Z")
	for _, src := range []int64{s, other} {
		p.mark(src, "sleep_duration", "2026-03-09", "2026-03-10", "2026-03-11")
		p.mark(src, "workout_duration", "2026-03-10", "2026-03-11")
	}
	f.rebuild()
	p.want("daily", daily,
		"sleep_duration 2026-03-10 <nil> <nil> 470 3",
		"sleep_duration 2026-03-10 <nil> <nil> 480 1",
		"sleep_duration 2026-03-11 <nil> <nil> 0 1",
		"workout_duration 2026-03-10 <nil> <nil> 75 2")
	p.want("hourly", hourly)

	f.exec("UPDATE session SET deleted_at = now()")
	p.mark(s, "sleep_duration", "2026-03-10")
	f.rebuild()
	p.want("after deletion", "SELECT count(*) FROM summary WHERE day = '2026-03-10' AND source_id = "+fmt.Sprint(s)+" AND sum = 470", "0")
}

// spec: summaries/Configurable summaries
// Garmin gives the time asleep, but no stages.
// spec: summaries/Correct figures
func TestSleepWithTotalsOnly(t *testing.T) {
	p := setup(t).person("anna", "UTC")
	s := p.source("watch")
	p.session(s, "sleep", "2026-03-09 21:00Z", "2026-03-10 05:00Z")
	p.session(s, "sleep", "2026-03-10 13:00Z", "2026-03-10 13:30Z")
	p.exec(`UPDATE session SET details = CASE WHEN extract(hour FROM start_at AT TIME ZONE 'UTC') = 21
		THEN '{"totals": {"asleep_s": 27000}}' ELSE '{"totals": {"asleep_s": "odd"}}' END::jsonb`)
	p.mark(s, "sleep_duration", "2026-03-10")
	p.rebuild()
	p.want("asleep", daily, "sleep_duration 2026-03-10 <nil> <nil> 480 2") // 450 and the whole nap
}

func TestSettings(t *testing.T) {
	f := setup(t)
	p, other := f.person("anna", "Europe/Berlin"), f.person("ben", "UTC")
	for _, q := range []person{p, other} {
		s := q.source("scale")
		// Belongs to the 11th in Berlin.
		q.reading(s, "weight", "2026-03-10 23:30Z", 0, 70, nil)
		q.session(s, "sleep", "2026-03-09 21:00Z", "2026-03-10 05:00Z")
		q.mark(s, "weight", "2026-03-10", "2026-03-11")
		q.mark(s, "sleep_duration", "2026-03-10")
	}
	f.rebuild()
	const kinds = "SELECT m.name, s.day::text, count(*) - count(hour_at), count(hour_at) FROM summary s JOIN metric m ON m.id = s.metric_id GROUP BY 1, 2 ORDER BY 1"
	for _, c := range []struct {
		set  Setting
		want []string
	}{
		{Setting{"weight", false, true}, []string{"sleep_duration 2026-03-10 1 0", "weight 2026-03-11 1 0"}},
		{Setting{"weight", true, false}, []string{"sleep_duration 2026-03-10 1 0", "weight 2026-03-11 0 1"}},
		{Setting{"weight", false, false}, []string{"sleep_duration 2026-03-10 1 0"}},
		{Setting{"sleep_duration", false, false}, nil},
		{Setting{"weight", true, true}, []string{"weight 2026-03-11 1 1"}},
		{Setting{"sleep_duration", true, true}, []string{"sleep_duration 2026-03-10 1 0", "weight 2026-03-11 1 1"}},
	} {
		if err := Set(t.Context(), f.admin, "anna", c.set); err != nil {
			t.Fatal(err)
		}
		f.rebuild()
		p.want(fmt.Sprint(c.set), kinds, c.want...)
	}
	other.want("other tenant", kinds, "sleep_duration 2026-03-10 1 0", "weight 2026-03-10 1 1")
}

// spec: summaries/Frozen summaries
func TestFrozenDaysNeverChange(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "UTC")
	s := p.source("watch")
	p.reading(s, "heart_rate", "2026-03-10 08:00Z", 0, 60, nil)
	p.reading(s, "heart_rate", "2026-03-11 08:00Z", 0, 60, nil)
	p.mark(s, "heart_rate", "2026-03-10", "2026-03-11")
	f.rebuild()
	f.exec("INSERT INTO expired_day SELECT DISTINCT tenant_id, source_id, metric_id, day FROM summary WHERE day = '2026-03-10'")
	// Late readings: one in a summarised hour, one in an hour without a row.
	for _, day := range []string{"2026-03-10", "2026-03-11"} {
		p.reading(s, "heart_rate", day+" 08:01Z", 0, 200, nil)
		p.reading(s, "heart_rate", day+" 12:00Z", 0, 200, nil)
	}
	if err := Set(t.Context(), f.admin, "anna", Setting{"heart_rate", false, true}); err != nil {
		t.Fatal(err)
	}
	f.rebuild()
	p.want("daily", daily, "heart_rate 2026-03-10 60 60 60 1", "heart_rate 2026-03-11 60 200 460 3")
	p.want("hourly", hourly, "heart_rate 2026-03-10 08:00 60 60 60 1")
	if n := f.count(marks); n != 0 {
		t.Errorf("%d marks left", n)
	}
}

func TestOneFailureDoesNotStopTheRest(t *testing.T) {
	f := setup(t)
	bad, good := f.person("anna", "UTC"), f.person("ben", "UTC")
	s, g := bad.source("watch"), good.source("watch")
	for d := range 9 {
		day := at("2026-03-10 08:00Z").AddDate(0, 0, d)
		value := 60.0
		if d == 5 {
			value = math.MaxFloat64 // two of them are too large to add
		}
		for m := range 2 {
			bad.reading(s, "heart_rate", day.Add(time.Duration(m)*time.Minute).Format("2006-01-02 15:04Z07:00"), 0, value, nil)
		}
		bad.mark(s, "heart_rate", day.Format(time.DateOnly))
	}
	good.reading(g, "steps", "2026-03-10 08:00Z", 0, 7, nil)
	good.mark(g, "steps", "2026-03-10")

	err := Rebuild(t.Context(), f.app)
	want := fmt.Sprintf("summaries of tenant %s: 1 days failed and stay marked, the first with source %d, metric %d: database error 22003",
		bad.id, s, f.count("SELECT id FROM metric WHERE name = 'heart_rate'"))
	if err == nil || err.Error() != want {
		t.Errorf("got %v, want %s", err, want)
	}
	bad.want("good days", "SELECT count(*) FROM summary WHERE hour_at IS NULL AND sum = 120", "8")
	bad.want("marks", "SELECT day::text FROM dirty_period", "2026-03-15")
	good.want("other tenant", daily, "steps 2026-03-10 <nil> <nil> 7 1")

	// A tenant that fails as a whole.
	f.exec("UPDATE tenant SET time_zone = 'Mars/Base' WHERE name = 'anna'")
	good.mark(g, "steps", "2026-03-10")
	if err := Rebuild(t.Context(), f.app); err == nil || strings.Contains(err.Error(), good.id) || strings.Contains(err.Error(), "Mars") {
		t.Errorf("got %v", err)
	}
	good.want("marks of the other tenant", marks, "0")
}

// ingest starts a transaction as the service that stores one reading and its mark.
func (p person) ingest(source int64, start string, value float64) pgx.Tx {
	p.Helper()
	tx, err := p.app.Begin(p.Context())
	if err != nil {
		p.Fatal(err)
	}
	p.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err := tx.Exec(p.Context(), "SELECT set_config('app.tenant_id', $1, true)", p.id); err != nil {
		p.Fatal(err)
	}
	if _, err := tx.Exec(p.Context(), insertReading, p.id, source, "steps", at(start), at(start), value, nil); err != nil {
		p.Fatal(err)
	}
	if _, err := tx.Exec(p.Context(), mark, p.id, source, "steps", start[:10]); err != nil {
		p.Fatal(err)
	}
	return tx
}

func (f fixture) commit(tx pgx.Tx) {
	f.Helper()
	if err := tx.Commit(f.Context()); err != nil {
		f.Fatal(err)
	}
}

// waitFor returns once a connection to this database waits for a lock of this type.
func (f fixture) waitFor(event string) {
	f.Helper()
	for range 200 {
		if f.count(`SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock' AND wait_event = $1`, event) > 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	f.Fatalf("nothing waits for %s", event)
}

// spec: summaries/Late data
func TestDataStoredBeforeARebuildAndCommittedAfter(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "UTC")
	s := p.source("watch")
	p.reading(s, "steps", "2026-03-10 08:00Z", 0, 1, nil)
	p.mark(s, "steps", "2026-03-10")
	tx := p.ingest(s, "2026-03-10 08:01Z", 10) // finds the mark that exists already
	f.rebuild()
	p.want("without the open transaction", daily, "steps 2026-03-10 <nil> <nil> 1 1")
	f.commit(tx)
	p.want("the new mark", marks, "1")
	f.rebuild()
	p.want("with it", daily, "steps 2026-03-10 <nil> <nil> 11 2")
}

// spec: summaries/Late data
func TestDataCommittedDuringARebuild(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "UTC")
	s := p.source("watch")
	p.reading(s, "steps", "2026-03-10 08:00Z", 0, 1, nil)
	p.mark(s, "steps", "2026-03-10")

	// The same key, not committed, stops the first rebuild after it has read the readings.
	blocker, err := f.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = blocker.Rollback(context.Background()) }()
	if _, err := blocker.Exec(t.Context(), `INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
		SELECT tenant_id, source_id, metric_id, day, 99, 1 FROM dirty_period`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 2)
	go func() { done <- Rebuild(t.Context(), f.app) }()
	f.waitFor("transactionid")

	f.commit(p.ingest(s, "2026-03-10 08:01Z", 10))
	p.want("the old mark and the new one", marks, "2")
	// A second rebuild must not finish before the first, whose figures are already old.
	go func() { done <- Rebuild(t.Context(), f.app) }()
	f.waitFor("advisory")
	if err := blocker.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	p.want("after both", daily, "steps 2026-03-10 <nil> <nil> 11 2")
	p.want("marks after both", marks, "0")
}

func TestRebuildReadsFewPartitions(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "UTC")
	s := p.source("watch")
	for m := range 24 {
		p.reading(s, "steps", at("2024-01-10 08:00Z").AddDate(0, m, 0).Format("2006-01-02 15:04Z07:00"), 0, 1, nil)
	}
	day := at("2025-03-01 00:00Z")
	plan := strings.Join(p.list("EXPLAIN "+fromReadings, s, f.count("SELECT id FROM metric WHERE name = 'steps'"),
		[]time.Time{day}, day.Add(-18*time.Hour), day.Add(42*time.Hour), true, true), "\n")
	if n := strings.Count(plan, " on reading_"); n != 2 || !strings.Contains(plan, "reading_2025_02") || !strings.Contains(plan, "reading_2025_03") {
		t.Errorf("reads %d partitions:\n%s", n, plan)
	}
}

const (
	best = "SELECT day::text, avg, sum, device FROM combined_day WHERE metric = '%s' ORDER BY day"
	hour = "SELECT to_char(hour_at AT TIME ZONE 'UTC', 'DD HH24'), avg, count, device FROM combined_hour WHERE metric = '%s' ORDER BY hour_at"
)

// spec: source-priority/All sources kept
// spec: source-priority/One source shown
// spec: source-priority/Changeable order
func TestCombinedViews(t *testing.T) {
	f := setup(t)
	p, other := f.person("anna", "UTC"), f.person("ben", "UTC")
	phone, watch, ring := p.source("phone"), p.source("watch"), p.source("ring")
	p.reading(phone, "steps", "2026-03-10 00:00Z", 24*time.Hour, 4000, nil)
	p.reading(phone, "steps", "2026-03-11 00:00Z", 24*time.Hour, 3000, nil)
	p.reading(watch, "steps", "2026-03-10 00:00Z", 24*time.Hour, 5000, nil)
	p.reading(ring, "steps", "2026-03-12 00:00Z", 24*time.Hour, 6000, nil)
	p.reading(phone, "heart_rate", "2026-03-10 08:00Z", 0, 60, nil)
	p.reading(phone, "heart_rate", "2026-03-10 09:00Z", 0, 62, nil)
	p.reading(watch, "heart_rate", "2026-03-10 08:10Z", 0, 70, nil)
	p.reading(watch, "heart_rate", "2026-03-10 10:10Z", 0, 72, nil)
	// One hour, two local days: still one row.
	p.reading(ring, "heart_rate", "2026-03-10 18:10Z", 0, 50, 330)
	p.reading(ring, "heart_rate", "2026-03-10 18:40Z", 0, 54, 330)
	for _, s := range []int64{phone, watch, ring} {
		for _, m := range []string{"steps", "heart_rate"} {
			p.mark(s, m, "2026-03-10", "2026-03-11", "2026-03-12")
		}
	}
	o := other.source("other")
	other.reading(o, "steps", "2026-03-10 00:00Z", 24*time.Hour, 1, nil)
	other.mark(o, "steps", "2026-03-10")
	f.rebuild()

	p.want("stored", "SELECT count(*) FROM summary WHERE hour_at IS NULL AND day = '2026-03-10' AND min IS NULL", "2")
	p.want("default order", fmt.Sprintf(best, "steps"),
		"2026-03-10 <nil> 4000 phone", "2026-03-11 <nil> 3000 phone", "2026-03-12 <nil> 6000 ring")
	p.want("default order per hour", fmt.Sprintf(hour, "heart_rate"),
		"10 08 60 1 phone", "10 09 62 1 phone", "10 10 72 1 watch", "10 18 52 2 ring")
	p.want("no totals per hour", "SELECT count(*) FROM combined_hour WHERE metric = 'steps'", "0")

	for _, m := range []string{"steps", "heart_rate"} {
		if err := SetOrder(t.Context(), f.admin, "anna", m, []int64{watch}); err != nil {
			t.Fatal(err)
		}
	}
	p.want("watch first", fmt.Sprintf(best, "steps"),
		"2026-03-10 <nil> 5000 watch", "2026-03-11 <nil> 3000 phone", "2026-03-12 <nil> 6000 ring")
	p.want("watch first per day", fmt.Sprintf(best, "heart_rate"),
		"2026-03-10 71 142 watch", "2026-03-11 54 54 ring")
	p.want("watch first per hour", fmt.Sprintf(hour, "heart_rate"),
		"10 08 70 1 watch", "10 09 62 1 phone", "10 10 72 1 watch", "10 18 52 2 ring")
	other.want("other tenant", fmt.Sprintf(best, "steps"), "2026-03-10 <nil> 1 other")

	if err := SetOrder(t.Context(), f.admin, "anna", "steps", []int64{o}); err == nil {
		t.Error("accepted a source of another tenant")
	}
	p.want("order kept", "SELECT source_id FROM source_priority JOIN metric m ON m.id = metric_id WHERE name = 'steps'", fmt.Sprint(watch))
}

// spec: source-priority/One source shown
func TestAppleDayTotalsComeFirst(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "UTC")
	phone, watch, totals := p.source("phone"), p.source("watch"), p.source("all devices")
	p.exec("UPDATE source SET provider = 'apple_health', app = CASE id WHEN $1 THEN 'daily totals' ELSE '' END", totals)
	for source, steps := range map[int64]float64{phone: 4000, watch: 5000, totals: 6000} {
		p.reading(source, "steps", "2026-03-10 00:00Z", 24*time.Hour, steps, nil)
		p.mark(source, "steps", "2026-03-10")
	}
	f.rebuild()
	p.want("default", fmt.Sprintf(best, "steps"), "2026-03-10 <nil> 6000 all devices")
	order, err := Order(t.Context(), f.admin, "anna", "steps")
	if err != nil || len(order) != 3 || order[0].ID != totals {
		t.Errorf("got %+v, %v", order, err)
	}
	if err := SetOrder(t.Context(), f.admin, "anna", "steps", []int64{watch}); err != nil {
		t.Fatal(err)
	}
	p.want("chosen by the operator", fmt.Sprintf(best, "steps"), "2026-03-10 <nil> 5000 watch")
}

// Totals over all devices of a maker come before its devices, and live sources before
// files, whichever was there first.
//
// spec: history-import/Never counted twice
func TestFilesComeAfterLiveSources(t *testing.T) {
	f := setup(t)
	for provider, app := range map[string]string{"samsung_health": "daily totals", "apple_health_export": "daily totals", "google_takeout": "", "mi_fitness": "", "zepp_life": "", "garmin_export": ""} {
		p := f.person(provider, "UTC")
		single, totals, live := p.source("watch"), p.source("all devices"), p.source("live")
		p.exec("UPDATE source SET provider = $1, app = CASE id WHEN $2 THEN $3 ELSE '' END WHERE id <> $4", provider, totals, app, live)
		p.exec("UPDATE source SET provider = 'garmin' WHERE id = $1", live)
		for source, steps := range map[int64]float64{single: 5000, totals: 6000} {
			for _, day := range []string{"2026-03-10", "2026-03-11"} {
				p.reading(source, "steps", day+" 00:00Z", 24*time.Hour, steps, nil)
				p.mark(source, "steps", day)
			}
		}
		p.reading(live, "steps", "2026-03-11 00:00Z", 24*time.Hour, 7000, nil)
		p.mark(live, "steps", "2026-03-11")
		f.rebuild()
		first := "6000 all devices"
		if app == "" {
			first = "5000 watch"
		}
		p.want(provider, fmt.Sprintf(best, "steps"), "2026-03-10 <nil> "+first, "2026-03-11 <nil> 7000 live")
		order, err := Order(t.Context(), f.admin, provider, "steps")
		if err != nil || len(order) != 3 || order[0].ID != live {
			t.Errorf("%s: %+v, %v", provider, order, err)
		}
	}
}

func TestOnlyTheServiceListsTenants(t *testing.T) {
	f := setup(t)
	if _, err := f.admin.Exec(t.Context(), "SELECT tenants_to_summarise()"); err == nil {
		t.Error("another role can call tenants_to_summarise")
	}
	var n int
	if err := f.app.QueryRow(t.Context(), "SELECT count(*) FROM combined_day").Scan(&n); err != nil || n != 0 {
		t.Errorf("without a tenant: %d rows, %v", n, err)
	}
}
