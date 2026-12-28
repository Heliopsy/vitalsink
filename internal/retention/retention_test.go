package retention

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/summary"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

type fixture struct {
	*testing.T
	owner, app, admin *pgxpool.Pool
	batches           map[string]ingest.Batch
	in                *ingest.Ingester
}

type person struct {
	fixture
	id, name string
}

// setup gives the service a parser that returns prepared batches.
func setup(t *testing.T) fixture {
	t.Helper()
	t.Parallel()
	d := testdb.New(t)
	f := fixture{t, testdb.Pool(t, d.OwnerURL), testdb.Pool(t, d.AppURL), testdb.Pool(t, d.AdminURL), map[string]ingest.Batch{}, nil}
	f.in = &ingest.Ingester{Pool: f.app, Parsers: map[string]ingest.Parser{"test": {Version: "1", Parse: func(m ingest.Message) (ingest.Batch, error) {
		b, ok := f.batches[string(m.Body)]
		if !ok {
			return b, errors.New("bad message")
		}
		return b, nil
	}}}}
	return f
}

func (f fixture) exec(sql string, args ...any) {
	f.Helper()
	if _, err := f.owner.Exec(f.Context(), sql, args...); err != nil {
		f.Fatalf("%s: %v", sql, err)
	}
}

func (f fixture) person(name, zone string) person {
	f.Helper()
	p := person{f, "", name}
	if err := f.admin.QueryRow(f.Context(), "INSERT INTO tenant (name, time_zone) VALUES ($1, $2) RETURNING id::text", name, zone).Scan(&p.id); err != nil {
		f.Fatal(err)
	}
	return p
}

func (p person) keep(originals, readings *int) {
	p.Helper()
	if err := Set(p.Context(), p.admin, p.name, Policy{originals, readings}); err != nil {
		p.Fatal(err)
	}
}

func (p person) receive(body string, b ingest.Batch) ingest.Result {
	p.Helper()
	p.batches[body] = b
	res, err := p.in.Receive(p.Context(), p.id, ingest.Message{Adapter: "test", Kind: "x", Body: []byte(body)})
	if err != nil {
		p.Fatal(err)
	}
	return res
}

// send stores readings that must all be accepted.
func (p person) send(body string, r ...ingest.Reading) {
	p.Helper()
	if res := p.receive(body, ingest.Batch{Readings: r}); len(res.Rejected)+len(res.Unknown)+res.Expired != 0 {
		p.Fatalf("%s: got %+v", body, res)
	}
}

func (f fixture) rebuild() {
	f.Helper()
	if err := summary.Rebuild(f.Context(), f.app); err != nil {
		f.Fatal(err)
	}
}

// settle summarises everything and pretends that this was eight days ago.
func (f fixture) settle() {
	f.Helper()
	f.rebuild()
	f.exec("UPDATE summary SET updated_at = now() - interval '8 days'")
	f.exec("UPDATE reading SET deleted_at = now() - interval '8 days' WHERE deleted_at IS NOT NULL")
}

func (f fixture) run() {
	f.Helper()
	if err := Run(f.Context(), f.app); err != nil {
		f.Fatal(err)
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
	starts = "SELECT to_char(start_at AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI'), value FROM reading ORDER BY start_at, value"
	count  = "SELECT count(*) FROM reading"
	closed = "SELECT day::text FROM expired_day ORDER BY day"
	kept   = "SELECT day::text, readings, reason FROM kept_day k JOIN metric m ON m.id = metric_id ORDER BY m.name, day"
	// Everything about the figures, also when they were made.
	figures = `SELECT m.name, day::text, coalesce(to_char(hour_at AT TIME ZONE 'UTC', 'DD HH24:MI'), 'day'), min, max, sum, count, frozen, updated_at::text
		FROM summary s JOIN metric m ON m.id = metric_id ORDER BY 1, 2, hour_at NULLS FIRST`
)

func at(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", s)
	if err != nil {
		panic(err)
	}
	return t
}

var watch = ingest.Source{Provider: "test", Device: "watch"}

func reading(metric, unit, id string, version int, start time.Time, value float64) ingest.Reading {
	return ingest.Reading{
		Record: ingest.Record{Source: watch, ID: id, Version: at("2026-07-01 00:00").Add(time.Duration(version) * time.Minute)},
		Metric: metric, Unit: unit, Value: value, Start: start, End: start,
	}
}

func hr(id string, version int, start string, value float64) ingest.Reading {
	return reading("heart_rate", "bpm", id, version, at(start), value)
}

func days(n int) *int { return &n }

// spec: summaries/Retention is opt-in
// spec: raw-archive/Originals kept by default
func TestDefaultDeletesNothing(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "Europe/Berlin")
	p.send("a", hr("a", 1, "1990-03-10 08:00", 60))
	f.settle()
	f.exec("UPDATE raw_message SET received_at = '2026-01-01' WHERE received_at > now() - interval '1 day' AND to_regclass('raw_message_2026_01') IS NOT NULL")
	check := func(what string) {
		t.Helper()
		f.run()
		p.want(what, "SELECT expire_originals(), (SELECT kept FROM expire_readings(source_id, metric_id, '1990-03-10')) FROM reading", "0 <nil>")
		p.want(what, "SELECT (SELECT count(*) FROM raw_message), (SELECT count(*) FROM reading), (SELECT count(*) FROM expired_day), (SELECT count(*) FROM summary WHERE frozen)", "1 1 0 0")
	}
	check("no setting")
	// Turned on and off again before the job ran.
	p.keep(days(MinDays), days(MinDays))
	p.keep(nil, nil)
	check("off")
	// One period does not turn on the other.
	p.keep(days(MinDays), nil)
	check("originals only")
}

