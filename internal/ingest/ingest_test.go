package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/db"
	"github.com/thereisnotime/vitalsink/internal/testdb"
)

type fixture struct {
	*Ingester
	owner, admin *pgxpool.Pool
	tenant       string
	mu           *sync.Mutex
	batches      map[string]Batch // what the test parser finds in each body
}

// setup has one tenant in Berlin and a parser that returns prepared batches.
func setup(t *testing.T) fixture {
	t.Helper()
	d := testdb.New(t)
	f := fixture{owner: testdb.Pool(t, d.OwnerURL), admin: testdb.Pool(t, d.AdminURL), mu: &sync.Mutex{}, batches: map[string]Batch{}}
	f.Ingester = &Ingester{Pool: testdb.Pool(t, d.AppURL), Parsers: map[string]Parser{"test": {Version: "1", Parse: func(m Message) (Batch, error) {
		if string(m.Body) == "panic" {
			panic("a value")
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		b, ok := f.batches[string(m.Body)]
		if !ok {
			return Batch{}, errors.New("error at position 1")
		}
		return b, nil
	}}}}
	err := f.admin.QueryRow(t.Context(), "INSERT INTO tenant (name, time_zone) VALUES ('anna', 'Europe/Berlin') RETURNING id::text").Scan(&f.tenant)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f fixture) receive(body string, b Batch) (Result, error) {
	f.mu.Lock()
	f.batches[body] = b
	f.mu.Unlock()
	return f.Receive(context.Background(), f.tenant, Message{Adapter: "test", Kind: "batch", Body: []byte(body)})
}

// send expects everything in the batch to be accepted.
func (f fixture) send(t *testing.T, body string, b Batch) {
	t.Helper()
	res, err := f.receive(body, b)
	if err != nil || len(res.Rejected)+len(res.Unknown) != 0 {
		t.Fatalf("%s: %+v, %v", body, res, err)
	}
}

// list returns the first column of a query, as the service sees it.
func (f fixture) list(t *testing.T, sql string) []string {
	t.Helper()
	var out []string
	err := db.InTenant(t.Context(), f.Pool, f.tenant, func(tx pgx.Tx) error {
		rows, err := tx.Query(t.Context(), sql)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (f fixture) want(t *testing.T, sql string, want ...string) {
	t.Helper()
	if got := f.list(t, sql); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

const (
	visible = `SELECT concat_ws(' ', m.name, to_char(start_at AT TIME ZONE 'UTC', 'MM-DD HH24:MI'), value)
		FROM reading r JOIN metric m ON m.id = r.metric_id WHERE deleted_at IS NULL ORDER BY 1`
	stages = `SELECT concat_ws(' ', to_char(g.start_at AT TIME ZONE 'UTC', 'MM-DD HH24:MI'), stage)
		FROM session s JOIN session_stage g ON g.session_id = s.id WHERE s.deleted_at IS NULL AND g.deleted_at IS NULL ORDER BY 1`
	sessions = `SELECT concat_ws(' ', kind, to_char(start_at AT TIME ZONE 'UTC', 'MM-DD HH24:MI'), to_char(end_at AT TIME ZONE 'UTC', 'MM-DD HH24:MI'))
		FROM session WHERE deleted_at IS NULL ORDER BY 1`
	// There may be several marks for a day.
	dirty = `SELECT DISTINCT concat_ws(' ', m.name, day) FROM dirty_period d JOIN metric m ON m.id = d.metric_id ORDER BY 1`
	// Everything the parser wrote, hidden rows included.
	everything = `SELECT r::text FROM (SELECT source_id, metric_id, start_at, end_at, value, offset_minutes, record_id, record_version, deleted_at IS NULL FROM reading) r
		UNION ALL SELECT s::text FROM (SELECT id, source_id, kind, start_at, end_at, record_version, deleted_at IS NULL FROM session) s
		UNION ALL SELECT g::text FROM (SELECT session_id, start_at, end_at, stage, record_version, deleted_at IS NULL FROM session_stage) g
		UNION ALL SELECT d::text FROM deleted_record d ORDER BY 1`
)

func (f fixture) clearDirty(t *testing.T) {
	t.Helper()
	f.list(t, "WITH d AS (DELETE FROM dirty_period RETURNING 1) SELECT '' FROM d")
}

func at(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", s)
	if err != nil {
		panic(err)
	}
	return t
}

var phone = Source{Provider: "health-connect", App: "app"}

// version is the given minute of a day after all test data and long before today.
func version(n int) time.Time { return at("2026-06-01 00:00").Add(time.Duration(n) * time.Minute) }

func hr(id string, v int, start string, value float64) Reading {
	return Reading{Record: Record{phone, id, version(v)}, Metric: "heart_rate", Unit: "bpm", Value: value, Start: at(start), End: at(start)}
}

func night(v int, start, end string, stages ...Stage) Session {
	return Session{Record: Record{phone, "night", version(v)}, Kind: Sleep, Start: at(start), End: at(end), Stages: stages}
}

func stage(name, start, end string) Stage { return Stage{name, at(start), at(end)} }

func readings(r ...Reading) Batch { return Batch{Readings: r} }

func deleted(ids ...string) Batch {
	var b Batch
	for _, id := range ids {
		b.Deletions = append(b.Deletions, Deletion{phone.Provider, id})
	}
	return b
}

const messages = "SELECT concat_ws(' ', status, parser_version, convert_from(body, 'UTF8')) FROM raw_message ORDER BY received_at"

// spec: raw-archive/Originals stored first
func TestThreeOutcomes(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	f.send(t, "good", readings(hr("a", 1, "2026-03-10 08:00", 60)))
	for _, body := range []string{"bad", "panic"} {
		_, err := f.Receive(ctx, f.tenant, Message{Adapter: "test", Kind: "batch", Body: []byte(body)})
		if !errors.Is(err, ErrUnparseable) || strings.Contains(err.Error(), "a value") {
			t.Fatalf("%s: got %v", body, err)
		}
	}
	f.want(t, messages, "parsed 1 good", "failed 1 bad", "failed 1 panic")

	// The first transaction works and the second one does not.
	exec(t, f.owner, "REVOKE INSERT ON reading FROM vitalsink_app")
	b := readings(hr("b", 1, "2026-03-10 09:00", 61))
	if _, err := f.receive("fault", b); err == nil || errors.Is(err, ErrUnparseable) {
		t.Fatalf("temporary fault: got %v", err)
	}
	f.want(t, messages+" DESC LIMIT 1", "stored fault")
	exec(t, f.owner, "GRANT INSERT ON reading TO vitalsink_app")

	// The sender retries, and later a replay picks up the first copy.
	f.send(t, "fault", b)
	done, err := f.Replay(ctx, f.tenant, Filter{Status: "stored"})
	if err != nil || done != (Replayed{Parsed: 1}) {
		t.Fatalf("got %+v, %v", done, err)
	}
	f.want(t, visible, "heart_rate 03-10 08:00 60", "heart_rate 03-10 09:00 61")

	exec(t, f.owner, "REVOKE INSERT ON raw_message FROM vitalsink_app")
	if _, err := f.receive("unstored", b); err == nil || errors.Is(err, ErrUnparseable) {
		t.Fatalf("not stored: got %v", err)
	}
	if n := len(f.list(t, messages)); n != 5 {
		t.Fatalf("%d originals", n)
	}
}

// spec: health-data/No duplicate rows
func TestRepeatedUploadChangesNothing(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := readings(hr("a", 1, "2026-03-10 08:00", 60), hr("a", 1, "2026-03-10 08:01", 61))
	f.send(t, "m", b)
	before := f.list(t, everything)
	f.clearDirty(t)
	f.send(t, "m", b)
	f.want(t, everything, before...)
	f.want(t, dirty)
}

// spec: health-data/Corrections
func TestCorrections(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.send(t, "v2", readings(hr("a", 2, "2026-03-10 08:00", 60), hr("a", 2, "2026-03-31 08:00", 61), hr("other", 1, "2026-03-10 08:00", 70)))
	f.clearDirty(t)

	f.send(t, "late v1", readings(hr("a", 1, "2026-03-10 07:00", 50), hr("a", 1, "2026-03-10 08:00", 51)))
	f.want(t, visible, "heart_rate 03-10 08:00 60", "heart_rate 03-10 08:00 70", "heart_rate 03-31 08:00 61")
	f.want(t, dirty)

	// The new version moves one value to another month and drops the other.
	f.send(t, "v3", readings(hr("a", 3, "2026-04-02 08:00", 62), hr("a", 3, "2026-03-10 08:00", 60)))
	f.want(t, visible, "heart_rate 03-10 08:00 60", "heart_rate 03-10 08:00 70", "heart_rate 04-02 08:00 62")
	f.want(t, dirty, "heart_rate 2026-03-31", "heart_rate 2026-04-02")

	// Two versions in one message: only the newer one counts.
	f.send(t, "v4 and v5", readings(hr("a", 5, "2026-04-03 08:00", 65), hr("a", 4, "2026-04-04 08:00", 64)))
	f.want(t, visible, "heart_rate 03-10 08:00 70", "heart_rate 04-03 08:00 65")
}

// spec: health-data/Corrections
func TestSplitRecord(t *testing.T) {
	t.Parallel()
	f := setup(t)
	one := Batch{
		Readings: []Reading{hr("a", 1, "2026-03-10 08:00", 60)},
		Sessions: []Session{night(1, "2026-03-09 22:00", "2026-03-10 02:00", stage(Light, "2026-03-09 22:00", "2026-03-10 02:00"))},
	}
	two := Batch{
		Readings: []Reading{hr("a", 1, "2026-03-10 08:01", 61)},
		Sessions: []Session{night(1, "2026-03-10 02:00", "2026-03-10 06:00", stage(Deep, "2026-03-10 02:00", "2026-03-10 06:00"))},
	}
	f.send(t, "2", two)
	f.send(t, "1", one)
	f.want(t, visible, "heart_rate 03-10 08:00 60", "heart_rate 03-10 08:01 61")
	f.want(t, sessions, "sleep 03-09 22:00 03-10 06:00")
	f.want(t, stages, "03-09 22:00 light", "03-10 02:00 deep")

	// Both parts in one message.
	f = setup(t)
	f.send(t, "both", Batch{Sessions: append(two.Sessions, one.Sessions...)})
	f.want(t, sessions, "sleep 03-09 22:00 03-10 06:00")
	f.want(t, stages, "03-09 22:00 light", "03-10 02:00 deep")
}

// spec: health-data/Corrections
func TestCorrectedNight(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.send(t, "v1", Batch{Sessions: []Session{night(1, "2026-03-09 22:00", "2026-03-10 06:00",
		stage(Light, "2026-03-09 22:00", "2026-03-10 01:00"), stage(Awake, "2026-03-10 01:00", "2026-03-10 02:00"), stage(Deep, "2026-03-10 02:00", "2026-03-10 06:00"))}})
	f.want(t, dirty, "sleep_duration 2026-03-10")
	f.clearDirty(t)
	// It now ends before midnight in Berlin, so it belongs to the day before.
	f.send(t, "v2", Batch{Sessions: []Session{night(2, "2026-03-09 20:00", "2026-03-09 22:30", stage(REM, "2026-03-09 22:00", "2026-03-09 22:30"))}})
	f.want(t, sessions, "sleep 03-09 20:00 03-09 22:30")
	f.want(t, stages, "03-09 22:00 rem")
	f.want(t, dirty, "sleep_duration 2026-03-09", "sleep_duration 2026-03-10")

	f.send(t, "late v1", Batch{Sessions: []Session{night(1, "2026-03-09 22:00", "2026-03-10 06:00", stage(Light, "2026-03-10 04:00", "2026-03-10 05:00"))}})
	f.want(t, stages, "03-09 22:00 rem")

	// The record is not a session any more.
	f.send(t, "v3", readings(hr("night", 3, "2026-03-10 08:00", 60)))
	f.want(t, sessions)
	f.want(t, visible, "heart_rate 03-10 08:00 60")
}

// spec: health-data/Deletions from the source
func TestDeletions(t *testing.T) {
	t.Parallel()
	f := setup(t)
	run := Session{Record: Record{phone, "run", version(1)}, Kind: Workout, Activity: "running",
		Start: at("2026-03-10 22:30"), End: at("2026-03-10 23:30"), Details: json.RawMessage(`{"distance": 5000}`)}
	data := Batch{Readings: []Reading{hr("a", 1, "2026-03-10 08:00", 60), hr("b", 1, "2026-03-10 09:00", 61), hr("run", 1, "2026-03-10 22:40", 150)},
		Sessions: []Session{run, night(1, "2026-03-09 22:00", "2026-03-10 06:00", stage(Deep, "2026-03-09 22:00", "2026-03-10 06:00"))}}
	f.send(t, "data", data)
	f.clearDirty(t)

	f.send(t, "delete", deleted("a", "run", "night", "never seen"))
	f.want(t, visible, "heart_rate 03-10 09:00 61")
	f.want(t, sessions)
	f.want(t, "SELECT stage FROM session_stage WHERE deleted_at IS NULL")
	f.want(t, "SELECT record_id FROM reading WHERE deleted_at IS NOT NULL ORDER BY 1", "a", "run")
	// The workout starts at 23:30 in Berlin.
	f.want(t, dirty, "heart_rate 2026-03-10", "sleep_duration 2026-03-10", "workout_duration 2026-03-10")

	// The phone repeats its upload, adds a part it had not sent, and sends what was deleted first.
	data.Readings = append(data.Readings, hr("a", 1, "2026-03-10 08:01", 60), hr("never seen", 1, "2026-03-10 10:00", 62))
	f.send(t, "data again", data)
	f.want(t, visible, "heart_rate 03-10 09:00 61")
	f.want(t, sessions)

	// The record comes back with a version from after the deletion.
	back := hr("a", 0, "2026-03-10 08:00", 63)
	back.Version = time.Now().Add(time.Minute)
	f.send(t, "back", readings(back))
	want := []string{"heart_rate 03-10 08:00 63", "heart_rate 03-10 09:00 61"}
	f.want(t, visible, want...)
	if _, err := f.Replay(t.Context(), f.tenant, Filter{}); err != nil {
		t.Fatal(err)
	}
	f.want(t, visible, want...)
	f.send(t, "delete once more", deleted("a"))
	f.want(t, visible, "heart_rate 03-10 09:00 61")
}

// spec: health-data/Deletions from the source
func TestDeletionCoversWhatIsKnown(t *testing.T) {
	t.Parallel()
	f := setup(t)
	// The clock of the phone is a day ahead, and another app wrote a record with this id.
	r := hr("a", 0, "2026-03-10 08:00", 60)
	r.Version = time.Now().Add(24 * time.Hour)
	other := r
	other.Source.App = "other app"
	f.send(t, "data", readings(r, other))
	f.send(t, "delete", deleted("a"))
	f.want(t, visible)
	f.send(t, "data", readings(r))
	f.want(t, visible)

	// In one message, the deletion is the final word.
	b := deleted("b")
	b.Readings = []Reading{hr("b", 1, "2026-03-10 08:00", 60)}
	f.send(t, "both", b)
	f.want(t, visible)
}

// spec: health-data/Deletions from the source
func TestSnapshotReplacesOnlyItsPeriod(t *testing.T) {
	t.Parallel()
	f := setup(t)
	add := func(id string, v int, kind, start, end string) Session {
		return Session{Record: Record{phone, id, version(v)}, Kind: kind, Activity: map[string]string{Workout: "running"}[kind], Start: at(start), End: at(end)}
	}
	other := add("other source", 1, Sleep, "2026-03-10 01:00", "2026-03-10 02:00")
	other.Source.App = "other app"
	f.send(t, "before", Batch{Sessions: []Session{
		add("crosses the start", 1, Sleep, "2026-03-08 22:00", "2026-03-09 06:00"),
		add("left out", 1, Sleep, "2026-03-09 22:00", "2026-03-10 06:00"),
		add("repeated", 1, Sleep, "2026-03-10 22:00", "2026-03-11 06:00"),
		add("newer", 3, Sleep, "2026-03-11 22:00", "2026-03-12 06:00"),
		add("workout", 1, Workout, "2026-03-10 10:00", "2026-03-10 11:00"),
		other,
	}})
	f.send(t, "snapshot", Batch{
		Sessions: []Session{
			add("repeated", 2, Sleep, "2026-03-10 22:00", "2026-03-11 06:00"),
			add("new id", 2, Sleep, "2026-03-09 22:00", "2026-03-10 06:30"),
		},
		Snapshots: []Snapshot{{Source: phone, Kind: Sleep, Start: at("2026-03-09 00:00"), End: at("2026-03-13 00:00"), Version: version(2)}},
	})
	const shown = `SELECT record_id FROM session WHERE deleted_at IS NULL ORDER BY record_id COLLATE "C"`
	want := []string{"crosses the start", "new id", "newer", "other source", "repeated", "workout"}
	f.want(t, shown, want...)
	if _, err := f.Replay(t.Context(), f.tenant, Filter{}); err != nil {
		t.Fatal(err)
	}
	f.want(t, shown, want...)
}

// spec: health-data/Local time
func TestDaysFollowTheOffset(t *testing.T) {
	t.Parallel()
	f := setup(t)
	r := hr("a", 1, "2026-03-10 23:30", 60)
	f.send(t, "no offset", readings(r))
	f.want(t, dirty, "heart_rate 2026-03-11") // Berlin
	f.clearDirty(t)
	r.OffsetMinutes = new(-300)
	f.send(t, "offset", readings(r))
	f.want(t, dirty, "heart_rate 2026-03-10", "heart_rate 2026-03-11")

	// Only the version changed, so there is nothing to summarise.
	f.clearDirty(t)
	r.Version = version(2)
	f.send(t, "version", readings(r))
	f.want(t, dirty)
}

// spec: health-data/Unknown data is kept
func TestInvalidAndUnknownItems(t *testing.T) {
	t.Parallel()
	f := setup(t)
	good := hr("good", 1, "2026-03-10 08:00", 60)
	with := func(id string, change func(*Reading)) Reading {
		r := good
		r.ID = id
		change(&r)
		return r
	}
	b := Batch{
		Readings: []Reading{
			with("nan", func(r *Reading) { r.Value = math.NaN() }),
			with("infinite", func(r *Reading) { r.Value = math.Inf(-1) }),
			with("huge", func(r *Reading) { r.Value = 1e300 }),
			with("backwards", func(r *Reading) { r.End = r.Start.Add(-time.Second) }),
			with("old", func(r *Reading) { r.Start = at("1969-12-31 23:59") }),
			with("future", func(r *Reading) { r.Start = time.Now().AddDate(0, 0, 60); r.End = r.Start }),
			with("no version", func(r *Reading) { r.Version = time.Time{} }),
			with("offset", func(r *Reading) { r.OffsetMinutes = new(1081) }),
			with("", func(*Reading) {}),
			with("nul\x00", func(*Reading) {}),
			with("unknown metric", func(r *Reading) { r.Metric = "mood\x1b[2J" }),
			with("unknown unit", func(r *Reading) { r.Unit = "beats" }),
			with("calculated", func(r *Reading) { r.Metric = "sleep_duration"; r.Unit = "min" }),
			good,
		},
		Sessions: []Session{
			night(1, "2026-03-09 22:00", "2026-03-10 06:00",
				stage("dreaming", "2026-03-09 22:00", "2026-03-09 23:00"),
				stage(Deep, "2026-03-10 02:00", "2026-03-10 01:00"),
				stage(UnknownStage, "2026-03-10 03:00", "2026-03-10 04:00")),
			{Record: Record{phone, "nap", version(1)}, Kind: "nap", Start: at("2026-03-10 12:00"), End: at("2026-03-10 13:00")},
			{Record: Record{phone, "details", version(1)}, Kind: Workout, Start: at("2026-03-10 12:00"), End: at("2026-03-10 13:00"), Details: json.RawMessage(`{`)},
		},
		Deletions: []Deletion{{phone.Provider, ""}},
		Unknown:   map[string]int{"Mindfulness": 3},
	}
	res, err := f.receive("mixed", b)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range res.Rejected {
		got = append(got, r.RecordID)
	}
	want := []string{"nan", "infinite", "huge", "backwards", "old", "future", "no version", "offset", "", "nul\x00", "night", "night", "details", ""}
	if !slices.Equal(got, want) {
		t.Errorf("rejected %q, want %q", got, want)
	}
	f.want(t, visible, "heart_rate 03-10 08:00 60")
	f.want(t, stages, "03-10 03:00 unknown")

	unknown := []string{"Mindfulness 3", "heart_rate [beats] 1", "mood?[2J 1", "session nap 1", "sleep_duration 1"}
	check := func() {
		t.Helper()
		adapters, types, err := Status(t.Context(), f.admin)
		if err != nil || len(adapters) != 1 || adapters[0].Rejected != len(want) {
			t.Fatalf("got %+v, %v", adapters, err)
		}
		var got []string
		for _, u := range types {
			got = append(got, fmt.Sprint(u.Name, " ", u.Count))
		}
		slices.Sort(got)
		if !slices.Equal(got, unknown) {
			t.Fatalf("got %q, want %q", got, unknown)
		}
	}
	check()
	if _, err := f.Replay(t.Context(), f.tenant, Filter{}); err != nil {
		t.Fatal(err)
	}
	check() // not counted twice
}

// spec: raw-archive/Replay
func TestReplay(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	f.send(t, "1", Batch{Readings: []Reading{hr("a", 1, "2026-03-10 08:00", 60), hr("b", 1, "2026-03-10 08:00", 70)},
		Sessions: []Session{night(1, "2026-03-09 22:00", "2026-03-10 06:00", stage(Deep, "2026-03-09 22:00", "2026-03-10 06:00"))}})
	f.send(t, "2", readings(hr("a", 2, "2026-04-10 08:00", 61)))
	f.send(t, "3", deleted("b"))
	if _, err := f.Receive(ctx, f.tenant, Message{Adapter: "test", Kind: "batch", Body: []byte("4")}); !errors.Is(err, ErrUnparseable) {
		t.Fatal(err)
	}
	before := f.list(t, everything)
	for range 2 {
		done, err := f.Replay(ctx, f.tenant, Filter{})
		if err != nil || done != (Replayed{Parsed: 3, Failed: 1}) {
			t.Fatalf("got %+v, %v", done, err)
		}
		f.want(t, everything, before...)
	}

	// A better parser reads the failed message and converts another one differently.
	f.batches["4"] = readings(hr("c", 1, "2026-03-10 09:00", 80))
	f.batches["2"] = readings(hr("a", 2, "2026-04-10 08:00", 62))
	p := f.Parsers["test"]
	p.Version = "2"
	f.Parsers["test"] = p
	for _, c := range []struct {
		filter Filter
		want   Replayed
	}{
		{Filter{Status: "failed"}, Replayed{Parsed: 1}},
		{Filter{Status: "failed"}, Replayed{}},
		{Filter{Adapter: "other"}, Replayed{}},
		{Filter{To: time.Now().Add(-time.Hour)}, Replayed{}},
		{Filter{From: time.Now()}, Replayed{}},
		{Filter{Adapter: "test", From: time.Now().Add(-time.Hour)}, Replayed{Parsed: 4}},
	} {
		if done, err := f.Replay(ctx, f.tenant, c.filter); err != nil || done != c.want {
			t.Fatalf("%+v: got %+v, %v", c.filter, done, err)
		}
	}
	f.want(t, visible, "heart_rate 03-10 09:00 80", "heart_rate 04-10 08:00 62")
	f.want(t, messages, "parsed 2 1", "parsed 2 2", "parsed 2 3", "parsed 2 4")

	delete(f.Parsers, "test")
	if done, err := f.Replay(ctx, f.tenant, Filter{}); err != nil || done != (Replayed{Skipped: 4}) {
		t.Fatalf("got %+v, %v", done, err)
	}
}

// spec: raw-archive/Originals stored first
// spec: raw-archive/Replay
func TestWaitingMessagesGetParsed(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	ben := f
	if err := f.admin.QueryRow(ctx, "INSERT INTO tenant (name) VALUES ('ben') RETURNING id::text").Scan(&ben.tenant); err != nil {
		t.Fatal(err)
	}
	// What a crash leaves behind, some minutes ago.
	left := func(f fixture, adapter, body string, age time.Duration) {
		t.Helper()
		f.batches[body] = readings(hr(body, 1, "2026-03-10 08:00", 60))
		m := Message{Adapter: adapter, Kind: "batch", Body: []byte(body), ReceivedAt: micro(time.Now().Add(-age))}
		if err := f.store(ctx, f.tenant, &m); err != nil {
			t.Fatal(err)
		}
	}
	left(f, "test", "old", waitingAge+time.Minute)
	left(f, "test", "running", receiveLimit)
	left(f, "unknown", "no parser", waitingAge+time.Minute)
	left(ben, "test", "ben", waitingAge+time.Minute)
	if _, err := f.Receive(ctx, f.tenant, Message{Adapter: "test", Kind: "batch", Body: []byte("bad")}); !errors.Is(err, ErrUnparseable) {
		t.Fatal(err)
	}
	f.batches["bad"] = Batch{} // only an explicit replay may try it again

	parsers := f.Parsers
	f.Parsers = nil
	if err := f.ParseWaiting(ctx); err != nil {
		t.Fatal(err)
	}
	const state = "SELECT concat_ws(' ', convert_from(body, 'UTF8'), status) FROM raw_message ORDER BY 1"
	f.want(t, state, "bad failed", "no parser stored", "old stored", "running stored")
	f.Parsers = parsers
	for range 2 {
		if err := f.ParseWaiting(ctx); err != nil {
			t.Fatal(err)
		}
		f.want(t, state, "bad failed", "no parser stored", "old parsed", "running stored")
		f.want(t, visible, "heart_rate 03-10 08:00 60")
		ben.want(t, state, "ben parsed")
	}
}

// spec: health-data/Corrections
func TestConcurrentUploadsOfOneRecord(t *testing.T) {
	t.Parallel()
	f := setup(t)
	for round := range 10 {
		id := fmt.Sprint("r", round)
		var wg sync.WaitGroup
		for v := 1; v <= 6; v++ {
			// Each version has two parts, and every version has other times.
			for part := range 2 {
				wg.Go(func() {
					start := at("2026-03-10 00:00").Add(time.Duration(v*60+part) * time.Minute)
					r := hr(id, v, "2026-03-10 00:00", float64(v))
					r.Start, r.End = start, start
					if _, err := f.receive(fmt.Sprint(id, v, part), readings(r)); err != nil {
						t.Error(err)
					}
				})
			}
		}
		wg.Wait()
		f.want(t, "SELECT to_char(start_at AT TIME ZONE 'UTC', 'HH24:MI') FROM reading WHERE deleted_at IS NULL AND record_id = '"+id+"' ORDER BY 1", "06:00", "06:01")
	}
}

// spec: tenancy/Tenant isolation in the database
func TestTenantsDoNotMix(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ben := f
	if err := f.admin.QueryRow(t.Context(), "INSERT INTO tenant (name) VALUES ('ben') RETURNING id::text").Scan(&ben.tenant); err != nil {
		t.Fatal(err)
	}
	f.send(t, "m", readings(hr("a", 1, "2026-03-10 08:00", 60)))
	ben.send(t, "m", readings(hr("a", 1, "2026-03-10 08:00", 60)))
	ben.send(t, "d", deleted("a"))
	f.want(t, visible, "heart_rate 03-10 08:00 60")
	ben.want(t, visible)
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}

// spec: health-data/Corrections
func TestPartsJoinTheirDetails(t *testing.T) {
	t.Parallel()
	f := setup(t)
	part := func(v int, details string) Session {
		return Session{Record: Record{phone, "run", version(v)}, Kind: Workout, Start: at("2026-03-10 12:00"), End: at("2026-03-10 13:00"), Details: json.RawMessage(details)}
	}
	const details = "SELECT details::text FROM session"
	f.send(t, "one message", Batch{Sessions: []Session{part(1, `{"route": 1, "steps": 1}`), part(1, `{"steps": 2}`)}})
	f.want(t, details, `{"route": 1, "steps": 2}`)
	f.send(t, "another", Batch{Sessions: []Session{part(1, `{"steps": 3, "curve": 3}`)}})
	f.want(t, details, `{"curve": 3, "route": 1, "steps": 3}`)
	f.send(t, "newer", Batch{Sessions: []Session{part(2, `{"steps": 4}`)}})
	f.want(t, details, `{"steps": 4}`)

	res, err := f.receive("older", Batch{Sessions: []Session{part(1, `{"steps": 1}`)}})
	if err != nil || !slices.Equal(res.Outdated, []string{"run"}) {
		t.Fatalf("got %+v, %v", res, err)
	}
	f.want(t, details, `{"steps": 4}`)
}
