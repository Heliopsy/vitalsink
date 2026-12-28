package summary

import (
	"crypto/sha256"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/db"
)

func (p person) token() []byte {
	h := sha256.Sum256([]byte(p.name))
	return h[:]
}

func (p person) move(zone string) {
	p.Helper()
	session := p.token()
	p.exec("INSERT INTO web_session (tenant_id, token_hash, expires_at) VALUES ($1, $2, now() + interval '1 hour') ON CONFLICT DO NOTHING", p.id, session)
	err := db.InTenant(p.Context(), p.app, p.id, func(tx pgx.Tx) error {
		ok, err := SetTimeZone(p.Context(), tx, p.id, session, zone)
		if err == nil && !ok {
			p.Error("the session is not known")
		}
		return err
	})
	if err != nil {
		p.Fatal(err)
	}
}

// spec: web-app/Change the time zone
func TestTimeZoneMovesReadingsAroundMidnight(t *testing.T) {
	f := setup(t)
	p, other := f.person("anna", "UTC"), f.person("ben", "UTC")
	s, o := p.source("watch"), other.source("watch")
	p.reading(s, "heart_rate", "2026-03-10 21:00Z", 0, 60, nil)
	p.reading(s, "heart_rate", "2026-03-10 23:30Z", 0, 80, nil)
	p.reading(s, "heart_rate", "2026-03-10 23:40Z", 0, 100, 0) // local time was UTC there
	p.reading(s, "heart_rate", "2026-03-11 08:00Z", 0, 70, nil)
	// The summer time of Berlin starts on 29 March, so the same time in UTC is one hour later.
	p.reading(s, "heart_rate", "2026-03-28 22:30Z", 0, 50, nil)
	p.reading(s, "heart_rate", "2026-03-29 22:30Z", 0, 55, nil)
	other.reading(o, "heart_rate", "2026-03-10 23:30Z", 0, 90, nil)
	p.mark(s, "heart_rate", "2026-03-10", "2026-03-11", "2026-03-28", "2026-03-29")
	other.mark(o, "heart_rate", "2026-03-10")
	f.rebuild()
	in := []string{"heart_rate 2026-03-10 60 100 240 3", "heart_rate 2026-03-11 70 70 70 1", "heart_rate 2026-03-28 50 50 50 1", "heart_rate 2026-03-29 55 55 55 1"}
	p.want("before", daily, in...)
	p.move("UTC")
	p.want("the same zone", marks, "0")

	p.move("Europe/Berlin")
	f.rebuild()
	p.want("Berlin", daily, "heart_rate 2026-03-10 60 100 160 2", "heart_rate 2026-03-11 70 80 150 2",
		"heart_rate 2026-03-28 50 50 50 1", "heart_rate 2026-03-30 55 55 55 1")
	p.want("marks", marks, "0")
	other.want("the other person", daily, "heart_rate 2026-03-10 90 90 90 1")

	p.move("UTC")
	f.rebuild()
	p.want("and back", daily, in...)
}

// spec: web-app/Change the time zone
func TestTimeZoneMovesSessionsAndWaitingData(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "UTC")
	s := p.source("watch")
	p.exec(`INSERT INTO session (tenant_id, source_id, kind, start_at, end_at, record_id, record_version)
		VALUES ($1, $2, 'sleep', '2026-03-10 15:00Z', '2026-03-10 23:00Z', 'r', now())`, p.id, s)
	p.reading(s, "heart_rate", "2026-03-10 23:30Z", 0, 80, nil)
	// Neither day was calculated before the change.
	p.mark(s, "sleep_duration", "2026-03-10")
	p.mark(s, "heart_rate", "2026-03-10")
	p.move("Pacific/Kiritimati")
	f.rebuild()
	p.want("moved", "SELECT m.name, day::text, sum FROM summary s JOIN metric m ON m.id = metric_id WHERE hour_at IS NULL ORDER BY 1",
		"heart_rate 2026-03-11 80", "sleep_duration 2026-03-11 480")
}