// spec: summaries/Retention is opt-in
func TestOnlyWholeOldDaysGo(t *testing.T) {
	f := setup(t)
	var limit time.Time
	if err := f.owner.QueryRow(t.Context(), "SELECT first_kept_day(40)").Scan(&limit); err != nil {
		t.Fatal(err)
	}
	for hour := range 24 {
		now := at("2026-03-31 00:59").Add(time.Duration(hour) * time.Hour)
		var first time.Time
		if err := f.owner.QueryRow(t.Context(), "SELECT first_kept_day(40, $1)", now).Scan(&first); err != nil {
			t.Fatal(err)
		}
		// The day before ends 18 hours later where the clocks are last.
		if age := now.Sub(first.Add(18 * time.Hour)); age < 40*24*time.Hour || age >= 41*24*time.Hour {
			t.Errorf("at %s, %s is not the first day to keep", now, first)
		}
	}
	for i, c := range []struct {
		zone   string
		offset *int
	}{
		{"Europe/Berlin", nil}, {"Pacific/Kiritimati", nil}, {"Pacific/Pago_Pago", nil},
		{"UTC", days(1080)}, {"UTC", days(-1080)}, {"Europe/Berlin", days(330)},
	} {
		p := f.person(fmt.Sprint("p", i), c.zone)
		loc, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		if c.offset != nil {
			loc = time.FixedZone("", *c.offset*60)
		}
		var list []ingest.Reading
		midnight := time.Date(limit.Year(), limit.Month(), limit.Day(), 0, 0, 0, 0, loc)
		for n, start := range []time.Time{midnight.AddDate(0, 0, -1), midnight.Add(-time.Microsecond), midnight, midnight.AddDate(0, 0, 1)} {
			r := reading("heart_rate", "bpm", "r", 1, start, float64(n))
			r.OffsetMinutes = c.offset
			list = append(list, r)
		}
		p.send("m", list...)
		p.keep(nil, days(40))
	}
	f.settle()
	f.run()
	for i := range 6 {
		var id string
		if err := f.owner.QueryRow(t.Context(), "SELECT id::text FROM tenant WHERE name = $1", fmt.Sprint("p", i)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		p := person{f, id, ""}
		p.want(fmt.Sprint("left of case ", i), "SELECT value FROM reading ORDER BY 1", "2", "3")
		p.want(fmt.Sprint("deleted days of case ", i), closed, limit.AddDate(0, 0, -1).Format(time.DateOnly))
		p.want(fmt.Sprint("kept of case ", i), kept)
	}
}

func (p person) expire(day string) string {
	p.Helper()
	return p.list("SELECT readings, coalesce(kept, 'done') FROM source s, metric m, expire_readings(s.id, m.id, $1) WHERE m.name = 'heart_rate'", day)[0]
}

// The first day of a month in Berlin begins in the partition of the month before.
//
// spec: summaries/Retention is opt-in
// spec: summaries/Frozen summaries
func TestMonthBoundary(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "Europe/Berlin")
	p.send("m", hr("a", 1, "2026-02-28 22:59", 1), hr("a", 1, "2026-02-28 23:00", 2), hr("a", 1, "2026-03-01 00:00", 3),
		hr("a", 1, "2026-03-01 22:59", 4), hr("a", 1, "2026-03-01 23:00", 5))
	p.keep(nil, days(MinDays))
	f.settle()
	if got := p.expire("2026-03-01"); got != "3 done" {
		t.Errorf("got %s", got)
	}
	p.want("the days around", starts, "2026-02-28 22:59 1", "2026-03-01 23:00 5")
	p.want("frozen", "SELECT day::text, sum, count, frozen FROM summary WHERE hour_at IS NULL ORDER BY day",
		"2026-02-28 1 1 false", "2026-03-01 9 3 true", "2026-03-02 5 1 false")
	p.want("frozen hours", "SELECT count(*) FROM summary WHERE hour_at IS NOT NULL AND frozen", "3")
}

