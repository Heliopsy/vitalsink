package dashboards_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/dashboards"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

const adminPassword = "test"

// setup empties Grafana, because the tests share one and therefore do not run in parallel.
func setup(t *testing.T) (*pgxpool.Pool, dashboards.Grafana) {
	t.Helper()
	address := os.Getenv("VITALSINK_TEST_GRAFANA_URL")
	if address == "" {
		t.Skip("VITALSINK_TEST_GRAFANA_URL is not set, run: just test-dashboards")
	}
	pool, g := testdb.Pool(t, testdb.New(t).AdminURL), dashboards.Grafana{URL: address, Password: adminPassword}
	sync(t, pool, g)
	return pool, g
}

func sync(t *testing.T, pool *pgxpool.Pool, g dashboards.Grafana) {
	t.Helper()
	if err := dashboards.Sync(t.Context(), pool, g); err != nil {
		t.Fatal(err)
	}
}

func addTenant(t *testing.T, pool *pgxpool.Pool, name string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), "INSERT INTO tenant (name, time_zone) VALUES ($1, 'Asia/Tokyo')", name); err != nil {
		t.Fatal(err)
	}
}

// person is somebody with a browser or a script.
type person struct {
	http.Client
	base, login, password string
}

func local(g dashboards.Grafana, login, password string) *person {
	return &person{base: g.URL, login: login, password: password}
}

