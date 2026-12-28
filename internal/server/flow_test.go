package server

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/thereisnotime/vitalsink/internal/config"
	"github.com/thereisnotime/vitalsink/internal/db"
	"github.com/thereisnotime/vitalsink/internal/ingest"
	"github.com/thereisnotime/vitalsink/internal/testdb"
)

// Follows one message through the running service: original, readings, job, combined view.
//
// spec: summaries/Late data
// spec: source-priority/One source shown
func TestMessageBecomesOneCombinedDay(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	admin, app := testdb.Pool(t, d.AdminURL), testdb.Pool(t, d.AppURL)
	var tenant string
	err := admin.QueryRow(t.Context(), "INSERT INTO tenant (name, time_zone) VALUES ('anna', 'Europe/Berlin') RETURNING id::text").Scan(&tenant)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 6, 1, 22, 30, 0, 0, time.UTC) // already June 2 in Berlin
	steps := func(device string, count float64) ingest.Reading {
		return ingest.Reading{
			Record: ingest.Record{Source: ingest.Source{Provider: "test", Device: device}, ID: device, Version: at},
			Metric: "steps", Unit: "count", Value: count, Start: at, End: at.Add(10 * time.Minute),
		}
	}
	in := ingest.Ingester{Pool: app, Parsers: map[string]ingest.Parser{"test": {Version: "1", Parse: func(m ingest.Message) (ingest.Batch, error) {
		return ingest.Batch{Readings: []ingest.Reading{steps(string(m.Body), 4000)}}, nil
	}}}}
	for _, device := range []string{"phone", "watch"} {
		if _, err := in.Receive(t.Context(), tenant, ingest.Message{Adapter: "test", Kind: "steps", Body: []byte(device)}); err != nil {
			t.Fatal(err)
		}
	}

	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, config.Config{Listen: "127.0.0.1:0", AppURL: d.AppURL}) }()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()

	var day, device string
	var sum float64
	deadline := time.Now().Add(30 * time.Second)
	for {
		err := db.InTenant(t.Context(), app, tenant, func(tx pgx.Tx) error {
			return tx.QueryRow(t.Context(), "SELECT day::text, sum, device FROM combined_day WHERE metric = 'steps'").Scan(&day, &sum, &device)
		})
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no summary: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	// The other jobs are connected too.
	for {
		var n int
		if err := admin.QueryRow(t.Context(), "SELECT count(*) FROM job_state WHERE last_success_at IS NOT NULL").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d of 3 jobs ran", n)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if day != "2026-06-02" || sum != 4000 || device != "phone" {
		t.Fatalf("got %s, %v, %s", day, sum, device)
	}
}