// spec: summaries/Retention is opt-in
func TestDaysThatHaveToStay(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "UTC")
	p.keep(nil, days(MinDays))
	source := func() string { return p.list("SELECT id FROM source")[0] }
	long := reading("steps", "count", "a", 1, at("2026-03-10 00:00"), 5000)
	long.End = long.Start.Add(24 * time.Hour)
	p.send("m", hr("a", 1, "2026-03-10 08:00", 60), hr("a", 1, "2026-03-11 08:00", 61), hr("a", 1, "2026-03-12 08:00", 62), long,
		reading("weight", "kg", "a", 1, at("2026-03-10 08:00"), 70))
	for metric, s := range map[string]summary.Setting{"steps": {Hourly: true}, "weight": {}} {
		s.Metric = metric
		if err := summary.Set(t.Context(), f.admin, p.name, s); err != nil {
			t.Fatal(err)
		}
	}
	f.run()
	p.want("before the first rebuild", kept, "2026-03-10 1 summary not up to date", "2026-03-11 1 summary not up to date", "2026-03-12 1 summary not up to date",
		"2026-03-10 1 summary not up to date", "2026-03-10 1 summary not up to date")
	f.rebuild()
	f.run()
	p.want("just summarised", kept, "2026-03-10 1 changed in the last 7 days", "2026-03-11 1 changed in the last 7 days", "2026-03-12 1 changed in the last 7 days",
		"2026-03-10 1 no summary enabled", "2026-03-10 1 no summary enabled")

	f.settle()
	f.exec("DELETE FROM summary WHERE day = '2026-03-10' AND hour_at IS NOT NULL") // one of two summaries is missing
	f.exec("UPDATE reading SET value = 99 WHERE start_at = '2026-03-11 08:00Z'")   // changed without a mark
	f.run()
	want := []string{"2026-03-10 1 summary missing or wrong", "2026-03-11 1 summary missing or wrong",
		"2026-03-10 1 no summary enabled", "2026-03-10 1 no summary enabled"}
	p.want("missing", kept, want...)
	p.want("what is gone", closed, "2026-03-12")
	p.want("nothing frozen by halves", "SELECT DISTINCT day::text FROM summary WHERE frozen", "2026-03-12")
	list, err := Status(t.Context(), f.admin)
	if err != nil || len(list) != 3 || fmt.Sprint(list[0]) != fmt.Sprintf("{anna heart_rate %s summary missing or wrong 2 2 %s %s}", source(), at("2026-03-10 00:00"), at("2026-03-11 00:00")) {
		t.Errorf("got %v, %v", list, err)
	}

	// The days were marked again, so they are summarised and go later.
	f.settle()
	f.run()
	p.want("healed", closed, "2026-03-10", "2026-03-11", "2026-03-12")
	p.want("the right figures", "SELECT day::text, sum FROM summary s JOIN metric m ON m.id = metric_id WHERE m.name = 'heart_rate' AND hour_at IS NULL ORDER BY day",
		"2026-03-10 60", "2026-03-11 99", "2026-03-12 62")
	p.want("left", kept, want[2:]...)
	p.want("without summaries", count, "2")
	p.keep(days(MinDays), nil)
	if list, err := Status(t.Context(), f.admin); err != nil || len(list) != 0 {
		t.Errorf("turned off, but got %v, %v", list, err)
	}
}

