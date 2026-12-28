package web

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/coreos/go-oidc/v3/oidc/oidctest"

	"github.com/thereisnotime/vitalsink/internal/config"
)

// fakeProvider signs in whoever asks, with the claims that a test sets.
type fakeProvider struct {
	*httptest.Server
	t        *testing.T
	key      *rsa.PrivateKey
	requests atomic.Int32
	offline  atomic.Bool
	codes    map[string]url.Values // code to the request it was made for
	claims   map[string]any        // changes to a valid token. Nil removes the claim
}

func newProvider(t *testing.T) *fakeProvider {
	t.Helper()
	p := &fakeProvider{t: t, key: must(rsa.GenerateKey(rand.Reader, 2048)), codes: map[string]url.Values{}}
	s := &oidctest.Server{PublicKeys: []oidctest.PublicKey{{PublicKey: p.key.Public(), KeyID: "k", Algorithm: oidc.RS256}}}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.requests.Add(1)
		switch {
		case p.offline.Load():
			panic(http.ErrAbortHandler)
		case r.URL.Path == "/token":
			p.token(w, r)
		default:
			s.ServeHTTP(w, r)
		}
	}))
	s.SetIssuer(p.URL)
	t.Cleanup(p.Close)
	return p
}

func (p *fakeProvider) config() config.Config {
	return config.Config{SSO: config.SSO{Issuer: p.URL, ClientID: "vitalsink", ClientSecret: "client-secret", Name: "Example ID",
		Scopes: "openid profile groups", Groups: "family-anna:vitalsink-anna:Viewer family-ben@idm.example.com:vitalsink-ben:Viewer parents:vitalsink-anna:Viewer gone:vitalsink-gone:Viewer"}}
}

// approve is what the person does at the provider. It returns the way back to the app.
func (p *fakeProvider) approve(start answer) string {
	p.t.Helper()
	to, err := url.Parse(start.Header.Get("Location"))
	if err != nil || start.Status != http.StatusSeeOther || to.Path != "/auth" {
		p.t.Fatalf("start: %d to %q, %v", start.Status, to, err)
	}
	q := to.Query()
	if q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "vitalsink" || q.Get("nonce") == "" {
		p.t.Errorf("start: %v", q)
	}
	code := "code-" + rand.Text()
	p.codes[code] = q
	back := must(url.Parse(q.Get("redirect_uri")))
	return back.Path + "?" + url.Values{"code": {code}, "state": {q.Get("state")}}.Encode()
}