// The readings of 10 March were deleted when the person lived in New York.
//
// spec: web-app/Change the time zone
// spec: summaries/Frozen summaries
func TestTimeZoneNextToDeletedReadings(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "America/New_York")
	s := p.source("watch")
	for _, x := range []struct {
		start string
		value float64
	}{{"2026-03-11 12:00Z", 60}, {"2026-03-12 01:00Z", 80}, {"2026-03-12 12:00Z", 70}, {"2026-03-13 12:00Z", 75}} {
		p.reading(s, "heart_rate", x.start, 0, x.value, nil)
	}
	p.mark(s, "heart_rate", "2026-03-12", "2026-03-13")
	p.exec(`INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count, frozen)
		SELECT $1, $2, id, '2026-03-10', 40, 90, 6000, 100, true FROM metric WHERE name = 'heart_rate'`, p.id, s)
	p.exec("INSERT INTO expired_day SELECT tenant_id, source_id, metric_id, day FROM summary")
	f.rebuild()
	// Still waiting, and about to be final.
	p.mark(s, "heart_rate", "2026-03-11")

	const gone = "heart_rate 2026-03-10 40 90 6000 100"
	const closed = "heart_rate 2026-03-11 60 80 140 2"
	// The 11th in Berlin begins in the evening of the 10th in New York, which is gone. So it
	// keeps the figures it had. The 12th is whole and calculated again.
	want := []string{gone, closed, "heart_rate 2026-03-12 70 80 150 2", "heart_rate 2026-03-13 75 75 75 1"}
	for range 2 {
		p.move("Europe/Berlin")
		f.rebuild()
		p.want("Berlin", daily, want...)
		p.want("closed", "SELECT day::text, has_readings FROM expired_day ORDER BY day", "2026-03-10 false", "2026-03-11 true")
		p.want("nothing is deleted", "SELECT count(*) FROM reading", "4")
		p.move("America/New_York")
		f.rebuild()
		p.want("New York", daily, gone, closed, "heart_rate 2026-03-12 70 70 70 1", "heart_rate 2026-03-13 75 75 75 1")
	}

	// To the west, whole days follow the deleted one, so nothing has to be closed.
	q := f.person("ben", "Europe/Berlin")
	s = q.source("watch")
	q.reading(s, "heart_rate", "2026-03-11 00:30Z", 0, 60, nil) // the 10th in New York
	q.reading(s, "heart_rate", "2026-03-11 12:00Z", 0, 70, nil)
	q.mark(s, "heart_rate", "2026-03-11")
	q.exec(`INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count, frozen)
		SELECT $1, $2, id, '2026-03-10', 40, 90, 6000, 100, true FROM metric WHERE name = 'heart_rate'`, q.id, s)
	q.exec("INSERT INTO expired_day SELECT tenant_id, source_id, metric_id, day FROM summary WHERE frozen AND tenant_id = $1", q.id)
	f.rebuild()
	q.move("America/New_York")
	f.rebuild()
	q.want("to the west", daily, gone, "heart_rate 2026-03-11 70 70 70 1")
	q.want("closed", "SELECT day::text FROM expired_day", "2026-03-10")
}

// Data that arrives with its own local time does not follow the person, so its days stay whole.
//
// spec: web-app/Change the time zone
func TestTimeZoneKeepsDaysWithLocalTime(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "America/New_York")
	s := p.source("watch")
	p.reading(s, "heart_rate", "2026-03-11 05:00Z", 0, 60, -300)
	p.mark(s, "heart_rate", "2026-03-11")
	p.exec("INSERT INTO expired_day SELECT $1, $2, id, '2026-03-10' FROM metric WHERE name = 'heart_rate'", p.id, s)
	f.rebuild()
	p.move("Europe/Berlin")
	f.rebuild()
	p.want("figures", daily, "heart_rate 2026-03-11 60 60 60 1")
	p.want("closed", "SELECT day::text FROM expired_day", "2026-03-10")
	p.reading(s, "heart_rate", "2026-03-11 06:00Z", 0, 80, -300)
	p.mark(s, "heart_rate", "2026-03-11")
	f.rebuild()
	p.want("still open", daily, "heart_rate 2026-03-11 60 80 140 2")
}

// spec: web-app/Change the time zone
func TestTimeZoneNeedsTheOwnSession(t *testing.T) {
	f := setup(t)
	p, other := f.person("anna", "UTC"), f.person("ben", "UTC")
	other.move("UTC") // makes a session
	try := func(sql string, args ...any) error {
		return db.InTenant(t.Context(), f.app, p.id, func(tx pgx.Tx) error {
			_, err := tx.Exec(t.Context(), sql, args...)
			return err
		})
	}
	for _, sql := range []string{"SELECT web_set_time_zone($1, 'Europe/Berlin')", "UPDATE tenant SET time_zone = 'Europe/Berlin' WHERE $1 IS NOT NULL",
		"SELECT prepare_time_zone('Europe/Berlin') WHERE $1 IS NOT NULL"} {
		if err := try(sql, other.token()); !db.Refused(err) {
			t.Errorf("%s: got %v", sql, err)
		}
	}
	if n := f.count("SELECT count(*) FROM tenant WHERE time_zone <> 'UTC'"); n != 0 {
		t.Errorf("%d zones changed", n)
	}
	err := db.InTenant(t.Context(), f.app, p.id, func(tx pgx.Tx) error {
		ok, err := SetTimeZone(t.Context(), tx, p.id, make([]byte, 32), "Europe/Berlin")
		if ok {
			t.Error("changed without a session")
		}
		return err
	})
	if err != nil {
		t.Error(err)
	}
}

// All days of some years in many metrics, because the person waits for the answer.
//
// spec: web-app/Change the time zone
func TestTimeZoneOfALongHistory(t *testing.T) {
	f := setup(t)
	p := f.person("anna", "America/New_York")
	s := p.source("watch")
	p.exec(`INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count, frozen)
		SELECT $1, $2, m.id, d::date, 1, 1, 1, 1, d < '2024-01-01' FROM metric m, generate_series('2021-01-01'::date, '2026-01-01', '1 day') d`, p.id, s)
	p.exec("INSERT INTO expired_day SELECT tenant_id, source_id, metric_id, day FROM summary WHERE frozen")
	p.exec("ANALYZE summary, expired_day")
	start := time.Now()
	p.move("Europe/Berlin")
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("took %s", took)
	} else {
		t.Logf("took %s", took)
	}
}