// spec: summaries/Retention is opt-in
func TestOneBadDayDoesNotStopTheRest(t *testing.T) {
	f := setup(t)
	p, other := f.person("anna", "UTC"), f.person("ben", "UTC")
	for _, q := range []person{p, other} {
		q.send("m", hr("a", 1, "2026-03-10 08:00", 60), hr("a", 1, "2026-03-11 08:00", 61), hr("a", 1, "2026-03-12 08:00", 62))
		q.keep(nil, days(MinDays))
	}
	f.settle()
	// Fails after the summary was frozen.
	f.exec(`CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RAISE EXCEPTION ''a value''; END'`)
	f.exec(fmt.Sprintf(`CREATE TRIGGER t BEFORE DELETE ON reading FOR EACH ROW
		WHEN (OLD.start_at = '2026-03-11 08:00Z' AND OLD.tenant_id = '%s') EXECUTE FUNCTION refuse()`, p.id))
	err := Run(t.Context(), f.app)
	if err == nil || !strings.Contains(err.Error(), "1 days failed and stay") || strings.Contains(err.Error(), "a value") {
		t.Errorf("got %v", err)
	}
	p.want("left", starts, "2026-03-11 08:00 61")
	p.want("reported", kept, "2026-03-11 1 failed")
	p.want("frozen", "SELECT day::text FROM summary WHERE frozen AND hour_at IS NULL ORDER BY 1", "2026-03-10", "2026-03-12")
	other.want("other tenant", count, "0")
}

// spec: summaries/Frozen summaries
// spec: raw-archive/Replay
func TestNothingComesBack(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "Europe/Berlin")
	p.send("data", hr("a", 1, "2026-03-10 08:00", 60), hr("b", 1, "2026-03-10 09:00", 80), hr("c", 1, "2026-03-10 10:00", 100),
		// 23:30 and 00:30 in Berlin. The second one belongs to the 10th in UTC.
		hr("a", 1, "2026-03-10 22:30", 70), hr("late", 1, "2026-03-10 23:30", 50))
	f.settle()
	p.keep(nil, days(MinDays))
	if got := p.expire("2026-03-10"); got != "4 done" {
		t.Fatalf("got %s", got)
	}
	day := strings.Replace(figures, "ORDER", "WHERE day = '2026-03-10' ORDER", 1)
	before := p.list(day)
	if len(before) != 5 {
		t.Fatalf("got %q", before)
	}
	check := func(what string, readings ...string) {
		t.Helper()
		f.rebuild()
		p.want(what, day, before...)
		p.want(what, starts, readings...)
		p.want(what+": marks", "SELECT count(*) FROM dirty_period", "0")
	}
	const open = "2026-03-10 23:30 50"

	if res := p.receive("late", ingest.Batch{Readings: []ingest.Reading{hr("d", 1, "2026-03-10 11:00", 200), hr("d", 1, "2026-03-11 11:00", 55)}}); res.Expired != 1 || len(res.Rejected) != 0 {
		t.Errorf("late reading: got %+v", res)
	}
	check("late reading", open, "2026-03-11 11:00 55")
	if res := p.receive("correction", ingest.Batch{Readings: []ingest.Reading{hr("a", 2, "2026-03-10 08:00", 200)}}); res.Expired != 1 {
		t.Errorf("correction: got %+v", res)
	}
	check("correction", open, "2026-03-11 11:00 55")
	p.receive("deletion", ingest.Batch{Deletions: []ingest.Deletion{{Provider: "test", RecordID: "b"}}})
	check("deletion", open, "2026-03-11 11:00 55")
	p.want("remembered deletion", "SELECT record_id FROM deleted_record", "b")

	for range 2 {
		if done, err := f.in.Replay(t.Context(), p.id, ingest.Filter{}); err != nil || done != (ingest.Replayed{Parsed: 4}) {
			t.Fatalf("got %+v, %v", done, err)
		}
		check("replay", open, "2026-03-11 11:00 55")
	}
	// Counted once per message, however often it is replayed: 3 of the first, because b is
	// deleted, and one each of the late reading and the correction.
	list, _, err := ingest.Status(t.Context(), f.admin)
	if err != nil || len(list) != 1 || list[0].Expired != 5 {
		t.Errorf("got %+v, %v", list, err)
	}

	for _, s := range []summary.Setting{{Metric: "heart_rate"}, {Metric: "heart_rate", Hourly: true}, {Metric: "heart_rate", Hourly: true, Daily: true}} {
		if err := summary.Set(t.Context(), f.admin, p.name, s); err != nil {
			t.Fatal(err)
		}
		f.exec("INSERT INTO dirty_period (tenant_id, source_id, metric_id, day) SELECT tenant_id, source_id, metric_id, day FROM expired_day")
		check(fmt.Sprint("setting ", s), open, "2026-03-11 11:00 55")
	}

	// One reading moves into the deleted day. No summary contains it now, so it stays.
	f.exec("UPDATE tenant SET time_zone = 'UTC'")
	if err := summary.Set(t.Context(), f.admin, p.name, summary.Setting{Metric: "heart_rate", Hourly: true, Daily: true}); err != nil {
		t.Fatal(err)
	}
	check("time zone", open, "2026-03-11 11:00 55")
	f.settle()
	before = p.list(day)
	f.run()
	check("time zone and another run", open)
	p.want("reported", kept, "2026-03-10 1 day was deleted before")

	p.keep(nil, nil)
	if res := p.receive("off", ingest.Batch{Readings: []ingest.Reading{hr("e", 1, "2026-03-10 11:00", 200)}}); res.Expired != 1 {
		t.Errorf("after turning retention off: got %+v", res)
	}
	check("off", open)
}