func (p *person) call(t *testing.T, method, path string, in, out any) int {
	t.Helper()
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, p.base+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if p.login != "" {
		req.SetBasicAuth(p.login, p.password)
	}
	res, err := p.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if out != nil && res.StatusCode == http.StatusOK {
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	return res.StatusCode
}

// orgs names the organizations a person can open, with the role.
func (p *person) orgs(t *testing.T) string {
	t.Helper()
	var list []struct{ Name, Role string }
	if status := p.call(t, "GET", "/api/user/orgs", nil, &list); status != http.StatusOK {
		return fmt.Sprint(status)
	}
	var names []string
	for _, o := range list {
		names = append(names, o.Name+" "+o.Role)
	}
	return strings.Join(names, ", ")
}

// sees sends a hand-written query and returns the tenants it finds.
func (p *person) sees(t *testing.T, sql string) string {
	t.Helper()
	var out struct {
		Results map[string]struct {
			Frames []struct {
				Data struct{ Values [][]string }
			}
		}
	}
	status := p.call(t, "POST", "/api/ds/query", map[string]any{"from": "now-1h", "to": "now", "queries": []any{
		map[string]any{"refId": "A", "format": "table", "rawSql": sql, "datasource": map[string]string{"uid": "vitalsink"}}}}, &out)
	if status != http.StatusOK {
		return fmt.Sprint(status)
	}
	var found []string
	for _, f := range out.Results["A"].Frames {
		for _, column := range f.Data.Values {
			found = append(found, column...)
		}
	}
	return strings.Join(found, ",")
}

const allTenants = "SELECT name FROM tenant"

// spec: dashboards/Separate access
// spec: dashboards/Ready dashboards
func TestTenantGetsItsDashboards(t *testing.T) {
	pool, g := setup(t)
	addTenant(t, pool, "anna")
	addTenant(t, pool, "ben")
	sync(t, pool, g)
	sync(t, pool, g) // repeating it changes nothing

	password, err := dashboards.SetPassword(t.Context(), g, "anna")
	if err != nil {
		t.Fatal(err)
	}
	anna := local(g, "anna", password)
	if got := anna.orgs(t); got != "vitalsink-anna Viewer" {
		t.Errorf("anna is in %q", got)
	}
	if got := anna.sees(t, allTenants); got != "anna" {
		t.Errorf("anna sees %q", got)
	}
	var list []struct{ UID string }
	anna.call(t, "GET", "/api/search?tag=vitalsink", nil, &list)
	var found []string
	for _, d := range list {
		found = append(found, d.UID)
	}
	for _, want := range []string{"overview", "heart", "sleep", "activity", "body", "insights", "sync"} {
		if !strings.Contains(strings.Join(found, " "), want) {
			t.Errorf("no dashboard %s in %v", want, found)
		}
	}
	var home struct{ RedirectURI string }
	anna.call(t, "GET", "/api/dashboards/home", nil, &home)
	if !strings.Contains(home.RedirectURI, "/d/overview") {
		t.Errorf("the start page is %q", home.RedirectURI)
	}
	for _, denied := range []struct {
		method, path string
		in           any
	}{
		{"POST", "/api/user/using/1", nil},
		{"GET", "/api/orgs", nil},
		{"POST", "/api/datasources", map[string]string{"name": "x", "type": "grafana-postgresql-datasource", "access": "proxy"}},
		{"POST", "/api/dashboards/db", map[string]any{"dashboard": map[string]string{"title": "x"}}},
		{"POST", "/api/orgs", map[string]string{"name": "x"}},
	} {
		if status := anna.call(t, denied.method, denied.path, denied.in, nil); status < 400 {
			t.Errorf("anna may %s %s", denied.method, denied.path)
		}
	}
	if _, err := dashboards.SetPassword(t.Context(), g, "admin"); err == nil {
		t.Error("changed the password of the administrator")
	}
	if status := anna.call(t, "GET", "/api/user", nil, nil); status != http.StatusOK {
		t.Errorf("anna's password stopped working: %d", status)
	}
	if _, err := dashboards.SetPassword(t.Context(), g, "anna"); err != nil {
		t.Fatal(err)
	}
	if status := anna.call(t, "GET", "/api/user", nil, nil); status != http.StatusUnauthorized {
		t.Errorf("the old password still answers %d", status)
	}
}

// spec: dashboards/Ready dashboards
// spec: dashboards/Notes on days
func TestDashboardFilesWork(t *testing.T) {
	pool, g := setup(t)
	addTenant(t, pool, "anna")
	sync(t, pool, g)
	password, err := dashboards.SetPassword(t.Context(), g, "anna")
	if err != nil {
		t.Fatal(err)
	}
	anna := local(g, "anna", password)
	var list []struct{ UID string }
	anna.call(t, "GET", "/api/search?tag=vitalsink", nil, &list)
	n, notes := 0, 0
	for _, d := range list {
		var file struct{ Dashboard panel }
		anna.call(t, "GET", "/api/dashboards/uid/"+d.UID, nil, &file)
		for _, a := range file.Dashboard.Annotations.List {
			if strings.Contains(a.Target.RawSQL, "day_note") {
				notes++
				if got := anna.sees(t, a.Target.RawSQL); got != "" {
					t.Errorf("%s: the query for notes says %s", d.UID, got)
				}
			}
		}
		file.Dashboard.each(func(p panel) {
			if p.Type == "row" || p.Type == "text" {
				return
			}
			if p.FieldConfig.Defaults.NoValue == "" {
				t.Errorf("%s, %s: no text for missing data", d.UID, p.Title)
			}
			for _, q := range p.Targets {
				n++
				sql := strings.NewReplacer("${source:csv}", "0,1", "${metric:sqlstring}", "'steps'", "$window", "30").Replace(q.RawSQL)
				status := anna.call(t, "POST", "/api/ds/query", map[string]any{"from": "now-30d", "to": "now", "queries": []any{
					map[string]any{"refId": "A", "format": q.Format, "rawSql": sql, "datasource": map[string]string{"uid": "vitalsink"}}}}, nil)
				if status != http.StatusOK {
					t.Errorf("%s, %s: the query fails with %d", d.UID, p.Title, status)
				}
			}
		})
	}
	if notes != 6 {
		t.Errorf("%d dashboards show notes, want all but the sync status", notes)
	}
	if n < 30 {
		t.Errorf("only %d queries found", n)
	}
}

type panel struct {
	Type, Title string
	FieldConfig struct{ Defaults struct{ NoValue string } }
	Targets     []struct{ RawSQL, Format string }
	Panels      []panel
	Annotations struct {
		List []struct {
			Target struct{ RawSQL string }
		}
	}
}

func (p panel) each(fn func(panel)) {
	for _, c := range p.Panels {
		fn(c)
		c.each(fn)
	}
}

// spec: dashboards/Separate access
func TestDeletedTenantLosesAccess(t *testing.T) {
	pool, g := setup(t)
	addTenant(t, pool, "anna")
	addTenant(t, pool, "ben")
	sync(t, pool, g)
	password, err := dashboards.SetPassword(t.Context(), g, "anna")
	if err != nil {
		t.Fatal(err)
	}
	// Grafana was down when the tenant was deleted, and the name is used again.
	if _, err := pool.Exec(t.Context(), "DELETE FROM tenant WHERE name = 'anna'"); err != nil {
		t.Fatal(err)
	}
	old := local(g, "anna", password)
	if got := old.sees(t, allTenants); strings.Contains(got, "anna") || strings.Contains(got, "ben") {
		t.Errorf("the deleted login still sees %q", got)
	}
	addTenant(t, pool, "anna")
	sync(t, pool, g)
	if status := old.call(t, "GET", "/api/user", nil, nil); status != http.StatusUnauthorized {
		t.Errorf("the account of the deleted tenant opens the new one: %d", status)
	}
	if _, err := pool.Exec(t.Context(), "DELETE FROM tenant"); err != nil {
		t.Fatal(err)
	}
	sync(t, pool, g)
	var left []struct{ Name string }
	local(g, "admin", adminPassword).call(t, "GET", "/api/orgs", nil, &left)
	if len(left) != 1 {
		t.Errorf("organizations left: %v", left)
	}
}

// People can change their own login name, so a name proves nothing.
//
// spec: dashboards/Separate access
func TestRenamedAccountGetsNoOtherTenant(t *testing.T) {
	pool, g := setup(t)
	addTenant(t, pool, "anna")
	sync(t, pool, g)
	password, err := dashboards.SetPassword(t.Context(), g, "anna")
	if err != nil {
		t.Fatal(err)
	}
	if status := local(g, "anna", password).call(t, "PUT", "/api/user", map[string]string{"login": "carl", "name": "carl", "email": "carl"}, nil); status != http.StatusOK {
		t.Fatalf("rename: %d", status)
	}
	addTenant(t, pool, "carl")
	sync(t, pool, g)
	if got := local(g, "carl", password).orgs(t); got != "401" {
		t.Errorf("the renamed account opens %q", got)
	}
	if password, err = dashboards.SetPassword(t.Context(), g, "carl"); err != nil {
		t.Fatal(err)
	}
	if got := local(g, "carl", password).orgs(t); got != "vitalsink-carl Viewer" {
		t.Errorf("carl is in %q", got)
	}
	if password, err = dashboards.SetPassword(t.Context(), g, "anna"); err != nil {
		t.Fatal(err)
	}
	if got := local(g, "anna", password).orgs(t); got != "vitalsink-anna Viewer" {
		t.Errorf("anna is in %q", got)
	}
}

// provider is an identity provider that signs in whoever it is told to.
type provider struct {
	claims    map[string]any
	challenge string
	pkce      bool
}

func (p *provider) start(t *testing.T) *http.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		p.challenge = ""
		if q.Get("code_challenge_method") == "S256" && q.Get("response_type") == "code" {
			p.challenge = q.Get("code_challenge")
		}
		//nolint:gosec // only this test can reach it
		http.Redirect(w, r, q.Get("redirect_uri")+"?code=code&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		p.pkce = p.challenge != "" && base64.RawURLEncoding.EncodeToString(sum[:]) == p.challenge
		body, _ := json.Marshal(p.claims)
		b64 := base64.RawURLEncoding.EncodeToString
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": rand.Text(), "token_type": "Bearer", "expires_in": 300,
			"id_token": b64([]byte(`{"alg":"none"}`)) + "." + b64(body) + "."})
	})
	mux.HandleFunc("GET /userinfo", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(p.claims)
	})
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", os.Getenv("VITALSINK_TEST_PROVIDER"))
	if err != nil {
		t.Fatal(err)
	}
	s := &http.Server{Handler: mux, ReadHeaderTimeout: time.Second}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Shutdown(context.WithoutCancel(t.Context())) })
	return s
}

