package web

import (
	"context"
	"io"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/adapters"
	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/jobs"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

// site is the app on a database of its own, with the people anna and ben.
type site struct {
	URL, Owner string
	App, Admin *pgxpool.Pool
	Ingester   *ingest.Ingester
	Engine     *engine
	passwords  map[string]string
}

// engine only remembers what it was asked to start.
type engine struct {
	jobs.Engine
	started []string
	err     error
}

func (e *engine) Trigger(_ context.Context, name string) error {
	e.started = append(e.started, name)
	return e.err
}

func newSite(t *testing.T, cfg config.Config) *site {
	t.Helper()
	d := testdb.New(t)
	s := &site{Owner: d.OwnerURL, App: testdb.Pool(t, d.AppURL), Admin: testdb.Pool(t, d.AdminURL), passwords: map[string]string{}, Engine: &engine{}}
	s.Ingester = &ingest.Ingester{Pool: s.App, Parsers: maps.Clone(adapters.Parsers)}
	for _, name := range []string{"anna", "ben"} {
		if err := identity.CreateTenant(t.Context(), s.Admin, name, "Europe/Berlin"); err != nil {
			t.Fatal(err)
		}
		p, err := SetPassword(t.Context(), s.Admin, name)
		if err != nil {
			t.Fatal(err)
		}
		s.passwords[name] = p
	}
	mux := http.NewServeMux()
	if err := Routes(mux, s.App, cfg, s.Ingester, s.Engine); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// browser keeps cookies and does not follow redirects.
type browser struct {
	t    *testing.T
	base string
	http *http.Client
}

func (s *site) browser(t *testing.T) *browser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &browser{t, s.URL, &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// as returns a browser in which that person is signed in.
func (s *site) as(t *testing.T, name string) *browser {
	t.Helper()
	b := s.browser(t)
	if r := b.post("/login", url.Values{"name": {name}, "password": {s.passwords[name]}}); r.Status != http.StatusSeeOther {
		t.Fatalf("sign-in of %s: %d %s", name, r.Status, r.Body)
	}
	return b
}

type answer struct {
	Status int
	Header http.Header
	Body   string
}

func (b *browser) get(path string) answer { return b.send(http.MethodGet, path, nil, nil) }

func (b *browser) post(path string, form url.Values) answer {
	return b.send(http.MethodPost, path, form, nil)
}

func (b *browser) send(method, path string, form url.Values, header http.Header) answer {
	b.t.Helper()
	ctx := context.Background()
	req, err := http.NewRequestWithContext(ctx, method, b.base+path, strings.NewReader(form.Encode()))
	if err != nil {
		b.t.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := b.http.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	return answer{res.StatusCode, res.Header, string(body)}
}