// A correction can move a record to another day. The deleted day may hold its newest
// version, and then the hidden older one must not come back.
//
// spec: summaries/Frozen summaries
// spec: raw-archive/Replay
func TestOldVersionsStayHidden(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "UTC")
	const live = "SELECT record_id FROM reading WHERE deleted_at IS NULL ORDER BY 1"
	v1 := []ingest.Reading{hr("before", 1, "2026-05-10 08:00", 50), hr("after", 1, "2026-05-10 09:00", 51), hr("other", 1, "2026-05-10 10:00", 52)}
	p.send("v1", v1...)
	run := ingest.Session{Record: hr("run", 1, "2026-05-10 08:00", 0).Record, Kind: ingest.Workout, Start: at("2026-05-10 08:00"), End: at("2026-05-10 09:00")}
	p.receive("run v1", ingest.Batch{Sessions: []ingest.Session{run}})
	p.send("v2", hr("before", 2, "2026-03-10 08:00", 60), hr("run", 2, "2026-03-10 09:00", 60))
	p.send("other", hr("x", 1, "2026-03-10 10:00", 60), hr("x", 2, "2026-03-10 11:00", 60))
	f.settle()
	p.keep(nil, days(MinDays))
	if got := p.expire("2026-03-10"); got != "3 done" {
		t.Fatalf("got %s", got)
	}
	p.want("remembered, but only what is needed", "SELECT record_id FROM expired_record ORDER BY 1", "before", "run")
	// This one moves after the deletion.
	if res := p.receive("after v2", ingest.Batch{Readings: []ingest.Reading{hr("after", 2, "2026-03-10 12:00", 60)}}); res.Expired != 1 {
		t.Errorf("got %+v", res)
	}
	p.want("moved away", live, "other")
	p.receive("v1", ingest.Batch{Readings: v1})
	if _, err := f.in.Replay(t.Context(), p.id, ingest.Filter{}); err != nil {
		t.Fatal(err)
	}
	p.want("after the old upload and a replay", live, "other")
	p.want("workouts", "SELECT record_id FROM session WHERE deleted_at IS NULL")
	// A newer version still counts.
	p.send("v3", hr("before", 3, "2026-05-10 08:00", 70))
	p.want("newer version", live, "before", "other")
}

// spec: summaries/Retention is opt-in
func TestHiddenRowsGoToo(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "UTC")
	p.send("data", hr("a", 1, "2026-03-10 08:00", 60), hr("b", 1, "2026-03-11 08:00", 60), hr("c", 1, "2026-03-11 09:00", 80))
	gone := ingest.Batch{Deletions: []ingest.Deletion{{Provider: "test", RecordID: "a"}, {Provider: "test", RecordID: "b"}}}
	p.receive("deletion", gone)
	p.keep(nil, days(MinDays))
	f.rebuild()
	f.run()
	p.want("deleted just now", kept, "2026-03-10 1 changed in the last 7 days", "2026-03-11 2 changed in the last 7 days")
	f.settle()
	f.run()
	p.want("rows", count, "0")
	p.want("days", closed, "2026-03-10", "2026-03-11")
	if _, err := f.in.Replay(t.Context(), p.id, ingest.Filter{}); err != nil {
		t.Fatal(err)
	}
	f.rebuild()
	p.want("after a replay", count, "0")
	p.want("figures", "SELECT day::text, sum, count, frozen FROM summary WHERE hour_at IS NULL", "2026-03-11 80 1 true")
	p.want("the reports stay", "SELECT record_id FROM deleted_record ORDER BY 1", "a", "b")
}

