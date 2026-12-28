package imports

import (
	"bytes"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/imports/zepp"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/summary"
)

// The three tables with the same steps give them once. The same file adds nothing, a later
// one completes the last day, and an older one afterwards does not undo that.
//
// spec: history-import/Same file again
// spec: history-import/Never counted twice
// spec: history-import/Zepp Life
func TestZeppLifeTwice(t *testing.T) {
	t.Parallel()
	p, ctx := newPlace(t), t.Context()
	p.Ingester.Parsers[zepp.Name] = zepp.Parser
	p.Ingester.Parsers["live"] = ingest.Parser{Version: "1", Parse: func(ingest.Message) (ingest.Batch, error) {
		at := time.Date(2026, 3, 8, 8, 0, 0, 0, time.UTC)
		return ingest.Batch{Readings: []ingest.Reading{{Record: ingest.Record{Source: ingest.Source{Provider: "garmin"}, ID: "a", Version: at},
			Metric: "steps", Unit: "count", Value: 7000, Start: at, End: at.Add(time.Hour)}}}, nil
	}}
	file := func(stamp, last string) map[string]string {
		return map[string]string{
			"1/ACTIVITY/ACTIVITY_" + stamp + ".csv":               "\ufeffdate,steps,distance,runDistance,calories\n2026-03-08,6000,0,0,0\n2026-03-09,5000,0,0,0\n2026-03-10," + last + ",0,0,0\n",
			"1/ACTIVITY_MINUTE/ACTIVITY_MINUTE_" + stamp + ".csv": "date,time,steps\n2026-03-09,08:00,5000\n",
			"1/ACTIVITY_STAGE/ACTIVITY_STAGE_" + stamp + ".csv":   "date,start,stop,distance,calories,steps\n2026-03-09,08:00,09:00,0,0,5000\n",
			"1/SLEEP/SLEEP_" + stamp + ".csv": "date,deepSleepTime,shallowSleepTime,wakeTime,start,stop,REMTime,naps\n" +
				"2026-03-09,60,300,60,2026-03-08 22:00:00+0000,2026-03-09 05:00:00+0000,0,\n",
		}
	}
	run := func(files map[string]string) Result {
		t.Helper()
		if err := p.Add(ctx, p.anna, bytes.NewReader(pack(t, files))); err != nil {
			t.Fatal(err)
		}
		if err := p.Run(ctx); err != nil {
			t.Fatal(err)
		}
		return p.list(t, p.anna)[0].Result
	}
	check := func(when, metric, day string, want float64) {
		t.Helper()
		if err := summary.Rebuild(ctx, p.Ingester.Pool); err != nil {
			t.Fatal(err)
		}
		var v float64
		err := db.InTenant(ctx, p.Ingester.Pool, p.anna, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT coalesce(sum(sum), 0) FROM combined_day WHERE metric = $1 AND day = $2::date", metric, day).Scan(&v)
		})
		if err != nil || v != want {
			t.Errorf("%s: %s on %s: %g, want %g, %v", when, metric, day, v, want, err)
		}
	}
	early, late := file("1773144000000", "900"), file("1773230400000", "4000")
	if r := run(early); r.Found != 4 || r.New != 4 {
		t.Errorf("first: %+v", r)
	}
	check("first", "steps", "2026-03-09", 5000)
	check("first", "steps", "2026-03-10", 900)
	check("first", "sleep_duration", "2026-03-09", 360)
	before := count(t, p.Ingester.Pool, p.anna, "raw_message")
	if r := run(early); r.Found != 4 || r.New != 0 || count(t, p.Ingester.Pool, p.anna, "raw_message") != before {
		t.Errorf("same file: %+v", r)
	}
	run(late)
	check("later", "steps", "2026-03-10", 4000)
	run(file("1773144000000", "950"))
	check("older again", "steps", "2026-03-10", 4000)
	check("older again", "steps", "2026-03-09", 5000)

	if _, err := p.Ingester.Receive(ctx, p.anna, ingest.Message{Adapter: "live", Body: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	check("live", "steps", "2026-03-08", 7000)
}
