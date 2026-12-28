package server

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/config"
	"github.com/thereisnotime/vitalsink/internal/ingest"
	"github.com/thereisnotime/vitalsink/internal/jobs"
	"github.com/thereisnotime/vitalsink/internal/testdb"
)

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
	return w
}

// newHandler enables no adapter, like a fresh install.
func newHandler(t *testing.T, url string) http.Handler {
	t.Helper()
	pool := testdb.Pool(t, url)
	h, err := handler(pool, config.Config{}, &ingest.Ingester{Pool: pool})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestUnknownAdapterStopsTheStart(t *testing.T) {
	t.Parallel()
	if _, err := handler(nil, config.Config{Adapters: []string{"nonsense"}}, nil); err == nil || !strings.Contains(err.Error(), "nonsense") {
		t.Errorf("got %v", err)
	}
}

func TestReadyWithDatabase(t *testing.T) {
	t.Parallel()
	h := newHandler(t, testdb.New(t).AppURL)
	for _, path := range []string{"/healthz", "/readyz"} {
		if w := get(t, h, path); w.Code != http.StatusOK || w.Body.String() != "ok\n" {
			t.Errorf("%s: got %d %q", path, w.Code, w.Body)
		}
	}
}

func TestNotReadyWithoutDatabase(t *testing.T) {
	t.Parallel()
	// Port 1 is closed, so this needs no database.
	h := newHandler(t, "postgres://secretuser@127.0.0.1:1/x")
	if w := get(t, h, "/healthz"); w.Code != http.StatusOK {
		t.Errorf("alive: got %d", w.Code)
	}
	// The body must not say why.
	if w := get(t, h, "/readyz"); w.Code != http.StatusServiceUnavailable || w.Body.String() != "unavailable\n" {
		t.Errorf("ready: got %d %q", w.Code, w.Body)
	}
}

// spec: tenancy/Tenant isolation in the database
func TestRefusesRolesThatSeeEveryTenant(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	if err := checkRole(t.Context(), testdb.Pool(t, d.AppURL)); err != nil {
		t.Errorf("app role: %v", err)
	}
	// Roles belong to the cluster, so these live only in a transaction or are dropped.
	owner := testdb.Pool(t, d.OwnerURL)
	for name, setup := range map[string]string{ //nolint:gosec // SQL, not credentials
		"bypass": "CREATE ROLE %s BYPASSRLS",
		"owner":  "CREATE ROLE %s; GRANT CREATE ON SCHEMA public TO %s; SET ROLE %s; CREATE TABLE owned (); RESET ROLE",
		"member": "CREATE ROLE %s; GRANT vitalsink_admin TO %s",
	} {
		role := strings.ToLower("t_" + name + "_" + t.Name())
		if _, err := owner.Exec(t.Context(), strings.ReplaceAll(setup, "%s", role)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := owner.Exec(context.Background(), "DROP OWNED BY "+role+"; DROP ROLE "+role); err != nil {
				t.Error(err)
			}
		})
		cfg := owner.Config()
		cfg.ConnConfig.RuntimeParams["role"] = role
		pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkRole(t.Context(), pool); err == nil {
			t.Errorf("%s: want an error", name)
		}
		pool.Close()
	}
	for name, url := range map[string]string{"superuser": d.OwnerURL, "admin": d.AdminURL} {
		if err := Run(t.Context(), config.Config{Listen: "127.0.0.1:0", AppURL: url}); err == nil || !strings.Contains(err.Error(), "vitalsink_app") {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestShutdownFinishesOpenRequests(t *testing.T) {
	t.Parallel()
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done, engine := make(chan error, 1), &fakeEngine{}
	go func() {
		done <- serve(ctx, ln, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			cancel()
			time.Sleep(200 * time.Millisecond)
			_, _ = w.Write([]byte("done"))
		}), engine)
	}()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String(), nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if b, err := io.ReadAll(res.Body); err != nil || string(b) != "done" {
		t.Errorf("got %q, %v", b, err)
	}
	if err := <-done; err != nil {
		t.Error(err)
	}
	if !engine.stopped {
		t.Error("jobs were not stopped")
	}
}

type fakeEngine struct {
	jobs.Engine
	stopped bool
}

func (e *fakeEngine) Stop(context.Context) error {
	e.stopped = true
	return nil
}

func TestHealthy(t *testing.T) {
	t.Parallel()
	code := http.StatusOK
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }))
	defer s.Close()
	_, port, _ := net.SplitHostPort(s.Listener.Addr().String())
	if err := Healthy(t.Context(), "0.0.0.0:"+port); err != nil {
		t.Error(err)
	}
	code = http.StatusServiceUnavailable
	if err := Healthy(t.Context(), "0.0.0.0:"+port); err == nil {
		t.Error("not ready: want an error")
	}
}