// spec: raw-archive/Originals kept by default
// spec: summaries/Retention is opt-in
func TestOriginals(t *testing.T) {
	f := setup(t)
	p, other := f.person("anna", "UTC"), f.person("ben", "UTC")
	if err := db.EnsureMonths(t.Context(), f.app, "raw_message", at("2026-02-01 00:00"), at("2026-03-01 00:00")); err != nil {
		t.Fatal(err)
	}
	insert := func(p person, status, received string, n int) {
		f.exec(`INSERT INTO raw_message (tenant_id, received_at, adapter, kind, body, sha256, status, unknown)
			SELECT $1, $2::timestamptz, 'test', 'x', '{}', sha256('{}'), $3, CASE WHEN g = 1 THEN '{"Mood": 1}'::jsonb END FROM generate_series(1, $4::int) g`, p.id, received, status, n)
	}
	for _, q := range []person{p, other} {
		insert(q, "parsed", "2026-02-28 23:59Z", 1500)
		insert(q, "parsed", "2026-03-01 00:00Z", 700)
		insert(q, "stored", "2026-02-10 00:00Z", 3)
		insert(q, "failed", "2026-02-10 00:00Z", 4)
	}
	p.send("recent", hr("a", 1, "2026-03-10 08:00", 60))
	f.settle()
	v, err := Look(t.Context(), f.admin, "anna", Policy{Originals: days(MinDays)})
	if err != nil || v.Originals.Count != 2200 || !v.Originals.From.Equal(at("2026-02-28 00:00")) || !v.Originals.To.Equal(at("2026-03-01 00:00")) ||
		v.OnlyCopy != 7 || v.Unread != 2 || v.Readings.Count != 0 {
		t.Errorf("got %+v, %v", v, err)
	}
	p.keep(days(MinDays), nil)
	if got := p.list("SELECT expire_originals()"); got[0] != "1000" {
		t.Errorf("one batch deleted %s", got)
	}
	f.run()
	const messages = "SELECT status, count(*) FROM raw_message GROUP BY 1 ORDER BY 1"
	p.want("left", messages, "failed 4", "parsed 1", "stored 3")
	p.want("readings", count, "1")
	other.want("other tenant", messages, "failed 4", "parsed 2200", "stored 3")
}

// spec: tenancy/Tenant isolation in the database
func TestTenantsDoNotMix(t *testing.T) {
	f := setup(t)
	p, other := f.person("anna", "UTC"), f.person("ben", "UTC")
	for _, q := range []person{p, other} {
		q.send("m", hr("a", 1, "2026-03-10 08:00", 60))
	}
	f.settle()
	p.keep(days(MinDays), days(MinDays))
	before := other.list(figures)
	// With the ids of the other tenant.
	id := other.list("SELECT id FROM source")[0]
	p.want("another tenant's source", "SELECT readings, kept FROM expire_readings("+id+", (SELECT id FROM metric WHERE name = 'heart_rate'), '2026-03-10')", "0 <nil>")
	other.want("no setting", "SELECT readings, kept FROM expire_readings("+id+", (SELECT id FROM metric WHERE name = 'heart_rate'), '2026-03-10')", "0 <nil>")
	f.run()
	p.want("deleted", count, "0")
	other.want("untouched", count, "1")
	other.want("untouched figures", figures, before...)
	other.send("again", hr("b", 1, "2026-03-10 09:00", 61))
	other.want("still open", count, "2")
}

