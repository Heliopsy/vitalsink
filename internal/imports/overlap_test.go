package imports

import (
	"bytes"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/imports/google"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/summary"
)

// A phone and Garmin have sent some days already, then a file of Google brings the same
// steps, once from the watch and once from the app, and older days.
//
// spec: history-import/Never counted twice
// spec: history-import/Same file again
func TestOverlapWithLiveSources(t *testing.T) {
	t.Parallel()
	p, ctx := newPlace(t), t.Context()
	p.Ingester.Parsers[google.Name] = google.Parser
	p.Ingester.Parsers["live"] = ingest.Parser{Version: "1", Parse: func(m ingest.Message) (ingest.Batch, error) {
		var b ingest.Batch
		for _, day := range []int{10, 11} {
			at := time.Date(2026, 3, day, 8, 0, 0, 0, time.UTC)
			b.Readings = append(b.Readings, ingest.Reading{Record: ingest.Record{Source: ingest.Source{Provider: string(m.Body)}, ID: at.String(), Version: at},
				Metric: "steps", Unit: "count", Value: 1000, Start: at, End: at.Add(time.Hour)})
		}
		return b, nil
	}}
	for _, provider := range []string{"health_connect", "garmin"} {
		if _, err := p.Ingester.Receive(ctx, p.anna, ingest.Message{Adapter: "live", Body: []byte(provider)}); err != nil {
			t.Fatal(err)
		}
	}
	folder := "Takeout/Google Health/Physical Activity_GoogleData/"
	files := map[string]string{
		folder + "Steps/steps_2026-03-09.csv": "timestamp,steps,data source\n" +
			"2026-03-09T08:00:00Z,700,Google Health App\n2026-03-09T08:00:00Z,800,Example Watch\n" +
			"2026-03-10T08:00:00Z,700,Google Health App\n2026-03-10T08:00:00Z,800,Example Watch\n",
		folder + "Daily Resting Heart Rate/daily_resting_heart_rate.csv": "timestamp,beats per minute,data source\n2026-03-09T00:00:00Z,55,Example Watch\n",
	}
	run := func() Result {
		t.Helper()
		if err := p.Add(ctx, p.anna, bytes.NewReader(pack(t, files))); err != nil {
			t.Fatal(err)
		}
		if err := p.Run(ctx); err != nil {
			t.Fatal(err)
		}
		i := p.list(t, p.anna)[0]
		if i.Status != "done" {
			t.Fatalf("%+v", i)
		}
		return i.Result
	}
	if r := run(); r.Found != 5 || r.New != 5 {
		t.Errorf("first: %+v", r)
	}
	combined := func(metric, day string) (v float64) {
		t.Helper()
		if err := summary.Rebuild(ctx, p.Ingester.Pool); err != nil {
			t.Fatal(err)
		}
		err := db.InTenant(ctx, p.Ingester.Pool, p.anna, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT coalesce(sum(coalesce(avg, sum)), 0) FROM combined_day WHERE metric = $1 AND day = $2::date`, metric, day).Scan(&v)
		})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	check := func(when string) {
		t.Helper()
		// The watch, not the app, and not both.
		if v := combined("steps", "2026-03-09"); v != 800 {
			t.Errorf("%s, only in the file: %g", when, v)
		}
		for _, day := range []string{"2026-03-10", "2026-03-11"} {
			if v := combined("steps", day); v != 1000 {
				t.Errorf("%s, %s from several: %g", when, day, v)
			}
		}
		if v := combined("resting_heart_rate", "2026-03-09"); v != 55 {
			t.Errorf("%s, value of a day: %g", when, v)
		}
	}
	check("first")

	before := count(t, p.Ingester.Pool, p.anna, "raw_message")
	if r := run(); r.Found != 5 || r.New != 0 || r.KnownParts != r.Parts {
		t.Errorf("same file: %+v", r)
	}
	if n := count(t, p.Ingester.Pool, p.anna, "raw_message"); n != before {
		t.Errorf("%d new originals", n-before)
	}
	// A later export: the file has grown, so its message is a new one, but not its old rows.
	files[folder+"Steps/steps_2026-03-09.csv"] += "2026-03-12T08:00:00Z,900,Example Watch\n"
	if r := run(); r.Found != 6 || r.New != 1 {
		t.Errorf("later file: %+v", r)
	}
	check("later")
	if v := combined("steps", "2026-03-12"); v != 900 {
		t.Errorf("new day: %g", v)
	}
	if n := count(t, p.Ingester.Pool, p.ben, "reading"); n != 0 {
		t.Errorf("ben has %d", n)
	}

	// Ben has the file first and connects later. The live source still comes first.
	if err := p.Add(ctx, p.ben, bytes.NewReader(pack(t, files))); err != nil {
		t.Fatal(err)
	}
	if err := p.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Ingester.Receive(ctx, p.ben, ingest.Message{Adapter: "live", Body: []byte("garmin")}); err != nil {
		t.Fatal(err)
	}
	p.anna = p.ben
	check("file first")
}