// signIn walks through the browser flow with an empty cookie jar.
func (p *provider) signIn(t *testing.T, g dashboards.Grafana, name string, groups ...string) *person {
	t.Helper()
	p.claims = map[string]any{"sub": "id-" + name, "preferred_username": name, "name": name, "email": name + "@example.com",
		"groups": groups, "role": "GrafanaAdmin", "isGrafanaAdmin": true}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	who := &person{Client: http.Client{Jar: jar}, base: g.URL}
	who.call(t, "GET", "/login/generic_oauth", nil, nil)
	return who
}

// spec: single-sign-on/Optional OpenID Connect
// spec: single-sign-on/Groups decide the tenant
// spec: single-sign-on/No administrator rights through groups
// spec: single-sign-on/Emergency access
func TestSingleSignOn(t *testing.T) {
	pool, g := setup(t)
	addTenant(t, pool, "anna")
	addTenant(t, pool, "ben")
	sync(t, pool, g)
	p := &provider{}
	server := p.start(t)

	// Grafana looks the organizations up by name at every reload, so new tenants need no restart.
	var anna *person
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(500 * time.Millisecond) {
		if anna = p.signIn(t, g, "anna", "group-a", "everyone"); anna.orgs(t) == "vitalsink-anna Viewer" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("anna is in %q", anna.orgs(t))
		}
	}
	if !p.pkce {
		t.Error("Grafana did not use PKCE")
	}
	if got := anna.sees(t, allTenants); got != "anna" {
		t.Errorf("anna sees %q", got)
	}
	var me struct {
		Login          string
		IsGrafanaAdmin bool
	}
	anna.call(t, "GET", "/api/user", nil, &me)
	if me.IsGrafanaAdmin || me.Login != "sso:anna" {
		t.Errorf("got %+v", me)
	}
	if status := anna.call(t, "GET", "/api/orgs", nil, nil); status != http.StatusForbidden {
		t.Errorf("server administration answers %d", status)
	}

	for name, groups := range map[string][]string{"eve": {"other", "group-ab"}, "admin": nil} {
		who := p.signIn(t, g, name, groups...)
		if got := who.orgs(t); got != "401" {
			t.Errorf("%s without a mapped group is in %q", name, got)
		}
		if got := who.sees(t, allTenants); got != "401" {
			t.Errorf("%s without a mapped group sees %q", name, got)
		}
	}

	if got := p.signIn(t, g, "anna", "group-b"); got.orgs(t) != "vitalsink-ben Viewer" || got.sees(t, allTenants) != "ben" {
		t.Errorf("after moving, anna is in %q", got.orgs(t))
	}
	// The older session belongs to the same account, so it lost the old tenant as well.
	if got := anna.sees(t, allTenants); strings.Contains(got, "anna") {
		t.Errorf("the older session still sees %q", got)
	}
	if got := p.signIn(t, g, "anna"); got.orgs(t) != "401" {
		t.Errorf("removed from all groups, anna is in %q", got.orgs(t))
	}

	if err := server.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	http.DefaultClient.CloseIdleConnections()
	if status := local(g, "admin", adminPassword).call(t, "GET", "/api/orgs", nil, nil); status != http.StatusOK {
		t.Errorf("without the provider, the administrator gets %d", status)
	}
	password, err := dashboards.SetPassword(t.Context(), g, "ben")
	if err != nil {
		t.Fatal(err)
	}
	if got := local(g, "ben", password).sees(t, allTenants); got != "ben" {
		t.Errorf("without the provider, ben sees %q", got)
	}
}