// spec: summaries/Retention is opt-in
// spec: tenancy/Tenant isolation in the database
func TestTheServiceCannotDeleteDirectly(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "UTC")
	recent := time.Now().UTC().AddDate(0, 0, -MinDays).Truncate(24 * time.Hour)
	p.send("m", hr("a", 1, "2026-03-10 08:00", 60), reading("heart_rate", "bpm", "a", 1, recent, 61))
	f.settle()
	p.keep(days(MinDays), days(MinDays))
	try := func(pool *pgxpool.Pool, sql string) error {
		return db.InTenant(t.Context(), pool, p.id, func(tx pgx.Tx) error {
			_, err := tx.Exec(t.Context(), sql)
			return err
		})
	}
	code := func(err error) string {
		if pg, ok := errors.AsType[*pgconn.PgError](err); ok {
			return pg.Code
		}
		return fmt.Sprint(err)
	}
	for _, sql := range []string{
		"DELETE FROM reading", "DELETE FROM reading_2026_03", "TRUNCATE reading", "DELETE FROM raw_message", "DELETE FROM session", "DELETE FROM deleted_record",
		"UPDATE retention SET reading_days = 30", "INSERT INTO retention VALUES (current_tenant(), 30, 30)", "DELETE FROM retention",
		"DELETE FROM expired_day", "INSERT INTO expired_day SELECT current_tenant(), 1, 1, now()", "SET ROLE vitalsink_retention",
	} {
		if got := code(try(f.app, sql)); got != "42501" {
			t.Errorf("%s: got %s", sql, got)
		}
	}
	for _, sql := range []string{"SELECT expire_originals()", "SELECT expire_readings(1, 1::smallint, '2026-03-10')", "SELECT tenants_with_retention()", "SELECT tenants_with_waiting_messages()", "DELETE FROM reading"} {
		if got := code(try(f.admin, sql)); got != "42501" {
			t.Errorf("operator, %s: got %s", sql, got)
		}
	}
	if got := code(try(f.app, "SET TRANSACTION ISOLATION LEVEL REPEATABLE READ")); got != "25001" {
		t.Errorf("after the first query: got %s", got)
	}
	tx, err := f.app.BeginTx(t.Context(), pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(t.Context(), "SELECT expire_readings(1, 1::smallint, '2026-03-10')"); code(err) != "25001" {
		t.Errorf("old snapshot: got %v", err)
	}
	_ = tx.Rollback(t.Context())
	if _, err := f.app.Exec(t.Context(), "SELECT expire_originals(), expire_readings(1, 1::smallint, '2026-03-10')"); err != nil {
		t.Errorf("without a tenant: %v", err)
	}

	// Asking for a recent day does nothing, whatever the caller thinks.
	if got := p.expire(recent.Format(time.DateOnly)); got != "0 done" {
		t.Errorf("recent day: got %s", got)
	}
	p.want("both days", count, "2")
	f.run()
	p.want("the recent day", "SELECT value FROM reading", "61")
	p.want("the recent original", "SELECT count(*) FROM raw_message", "1")

	before := p.list(figures)
	for _, sql := range []string{"DELETE FROM summary WHERE frozen", "UPDATE summary SET sum = 0 WHERE frozen", "UPDATE summary SET frozen = false WHERE frozen"} {
		if err := try(f.app, sql); err != nil {
			t.Error(err)
		}
	}
	p.want("frozen figures", figures, before...)
	if _, err := f.admin.Exec(t.Context(), "INSERT INTO retention VALUES ($1, 29, NULL) ON CONFLICT (tenant_id) DO UPDATE SET original_days = 29", p.id); code(err) != "23514" {
		t.Errorf("29 days: got %v", err)
	}
}

// waitFor returns once n connections to this database wait for a lock of this type.
func (f fixture) waitFor(event string, n int) {
	f.Helper()
	for range 200 {
		var waiting int
		if err := f.owner.QueryRow(f.Context(), `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock' AND wait_event = $1`, event).Scan(&waiting); err != nil {
			f.Fatal(err)
		}
		if waiting >= n {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	f.Fatalf("not %d connections wait for %s", n, event)
}

// spec: summaries/Retention is opt-in
// spec: summaries/Late data
func TestUploadBeforeTheDeletion(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "UTC")
	p.send("m", hr("a", 1, "2026-03-10 08:00", 60))
	f.settle()
	p.keep(nil, days(MinDays))
	// Ingest has stored a reading and its mark, but not committed them.
	upload, err := f.app.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = upload.Rollback(context.Background()) }()
	for _, sql := range []string{
		"SELECT set_config('app.tenant_id', '" + p.id + "', true)",
		"SELECT pg_advisory_xact_lock(hashtextextended('vitalsink ingest " + p.id + "', 0))",
		`INSERT INTO reading SELECT tenant_id, source_id, metric_id, '2026-03-10 09:00Z', '2026-03-10 09:00Z', 80, NULL, 'b', record_version, NULL FROM reading`,
		"INSERT INTO dirty_period (tenant_id, source_id, metric_id, day) SELECT DISTINCT tenant_id, source_id, metric_id, date '2026-03-10' FROM reading",
	} {
		if _, err := upload.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 1)
	var reason string
	go func() {
		done <- db.InTenant(t.Context(), f.app, p.id, func(tx pgx.Tx) error {
			return tx.QueryRow(t.Context(), "SELECT kept FROM reading r, expire_readings(source_id, metric_id, '2026-03-10')").Scan(&reason)
		})
	}()
	f.waitFor("advisory", 1)
	if err := upload.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	p.want("both readings", count, "2")
	if reason != "summary not up to date" {
		t.Errorf("got %q", reason)
	}
	f.settle()
	f.run()
	p.want("deleted later", count, "0")
	p.want("both counted", "SELECT sum, count FROM summary WHERE hour_at IS NULL", "140 2")
}