func (p *fakeProvider) token(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	asked, known := p.codes[r.FormValue("code")]
	delete(p.codes, r.FormValue("code"))
	id, secret, _ := r.BasicAuth()
	proof := sha256.Sum256([]byte(r.FormValue("code_verifier")))
	if !known || id != "vitalsink" || secret != "client-secret" || r.FormValue("redirect_uri") != asked.Get("redirect_uri") ||
		base64.RawURLEncoding.EncodeToString(proof[:]) != asked.Get("code_challenge") {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"hidden-detail"}`))
		return
	}
	claims := map[string]any{"iss": p.URL, "aud": "vitalsink", "sub": "hidden-person", "nonce": asked.Get("nonce"),
		"exp": time.Now().Add(time.Hour).Unix(), "groups": []string{"family-anna"}}
	maps.Copy(claims, p.claims)
	token := oidctest.SignIDToken(p.key, "k", oidc.RS256, string(must(json.Marshal(claims))))
	_, _ = w.Write(must(json.Marshal(map[string]any{"access_token": "hidden-access", "token_type": "Bearer", "id_token": token})))
}

// spec: web-app/Optional single sign-on in the app
func TestSSO(t *testing.T) {
	t.Parallel()
	p := newProvider(t)
	s := newSite(t, p.config())
	if p.requests.Load() != 0 {
		t.Error("the provider was contacted at the start")
	}
	b := s.browser(t)
	if r := b.get("/login"); !strings.Contains(r.Body, `href="/login/sso"`) || !strings.Contains(r.Body, "Sign in with Example ID") {
		t.Error("no button")
	}
	for name, groups := range map[string][]string{"anna": {"family-anna", "something else"}, "ben": {"family-ben@idm.example.com"}} {
		p.claims = map[string]any{"groups": groups}
		b := s.browser(t)
		back := p.approve(b.get("/login/sso"))
		r := b.get(back)
		if r.Status != http.StatusSeeOther || r.Header.Get("Location") != "/" {
			t.Fatalf("%s: %d %s", name, r.Status, r.Body)
		}
		if r := b.get("/"); r.Status != http.StatusOK || !strings.Contains(r.Body, name) || strings.Contains(r.Body, "/people") {
			t.Errorf("%s: %d", name, r.Status)
		}
		if r := b.get("/login/sso"); r.Header.Get("Location") != "/" {
			t.Errorf("%s is signed in already, sent to %q", name, r.Header.Get("Location"))
		}
		var hours float64
		err := s.Admin.QueryRow(t.Context(), "SELECT extract(epoch FROM expires_at - created_at) / 3600 FROM web_session WHERE tenant_id = $1",
			tenantID(t, s, name)).Scan(&hours)
		if err != nil || hours != 24 {
			t.Errorf("the session of %s lasts %v hours, %v", name, hours, err)
		}
		// Somebody else who gets hold of the address cannot use it.
		if r := s.browser(t).get(back); r.Status != http.StatusBadRequest {
			t.Errorf("the same address in another browser: %d", r.Status)
		}
	}
	// The right to manage people is a setting here, whatever the provider says.
	p.claims = map[string]any{"groups": []string{"family-anna", "admins"}, "admin": true, "roles": []string{"admin"}}
	b = s.browser(t)
	b.get(p.approve(b.get("/login/sso")))
	if r := b.get("/"); r.Status != http.StatusOK || strings.Contains(r.Body, "/people") {
		t.Errorf("the provider made somebody an administrator: %d", r.Status)
	}
	if err := SetAdmin(t.Context(), s.Admin, "anna", true); err != nil {
		t.Fatal(err)
	}
	if r := b.get("/"); !strings.Contains(r.Body, "/people") {
		t.Error("the local setting does not count")
	}
}

// Not parallel, because it reads the log.
// spec: web-app/Optional single sign-on in the app
func TestSSORefuses(t *testing.T) {
	p := newProvider(t)
	s := newSite(t, p.config())
	var logged bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	defer slog.SetDefault(before)

	other := must(rsa.GenerateKey(rand.Reader, 2048))
	for _, c := range []struct {
		name   string
		claims map[string]any
		back   func(string) string
		status int
		says   string
	}{
		{"wrong nonce", map[string]any{"nonce": "hidden"}, nil, 401, ssoFailed},
		{"no nonce", map[string]any{"nonce": nil}, nil, 401, ssoFailed},
		{"wrong audience", map[string]any{"aud": "hidden-client"}, nil, 401, ssoFailed},
		{"wrong issuer", map[string]any{"iss": "https://hidden.example"}, nil, 401, ssoFailed},
		{"expired", map[string]any{"exp": time.Now().Add(-time.Minute).Unix()}, nil, 401, ssoFailed},
		{"no groups", map[string]any{"groups": nil}, nil, 403, ssoNobody},
		{"groups in another form", map[string]any{"groups": map[string]any{"family-anna": true}}, nil, 401, ssoFailed},
		{"unmapped", map[string]any{"groups": []string{"hidden-group", "Family-Anna", "*", "anna"}}, nil, 403, ssoNobody},
		{"two people", map[string]any{"groups": []string{"family-anna", "family-ben@idm.example.com"}}, nil, 403, ssoSeveral},
		{"two groups of one person", map[string]any{"groups": []string{"family-anna", "parents"}}, nil, 403, ssoSeveral},
		{"mapped to nobody", map[string]any{"groups": []string{"gone"}}, nil, 403, ssoNobody},
		{"wrong state", nil, func(b string) string { return strings.Replace(b, "state=", "state=x", 1) }, 400, ssoFailed},
		{"no state", nil, func(b string) string { return strings.Replace(b, "state=", "s=", 1) }, 400, ssoFailed},
		{"wrong code", nil, func(b string) string { return strings.Replace(b, "code=", "code=x", 1) }, 401, ssoFailed},
		{"refused there", nil, func(b string) string { return strings.Replace(b, "code=", "error=hidden-error&c=", 1) }, 401, ssoFailed},
	} {
		p.claims = c.claims
		b := s.browser(t)
		back := p.approve(b.get("/login/sso"))
		if c.back != nil {
			back = c.back(back)
		}
		r := b.get(back)
		if r.Status != c.status || !strings.Contains(r.Body, c.says) {
			t.Errorf("%s: %d %s", c.name, r.Status, r.Body)
		}
		if strings.Contains(r.Body, "hidden") {
			t.Errorf("%s: the page repeats what the provider sent", c.name)
		}
		if r := b.get("/"); r.Status != http.StatusSeeOther {
			t.Errorf("%s: signed in", c.name)
		}
		// One try per start, also with the right address.
		p.claims = nil
		if r := b.get(back); r.Status != http.StatusBadRequest {
			t.Errorf("%s: replayed: %d", c.name, r.Status)
		}
	}

	own := p.key
	p.key = other
	b := s.browser(t)
	if r := b.get(p.approve(b.get("/login/sso"))); r.Status != http.StatusUnauthorized {
		t.Errorf("signed by somebody else: %d", r.Status)
	}
	p.key = own

	// A cookie that somebody made up must not match a request without values.
	for _, c := range []string{"", "..", "a", "a.b", "a..c"} {
		r := s.browser(t).send(http.MethodGet, ssoCallback+"?code=x&state="+strings.Split(c, ".")[0], nil, http.Header{"Cookie": {"vitalsink-sso=" + c}})
		if r.Status != http.StatusBadRequest {
			t.Errorf("cookie %q: %d", c, r.Status)
		}
	}
	for _, secret := range []string{"hidden", "code-", "state=", "eyJ", "client-secret", "anna", "ben", "family"} {
		if strings.Contains(logged.String(), secret) {
			t.Errorf("the log contains %q:\n%s", secret, logged.String())
		}
	}
	if !strings.Contains(logged.String(), "invalid_grant") {
		t.Errorf("the log does not say why:\n%s", logged.String())
	}
}

// spec: web-app/Optional single sign-on in the app
func TestSSOProviderOffline(t *testing.T) {
	t.Parallel()
	p := newProvider(t)
	p.offline.Store(true)
	s := newSite(t, p.config()) // starts without the provider
	b := s.browser(t)
	if r := b.get("/login/sso"); r.Status != http.StatusBadGateway || !strings.Contains(r.Body, ssoOffline) || !strings.Contains(r.Body, `name="password"`) {
		t.Errorf("offline: %d %s", r.Status, r.Body)
	}
	if r := s.as(t, "anna").get("/"); r.Status != http.StatusOK {
		t.Errorf("with the password: %d", r.Status)
	}
	p.offline.Store(false) // no restart needed
	back := p.approve(b.get("/login/sso"))
	p.offline.Store(true)
	if r := b.get(back); r.Status != http.StatusBadGateway || !strings.Contains(r.Body, ssoOffline) {
		t.Errorf("offline on the way back: %d", r.Status)
	}
	p.offline.Store(false)
	if r := b.get(p.approve(b.get("/login/sso"))); r.Status != http.StatusSeeOther {
		t.Errorf("online again: %d", r.Status)
	}
}

// spec: web-app/Optional single sign-on in the app
func TestSSOOff(t *testing.T) {
	t.Parallel()
	p := newProvider(t)
	cfg := p.config()
	cfg.SSO.Issuer = ""
	s := newSite(t, cfg)
	b := s.browser(t)
	if r := b.get("/login"); strings.Contains(r.Body, "sso") || strings.Contains(r.Body, "Example ID") {
		t.Error("the button is there")
	}
	for _, path := range []string{"/login/sso", ssoCallback + "?code=x&state=y"} {
		if r := b.get(path); r.Status != http.StatusNotFound {
			t.Errorf("%s: %d", path, r.Status)
		}
	}
	if n := p.requests.Load(); n != 0 {
		t.Errorf("%d requests to the provider", n)
	}
}

func TestSSOCookieAndAddress(t *testing.T) {
	t.Parallel()
	p := newProvider(t)
	s := newSite(t, p.config())
	r := s.browser(t).send(http.MethodGet, "/login/sso", nil, http.Header{"X-Forwarded-Proto": {"https"}, "X-Forwarded-Host": {"health.example.com"}})
	for _, want := range []string{"__Host-vitalsink-sso=", "Path=/", "Max-Age=600", "HttpOnly", "Secure", "SameSite=Lax"} {
		if !strings.Contains(r.Header.Get("Set-Cookie"), want) {
			t.Errorf("no %s", want)
		}
	}
	to := must(url.Parse(r.Header.Get("Location")))
	if got := to.Query().Get("redirect_uri"); got != "https://health.example.com/login/sso/callback" {
		t.Errorf("way back: %s", got)
	}
	// Strange hosts stay inside that one value.
	r = s.browser(t).send(http.MethodGet, "/login/sso", nil, http.Header{"X-Forwarded-Host": {"evil.example/?x=1&client_id=evil#"}})
	to = must(url.Parse(r.Header.Get("Location")))
	if "http://"+to.Host != p.URL || to.Query().Get("client_id") != "vitalsink" || len(to.Query()["client_id"]) != 1 {
		t.Errorf("sent to %s", to)
	}
}

func TestSSOSettings(t *testing.T) {
	good := config.SSO{Issuer: "https://idm.example.com/oauth2/openid/vitalsink", ClientID: "a", ClientSecret: "b", Groups: "g:vitalsink-anna:Viewer h:vitalsink-ben:Viewer"}
	if s, err := newSSO(good); err != nil || len(s.people) != 2 || s.people["h"] != "ben" {
		t.Errorf("%v, %v", s, err)
	}
	for name, change := range map[string]func(*config.SSO){
		"no https":     func(c *config.SSO) { c.Issuer = "http://idm.example.com" },
		"no address":   func(c *config.SSO) { c.Issuer = "idm.example.com" },
		"no client":    func(c *config.SSO) { c.ClientID = "" },
		"no secret":    func(c *config.SSO) { c.ClientSecret = "" },
		"no groups":    func(c *config.SSO) { c.Groups = "" },
		"no person":    func(c *config.SSO) { c.Groups = "g" },
		"no role":      func(c *config.SSO) { c.Groups = "g:vitalsink-anna" },
		"other role":   func(c *config.SSO) { c.Groups = "g:vitalsink-anna:Admin" },
		"other org":    func(c *config.SSO) { c.Groups = "g:anna:Viewer" },
		"everybody":    func(c *config.SSO) { c.Groups = "*:vitalsink-anna:Viewer" },
		"two people":   func(c *config.SSO) { c.Groups = "g:vitalsink-anna:Viewer g:vitalsink-ben:Viewer" },
		"empty person": func(c *config.SSO) { c.Groups = "g:vitalsink-:Viewer" },
	} {
		c := good
		change(&c)
		if _, err := newSSO(c); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "anna") {
			t.Errorf("%s: the error names a person", name)
		}
	}
}

// Knowing one name gives one id. Nothing lists names.
func TestPersonFunction(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	for name, want := range map[string]int{"anna": 1, "nobody": 0, "%": 0, "": 0} {
		var n int
		if err := s.App.QueryRow(t.Context(), "SELECT count(*) FROM web_person($1)", name).Scan(&n); err != nil || n != want {
			t.Errorf("%q: %d, %v", name, n, err)
		}
	}
	var public bool
	if err := s.Admin.QueryRow(t.Context(), "SELECT has_function_privilege('vitalsink_admin', 'web_person(text)', 'EXECUTE')").Scan(&public); err != nil || public {
		t.Errorf("open to other roles: %v, %v", public, err)
	}
}
