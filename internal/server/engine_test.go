package server

import (
	"context"
	"net"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/adapters"
	"github.com/thereisnotime/vitalsink/internal/config"
	"github.com/thereisnotime/vitalsink/internal/db"
	"github.com/thereisnotime/vitalsink/internal/ingest"
	"github.com/thereisnotime/vitalsink/internal/jobs"
	"github.com/thereisnotime/vitalsink/internal/summary"
	"github.com/thereisnotime/vitalsink/internal/testdb"
)

// The parsers of the running service are global. This one turns the body into the name of a
// device that counted 1000 steps.
func init() {
	adapters.Parsers["engine-test"] = ingest.Parser{Version: "1", Parse: func(m ingest.Message) (ingest.Batch, error) {
		at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
		device := string(m.Body)
		return ingest.Batch{Readings: []ingest.Reading{{
			Record: ingest.Record{Source: ingest.Source{Provider: "test", Device: device}, ID: device, Version: at},
			Metric: "steps", Unit: "count", Value: 1000, Start: at, End: at.Add(10 * time.Minute),
		}}}, nil
	}}
}

// serveWith runs the service until the returned function is called.
func serveWith(t *testing.T, cfg config.Config) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg) }()
	return func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not in time: %s", what)
		}
	}
}

type person struct {
	id  string
	app *pgxpool.Pool
}

func newPerson(t *testing.T, d testdb.DB) person {
	t.Helper()
	p := person{app: testdb.Pool(t, d.AppURL)}
	if err := testdb.Pool(t, d.AdminURL).QueryRow(t.Context(), "INSERT INTO tenant (name) VALUES ('anna') RETURNING id::text").Scan(&p.id); err != nil {
		t.Fatal(err)
	}
	return p
}

func (p person) receive(t *testing.T, in *ingest.Ingester, device string) error {
	t.Helper()
	_, err := in.Receive(t.Context(), p.id, ingest.Message{Adapter: "engine-test", Kind: "steps", Body: []byte(device)})
	return err
}

// count returns the sum per device in the summaries, and how many readings there are.
func (p person) count(t *testing.T) (sums []string, readings int) {
	t.Helper()
	err := db.InTenant(t.Context(), p.app, p.id, func(tx pgx.Tx) error {
		rows, _ := tx.Query(t.Context(), `SELECT src.device || ' ' || s.sum FROM summary s JOIN source src ON src.id = s.source_id
			
			JOIN metric m ON m.id = s.metric_id WHERE m.name = 'steps' AND s.hour_at IS NULL ORDER BY 1`)
		var err error
		if sums, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return err
		}
		return tx.QueryRow(t.Context(), "SELECT count(*) FROM reading").Scan(&readings)
	})
	if err != nil {
		t.Fatal(err)
	}
	return sums, readings
}

// Each engine is stopped in the middle of its work, and the other one takes over. Then it
// goes back, to an engine that still has the old entries.
//
// spec: operations/Selectable job engine
func TestChangeOfEngine(t *testing.T) {
	t.Parallel()
	for _, order := range [][2]string{{"river", "temporal"}, {"temporal", "river"}} {
		t.Run(order[0]+" first", func(t *testing.T) {
			t.Parallel()
			server := testdb.Temporal(t)
			d := testdb.New(t)
			p := newPerson(t, d)
			settings := func(engine string) config.Config {
				return config.Config{Listen: "127.0.0.1:0", AppURL: d.AppURL, JobEngine: engine, Temporal: server}
			}
			var sums []string
			for i, name := range []string{order[0], order[1], order[0]} {
				// A finished message whose day waits for its summary, and one that a crash left unparsed.
				parsed, waiting := "a-"+string(rune('1'+i)), "b-"+string(rune('1'+i))
				if err := p.receive(t, &ingest.Ingester{Pool: p.app, Parsers: adapters.Parsers}, parsed); err != nil {
					t.Fatal(err)
				}
				// Without a parser it is only stored.
				_ = p.receive(t, &ingest.Ingester{Pool: p.app}, waiting)
				if _, err := testdb.Pool(t, d.OwnerURL).Exec(t.Context(),
					"UPDATE raw_message SET received_at = received_at - interval '16 minutes' WHERE status = 'stored'"); err != nil {
					t.Fatal(err)
				}
				interrupt(t, p.app, settings(name))

				next := order[(i+1)%2]
				stop := serveWith(t, settings(next))
				sums = append(sums, parsed+" 1000", waiting+" 1000")
				slices.Sort(sums)
				eventually(t, next+" finishes the work of "+name, func() bool {
					got, n := p.count(t)
					return slices.Contains(got, parsed+" 1000") && n == len(sums)
				})
				stop()
				// The day of the second message may have been marked after the summaries ran.
				if err := summary.Rebuild(t.Context(), p.app); err != nil {
					t.Fatal(err)
				}
				if got, n := p.count(t); !slices.Equal(got, sums) || n != len(sums) {
					t.Errorf("after %s: %d readings, summaries %v", next, n, got)
				}
			}
		})
	}
}

// interrupt starts the real job names on an engine, and stops it while they all run.
func interrupt(t *testing.T, pool *pgxpool.Pool, cfg config.Config) {
	t.Helper()
	engine, err := jobs.New(pool, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var running atomic.Int32
	var list []jobs.Job
	for _, name := range []string{"summaries", "waiting-messages"} {
		list = append(list, jobs.Job{Name: name, Every: 5 * time.Minute, Run: func(ctx context.Context) error {
			running.Add(1)
			<-ctx.Done()
			return ctx.Err()
		}})
	}
	if err := engine.Start(t.Context(), list); err != nil {
		t.Fatal(err)
	}
	eventually(t, "both jobs run", func() bool { return running.Load() == 2 })
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	if err := engine.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}

// Needs no Temporal: nothing listens on port 1.
//
// spec: operations/Selectable job engine
func TestUploadsWithoutTemporal(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	p := newPerson(t, d)
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().String()
	_ = ln.Close()
	stop := serveWith(t, config.Config{Listen: address, AppURL: d.AppURL, JobEngine: "temporal", Temporal: config.Temporal{Address: "127.0.0.1:1"}})
	defer stop()
	eventually(t, "the service is ready", func() bool { return Healthy(t.Context(), address) == nil })
	if err := p.receive(t, &ingest.Ingester{Pool: p.app, Parsers: adapters.Parsers}, "phone"); err != nil {
		t.Fatal(err)
	}
	if _, n := p.count(t); n != 1 {
		t.Errorf("%d readings", n)
	}
}

// spec: operations/Selectable job engine
func TestRiverContactsNoTemporal(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	var contacts atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			contacts.Add(1)
			_ = c.Close()
		}
	}()
	stop := serveWith(t, config.Config{Listen: "127.0.0.1:0", AppURL: d.AppURL, Temporal: config.Temporal{Address: ln.Addr().String()}})
	defer stop()
	app := testdb.Pool(t, d.AppURL)
	eventually(t, "jobs ran", func() bool {
		var n int
		return app.QueryRow(t.Context(), "SELECT count(*) FROM job_state WHERE last_success_at IS NOT NULL").Scan(&n) == nil && n >= 3
	})
	if n := contacts.Load(); n != 0 {
		t.Errorf("%d connections to the Temporal address", n)
	}
}