// spec: summaries/Frozen summaries
func TestUploadAndRebuildDuringTheDeletion(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "UTC")
	p.send("m", hr("a", 1, "2026-03-10 08:00", 60), hr("a", 1, "2026-03-11 08:00", 61))
	f.settle()
	p.keep(nil, days(MinDays))
	// A lock on the row stops the deletion half way, with the summary already frozen.
	blocker, err := f.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = blocker.Rollback(context.Background()) }()
	if _, err := blocker.Exec(t.Context(), "SELECT FROM reading WHERE start_at < '2026-03-11' FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 3)
	go func() { done <- Run(t.Context(), f.app) }()
	f.waitFor("transactionid", 1)

	f.exec("INSERT INTO dirty_period (tenant_id, source_id, metric_id, day) SELECT tenant_id, source_id, metric_id, date '2026-03-10' FROM reading LIMIT 1")
	f.batches["late"] = ingest.Batch{Readings: []ingest.Reading{hr("b", 1, "2026-03-10 09:00", 200)}}
	expired := make(chan int, 1)
	go func() {
		res, err := f.in.Receive(t.Context(), p.id, ingest.Message{Adapter: "test", Kind: "x", Body: []byte("late")})
		expired <- res.Expired
		done <- err
	}()
	go func() { done <- summary.Rebuild(t.Context(), f.app) }()
	f.waitFor("advisory", 2)
	if err := blocker.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if n := <-expired; n != 1 {
		t.Errorf("the late reading was not left out")
	}
	f.rebuild()
	p.want("readings", "SELECT value FROM reading WHERE start_at < '2026-03-11'")
	p.want("figures", "SELECT sum, count, frozen FROM summary WHERE hour_at IS NULL AND day = '2026-03-10'", "60 1 true")
}

// spec: summaries/Retention is opt-in
// spec: summaries/Frozen summaries
func TestCrashBetweenDays(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "UTC")
	var list []ingest.Reading
	for d := range 5 {
		start := at("2026-02-27 08:00").AddDate(0, 0, d)
		list = append(list, reading("heart_rate", "bpm", "a", 1, start, 60), reading("heart_rate", "bpm", "a", 1, start.Add(time.Hour), 62))
	}
	p.send("m", list...)
	f.settle()
	p.keep(nil, days(MinDays))
	blocker, err := f.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = blocker.Rollback(context.Background()) }()
	if _, err := blocker.Exec(t.Context(), "SELECT FROM reading WHERE start_at = '2026-03-01 09:00Z' FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	ctx, crash := context.WithCancel(t.Context())
	go func() { done <- Run(ctx, f.app) }()
	f.waitFor("transactionid", 1)
	crash()
	if err := <-done; err == nil {
		t.Fatal("no error after the crash")
	}
	if err := blocker.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	const frozen = "SELECT day::text FROM summary WHERE frozen AND hour_at IS NULL ORDER BY 1"
	p.want("finished days", closed, "2026-02-27", "2026-02-28")
	p.want("their figures", frozen, "2026-02-27", "2026-02-28")
	p.want("whole days left", "SELECT start_at::date::text, count(*) FROM reading GROUP BY 1 ORDER BY 1", "2026-03-01 2", "2026-03-02 2", "2026-03-03 2")

	f.run()
	p.want("the rest", count, "0")
	before := p.list(figures)
	f.run()
	p.want("a second run", figures, before...)
	p.want("sums", "SELECT count(*), sum(sum), sum(count) FROM summary WHERE hour_at IS NULL AND frozen", "5 610 10")
	p.want("kept", kept)
}
