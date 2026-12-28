package jobs

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.temporal.io/api/enums/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/thereisnotime/vitalsink/internal/config"
	"github.com/thereisnotime/vitalsink/internal/testdb"
)

func newTemporal(t *testing.T, pool *pgxpool.Pool, cfg config.Temporal) *Temporal {
	t.Helper()
	e, err := NewTemporal(pool, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func dial(t *testing.T, cfg config.Temporal) client.Client {
	t.Helper()
	c, err := client.DialContext(t.Context(), client.Options{HostPort: cfg.Address, Namespace: cfg.Namespace})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

// everything returns all that the server keeps in the namespace: schedules, runs and their histories.
func everything(t *testing.T, cfg config.Temporal) string {
	t.Helper()
	c := dial(t, cfg)
	var b strings.Builder
	all, err := c.ScheduleClient().List(t.Context(), client.ScheduleListOptions{})
	for err == nil && all.HasNext() {
		var e *client.ScheduleListEntry
		if e, err = all.Next(); err == nil {
			d, derr := c.WorkflowService().DescribeSchedule(t.Context(), &workflowservice.DescribeScheduleRequest{Namespace: cfg.Namespace, ScheduleId: e.ID})
			b.WriteString(protojson.Format(d))
			err = derr
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	runs, err := c.ListWorkflow(t.Context(), &workflowservice.ListWorkflowExecutionsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs.GetExecutions() {
		id := r.GetExecution().GetWorkflowId()
		d, err := c.DescribeWorkflow(t.Context(), id, "")
		if err != nil {
			t.Fatal(err)
		}
		b.WriteString(protojson.Format(d.RawResponse))
		h := c.GetWorkflowHistory(t.Context(), id, "", false, enums.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
		for h.HasNext() {
			e, err := h.Next()
			if err != nil {
				t.Fatal(err)
			}
			b.WriteString(protojson.Format(e))
		}
	}
	return b.String()
}

func temporalErrors(t *testing.T, cfg config.Temporal) string {
	t.Helper()
	if s := everything(t, cfg); strings.Contains(s, "applicationFailureInfo") {
		return s
	}
	return ""
}

func TestSettingsOfTheEngine(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		want string
		cfg  config.Config
	}{
		{"unknown engine \"cron\"", config.Config{JobEngine: "cron"}},
		{"unknown engine \"Temporal\"", config.Config{JobEngine: "Temporal"}},
		{"VITALSINK_TEMPORAL_ADDRESS", config.Config{JobEngine: "temporal"}},
		{"VITALSINK_TEMPORAL_CA", config.Config{JobEngine: "temporal", Temporal: config.Temporal{Address: "x:1", CA: "secret"}}},
		{"VITALSINK_TEMPORAL_CERT", config.Config{JobEngine: "temporal", Temporal: config.Temporal{Address: "x:1", Key: "secret"}}},
	} {
		if _, err := New(nil, c.cfg); err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "secret") {
			t.Errorf("want %s, got %v", c.want, err)
		}
	}
	for name, cfg := range map[string]config.Config{
		"default": {}, "river": {JobEngine: "river", Temporal: config.Temporal{Address: "ignored"}},
	} {
		if e, err := New(nil, cfg); err != nil {
			t.Errorf("%s: %v", name, err)
		} else if _, ok := e.(*River); !ok {
			t.Errorf("%s: got %T", name, e)
		}
	}
	// A key must never travel without encryption.
	if e := newTemporal(t, nil, config.Temporal{Address: "x:1", APIKey: "k"}); e.options.ConnectionOptions.TLS == nil {
		t.Error("API key without TLS")
	}
}

// Needs no Temporal: nothing listens on port 1.
//
// spec: operations/Selectable job engine
func TestUnreachableTemporal(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	cfg := config.Temporal{Address: "127.0.0.1:1", Namespace: "default"}
	e := newTemporal(t, testdb.Pool(t, d.AppURL), cfg)
	begin := time.Now()
	startEngine(t, e, Job{Name: "work", Every: time.Hour, Run: func(context.Context) error { return nil }})
	if took := time.Since(begin); took > 2*time.Second {
		t.Errorf("the start waited %s", took)
	}
	list, err := newTemporal(t, testdb.Pool(t, d.AdminURL), cfg).Status(t.Context())
	if !errors.Is(err, ErrWaiting) {
		t.Errorf("got %v", err)
	}
	if s := find(list, "work"); !s.Waiting || s.LastSuccessAt != nil {
		t.Errorf("got %+v", list)
	}
	begin = time.Now()
	stop(t, e)
	if took := time.Since(begin); took > 2*time.Second {
		t.Errorf("stopping took %s", took)
	}
}

// line is a connection to the server that can be cut.
type line struct {
	mu    sync.Mutex
	cut   bool
	conns []net.Conn
}

func newLine(t *testing.T, cfg *config.Temporal) *line {
	t.Helper()
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	target := cfg.Address
	cfg.Address = ln.Addr().String()
	l := &line{}
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := new(net.Dialer).DialContext(context.Background(), "tcp", target)
			if err != nil {
				_ = in.Close()
				continue
			}
			l.mu.Lock()
			l.conns = append(l.conns, in, out)
			if l.cut {
				_, _ = in.Close(), out.Close()
			}
			l.mu.Unlock()
			for _, c := range [][2]net.Conn{{in, out}, {out, in}} {
				go func() {
					_, _ = io.Copy(c[0], c[1])
					_ = c[0].Close()
				}()
			}
		}
	}()
	return l
}

func (l *line) set(cut bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cut = cut
	if cut {
		for _, c := range l.conns {
			_ = c.Close()
		}
		l.conns = nil
	}
}

// The server is away at the start, comes, goes while jobs run, and comes again.
//
// spec: operations/Selectable job engine
func TestJobsWaitForTemporal(t *testing.T) {
	t.Parallel()
	cfg := testdb.Temporal(t)
	pool := testdb.Pool(t, testdb.New(t).AppURL)
	l := newLine(t, &cfg)
	l.set(true)
	var runs atomic.Int32
	e := newTemporal(t, pool, cfg)
	startEngine(t, e, Job{Name: "work", Every: time.Second, Run: func(context.Context) error { runs.Add(1); return nil }})
	waits := func() bool {
		list, err := newTemporal(t, pool, cfg).Status(t.Context())
		return errors.Is(err, ErrWaiting) && find(list, "work").Waiting
	}
	if !waits() || runs.Load() != 0 {
		t.Fatal("the job does not wait")
	}
	l.set(false)
	within(t, time.Minute, "the first runs", func() bool { return runs.Load() >= 2 })
	l.set(true)
	if !waits() {
		t.Error("the job does not wait during the outage")
	}
	time.Sleep(2 * time.Second)
	before := runs.Load()
	l.set(false)
	within(t, time.Minute, "more runs", func() bool { return runs.Load() >= before+2 })
	l.set(true)
	stop(t, e) // fails if it takes too long
}

// One copy loses sight of the server while its job goes on. The server gives the job to the
// other copy, which must wait for the lock.
func TestLostCopyKeepsItsJob(t *testing.T) {
	t.Parallel()
	cfg := testdb.Temporal(t)
	pool := testdb.Pool(t, testdb.New(t).AppURL)
	lost := cfg
	l := newLine(t, &lost)
	entered, leave := make(chan struct{}), make(chan struct{})
	var left, second atomic.Bool
	startEngine(t, newTemporal(t, pool, lost), Job{Name: "work", Every: 24 * time.Hour, Run: func(context.Context) error {
		if left.Load() {
			return nil // this copy can get the job again
		}
		close(entered)
		<-leave
		left.Store(true)
		return nil
	}})
	<-entered
	l.set(true)
	startEngine(t, newTemporal(t, pool, cfg), Job{Name: "work", Every: 24 * time.Hour, Run: func(context.Context) error {
		if !left.Load() {
			t.Error("two runs at once")
		}
		second.Store(true)
		return nil
	}})
	within(t, 2*heartbeatTimeout, "the other copy gets the job", func() bool {
		return strings.Contains(everything(t, cfg), "still running elsewhere")
	})
	close(leave)
	within(t, 20*time.Second, "the other copy runs it", second.Load)
}

func TestChangedAndRemovedJobs(t *testing.T) {
	t.Parallel()
	cfg := testdb.Temporal(t)
	pool := testdb.Pool(t, testdb.New(t).AppURL)
	entered := make(chan struct{})
	var runs atomic.Int32
	count := func(context.Context) error { runs.Add(1); return nil }
	first := newTemporal(t, pool, cfg)
	startEngine(t, first,
		Job{Name: "changed", Every: 24 * time.Hour, Run: count},
		Job{Name: "removed", Every: 24 * time.Hour, Run: func(ctx context.Context) error {
			close(entered)
			<-ctx.Done()
			return ctx.Err()
		}})
	<-entered
	within(t, 10*time.Second, "the first run", func() bool { return runs.Load() == 1 })
	stop(t, first)
	if s := find(must(newTemporal(t, pool, cfg).Status(t.Context())), "removed"); !s.Waiting {
		t.Error("an interrupted job must wait")
	}

	startEngine(t, newTemporal(t, pool, cfg), Job{Name: "changed", Every: time.Second, Run: count})
	within(t, 15*time.Second, "runs at the new interval", func() bool { return runs.Load() >= 4 })
	within(t, 10*time.Second, "the removed job is gone", func() bool {
		s := find(must(newTemporal(t, pool, cfg).Status(t.Context())), "removed")
		_, err := dial(t, cfg).ScheduleClient().GetHandle(t.Context(), temporalPrefix+"removed").Describe(t.Context())
		open, lerr := dial(t, cfg).CountWorkflow(t.Context(), &workflowservice.CountWorkflowExecutionsRequest{
			Query: "ExecutionStatus = 'Running' AND WorkflowId STARTS_WITH 'vitalsink-removed'"})
		return missing(err) && lerr == nil && open.GetCount() == 0 && !s.Waiting
	})
}

// The run of the last start is still open, so the run of this start has to come after it.
func TestOpenRunDoesNotSwallowTheNext(t *testing.T) {
	t.Parallel()
	cfg := testdb.Temporal(t)
	pool := testdb.Pool(t, testdb.New(t).AppURL)
	entered := make(chan struct{})
	first := newTemporal(t, pool, cfg)
	startEngine(t, first, Job{Name: "daily", Every: 24 * time.Hour, Run: func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}})
	<-entered
	stop(t, first)
	var runs atomic.Int32
	startEngine(t, newTemporal(t, pool, cfg), Job{Name: "daily", Every: 24 * time.Hour, Run: func(context.Context) error {
		runs.Add(1)
		return nil
	}})
	within(t, 20*time.Second, "both runs", func() bool { return runs.Load() == 2 })
}

func must(list []Status, err error) []Status {
	if err != nil {
		panic(err)
	}
	return list
}

// spec: operations/Selectable job engine
func TestTemporalLearnsNoSecrets(t *testing.T) {
	t.Parallel()
	cfg := testdb.Temporal(t)
	pool := testdb.Pool(t, testdb.New(t).AppURL)
	entered := make(chan struct{})
	e := newTemporal(t, pool, cfg)
	startEngine(t, e,
		Job{Name: "fails", Every: time.Hour, Run: func(context.Context) error { return errors.New("secret-value") }},
		Job{Name: "panics", Every: time.Hour, Run: func(context.Context) error { panic("secret-value") }},
		Job{Name: "stopped", Every: time.Hour, Run: func(ctx context.Context) error {
			close(entered)
			<-ctx.Done()
			return errors.New("secret-value")
		}},
		Job{Name: "works", Every: time.Second, Run: func(context.Context) error { return nil }})
	<-entered
	seen := func(texts ...string) func() bool {
		return func() bool {
			s := everything(t, cfg)
			for _, text := range texts {
				if !strings.Contains(s, text) {
					return false
				}
			}
			return true
		}
	}
	within(t, 20*time.Second, "failures and finished runs", seen("failed, see the log", "ACTIVITY_TASK_COMPLETED"))
	stop(t, e)
	within(t, 10*time.Second, "the interruption", seen("the service stopped"))
	kept := everything(t, cfg)
	host, _ := os.Hostname()
	for what, secret := range map[string]string{"an error text": "secret-value", "a stack trace": "goroutine", "the host name": host} {
		if strings.Contains(kept, secret) {
			t.Errorf("the server keeps %s", what)
		}
	}
}

// A plain web server is enough to see what the client presents, so this needs no Temporal.
//
// spec: operations/Selectable job engine
func TestTemporalOverTLS(t *testing.T) {
	t.Parallel()
	type visit struct {
		key   string
		certs int
	}
	seen := make(chan visit, 100)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- visit{r.Header.Get("Authorization"), len(r.TLS.PeerCertificates)}
		w.WriteHeader(http.StatusForbidden)
	}))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	defer srv.Close()

	block := func(kind string, b []byte) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: b}))
	}
	pair := srv.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Temporal{
		Address: srv.Listener.Addr().String(), CA: block("CERTIFICATE", srv.Certificate().Raw),
		Cert: block("CERTIFICATE", pair.Certificate[0]), Key: block("PRIVATE KEY", key), APIKey: "test-key",
	}
	try := func(cfg config.Temporal) error {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		c, err := client.DialContext(ctx, newTemporal(t, nil, cfg).options)
		if err == nil {
			c.Close()
		}
		return err
	}
	if err := try(cfg); err == nil || strings.Contains(err.Error(), "test-key") {
		t.Errorf("got %v", err)
	}
	select {
	case v := <-seen:
		if v.key != "Bearer test-key" || v.certs != 1 {
			t.Errorf("got %d certificates, right key: %t", v.certs, v.key == "Bearer test-key")
		}
	default:
		t.Fatal("no request arrived")
	}
	cfg.CA = "" // the public authorities do not know this server
	for len(seen) > 0 {
		<-seen
	}
	if err := try(cfg); err == nil || len(seen) > 0 {
		t.Errorf("trusted an unknown server: %v", err)
	}
}
