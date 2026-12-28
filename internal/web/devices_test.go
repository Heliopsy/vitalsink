package web

import (
	"bytes"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/heliopsy/vitalsink/internal/adapters/garmin"
	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/pairing"
)

var (
	codePattern = regexp.MustCompile(`[A-HJ-NP-Z2-9]{5}(-[A-HJ-NP-Z2-9]{5}){2}`)
	https       = http.Header{"X-Forwarded-Proto": {"https"}, "X-Forwarded-Host": {"health.example.org"}}
)

func (s *site) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := s.Admin.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// want compares the single text that sql returns.
func (s *site) want(t *testing.T, want, sql string, args ...any) {
	t.Helper()
	var got string
	if err := s.Admin.QueryRow(t.Context(), "SELECT coalesce(("+sql+")::text, 'null')", args...).Scan(&got); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	if got != want {
		t.Errorf("%s: got %s, want %s", sql, got, want)
	}
}

// overHTTPS signs in as behind a proxy with HTTPS. The jar does not send a secure cookie to this
// test server, so the headers it returns carry the session, and the cookies given to it.
func (s *site) overHTTPS(t *testing.T, name string) func(cookies ...string) http.Header {
	t.Helper()
	r := s.browser(t).send(http.MethodPost, "/login", url.Values{"name": {name}, "password": {s.passwords[name]}}, https)
	session, _, _ := strings.Cut(r.Header.Get("Set-Cookie"), ";")
	return func(cookies ...string) http.Header {
		h := https.Clone()
		h.Set("Cookie", strings.Join(append(cookies, session), "; "))
		return h
	}
}

// follow expects a redirect to path and opens it.
func (b *browser) follow(r answer, path string, h http.Header) answer {
	b.t.Helper()
	if r.Status != http.StatusSeeOther || r.Header.Get("Location") != path {
		b.t.Fatalf("got %d to %q, want a redirect to %s\n%s", r.Status, r.Header.Get("Location"), path, r.Body)
	}
	return b.send(http.MethodGet, path, nil, h)
}

func contains(t *testing.T, body string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(body, p) {
			t.Errorf("%q is missing in\n%s", p, body)
		}
	}
}

// spec: web-app/Devices
func TestPairAPhone(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{Adapters: []string{"healthlog-sync", "health-bridge", "generic"}})
	with := s.overHTTPS(t, "anna")
	for adapter, link := range map[string]string{"healthlog-sync": "healthlog-sync://pair?", "health-bridge": "healthbridge://pair?", "generic": ""} {
		form := url.Values{"adapter": {adapter}, "label": {"Anna's <phone>"}}
		b := s.browser(t)
		first := b.send(http.MethodPost, "/devices", form, with())
		// Sending the form twice leaves one code that works.
		r := b.send(http.MethodPost, "/devices", form, with())
		if r.Status != http.StatusSeeOther || r.Header.Get("Location") != codePage {
			t.Fatalf("%s: %d %s", adapter, r.Status, r.Body)
		}
		s.want(t, "1", "SELECT count(*) FROM pairing_code WHERE redeemed_at IS NULL")
		once, _, _ := strings.Cut(r.Header.Get("Set-Cookie"), ";")
		if !strings.HasPrefix(once, "__Host-vitalsink-once=") {
			t.Fatalf("cookie %.30q", once)
		}
		page := b.send(http.MethodGet, codePage, nil, with(once))
		code := codePattern.FindString(page.Body)
		if code == "" || strings.Contains(once, code) || strings.Contains(page.Body, "<phone>") {
			t.Fatalf("%s: no code, or in the wrong place", adapter)
		}
		if !strings.Contains(page.Header.Get("Set-Cookie"), "Max-Age=0") {
			t.Error("the browser keeps the code")
		}
		if again := b.send(http.MethodGet, codePage, nil, with()); codePattern.MatchString(again.Body) || !strings.Contains(again.Body, "already shown") {
			t.Error("the code is shown again")
		}
		if drawn := strings.Contains(page.Body, `class="qr"`); drawn != (link != "") || link != "" && !strings.Contains(page.Body, `href="`+link) {
			t.Errorf("%s: link or QR code is wrong\n%s", adapter, page.Body)
		}
		if adapter == "healthlog-sync" {
			contains(t, html.UnescapeString(page.Body), "code="+code+"&server=https%3A%2F%2Fhealth.example.org")
		}
		// The code of the first form has ended.
		once, _, _ = strings.Cut(first.Header.Get("Set-Cookie"), ";")
		old := codePattern.FindString(b.send(http.MethodGet, codePage, nil, with(once)).Body)
		if _, _, err := identity.Redeem(t.Context(), s.App, adapter, old); err == nil {
			t.Error("a replaced code works")
		}
		_, p, err := identity.Redeem(t.Context(), s.App, adapter, code)
		if err != nil || p.TenantID != tenantID(t, s, "anna") {
			t.Errorf("%s: %v", adapter, err)
		}
		// Somebody else cannot open the cookie.
		if r := s.as(t, "ben").send(http.MethodGet, codePage, nil, http.Header{"Cookie": {strings.Replace(once, "__Host-", "", 1)}}); codePattern.MatchString(r.Body) {
			t.Error("the code opens in another session")
		}
	}
}

// spec: web-app/Devices
func TestPairWithoutHTTPS(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{Adapters: []string{"health-bridge"}})
	anna := s.as(t, "anna")
	contains(t, anna.get("/devices/connect/iphone").Body, "only over HTTPS", "docs/network.md")
	contains(t, anna.get("/devices/connect/samsung").Body, "VITALSINK_ADAPTERS=health-bridge,healthlog-sync")
	page := anna.follow(anna.post("/devices", url.Values{"adapter": {"health-bridge"}, "label": {"phone"}}), codePage, nil)
	if !codePattern.MatchString(page.Body) || strings.Contains(page.Body, "healthbridge:") || strings.Contains(page.Body, `class="qr"`) {
		t.Error("want the code alone")
	}
	contains(t, page.Body, "only over HTTPS")
	if again := anna.get(codePage); codePattern.MatchString(again.Body) {
		t.Error("the code is shown again")
	}
	for _, form := range []url.Values{
		{"adapter": {"healthlog-sync"}, "label": {"phone"}}, // switched off
		{"adapter": {"garmin"}, "label": {"phone"}},
		{"adapter": {"health-bridge"}, "label": {" "}},
	} {
		if r := anna.post("/devices", form); r.Status != http.StatusUnprocessableEntity || !strings.Contains(r.Body, `role="alert"`) {
			t.Errorf("%v: %d", form, r.Status)
		}
	}
}

// spec: web-app/Devices
// spec: web-app/Own data only
func TestDevicesBelongToOnePerson(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.exec(t, "INSERT INTO credential (tenant_id, adapter, label, token_hash) VALUES ($1, 'generic', 'annas scale', sha256('a'))", tenantID(t, s, "anna"))
	var id string
	if err := s.Admin.QueryRow(t.Context(), "SELECT id::text FROM credential").Scan(&id); err != nil {
		t.Fatal(err)
	}
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	contains(t, anna.get("/devices").Body, "annas scale", "No data yet")
	if strings.Contains(ben.get("/devices").Body, "annas scale") {
		t.Error("ben sees the device of anna")
	}
	for _, d := range []string{id, "x", ""} {
		if r := ben.post("/devices/revoke", url.Values{"device": {d}}); r.Status != http.StatusNotFound {
			t.Errorf("ben: %d", r.Status)
		}
	}
	s.want(t, "0", "SELECT count(*) FROM credential WHERE revoked_at IS NOT NULL")
	for range 2 {
		contains(t, anna.follow(anna.post("/devices/revoke", url.Values{"device": {id}}), "/devices?done=revoked", nil).Body, "is blocked", "Script or tool, blocked")
	}
	s.want(t, "1", "SELECT count(*) FROM credential WHERE revoked_at IS NOT NULL")
}

func TestQRCodeIsDrawnRight(t *testing.T) {
	c, err := pairing.QR("healthlog-sync://pair?code=AAAAA-BBBBB-CCCCC&server=https%3A%2F%2Fhealth.example.org")
	if err != nil {
		t.Fatal(err)
	}
	d := drawQR(c)
	black := map[[2]int]bool{}
	for _, part := range strings.Split(strings.TrimSuffix(d.Path, "z"), "z") {
		var x, y, w, back int
		if _, err := fmt.Sscanf(part, "M%d %dh%dv1h-%d", &x, &y, &w, &back); err != nil || w != back {
			t.Fatalf("%q: %v", part, err)
		}
		for i := range w {
			black[[2]int{x + i, y}] = true
		}
	}
	for y := range d.Size {
		for x := range d.Size {
			if black[[2]int{x, y}] != c.Black(x-4, y-4) {
				t.Fatalf("wrong at %d, %d", x, y)
			}
		}
	}
}

// answers stands in for Garmin.
type answers struct{ status int }

func (a *answers) RoundTrip(r *http.Request) (*http.Response, error) {
	res := &http.Response{StatusCode: a.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: r}
	if a.status == http.StatusOK {
		// {"exp":4102444800}
		res.Body = io.NopCloser(strings.NewReader("h.eyJleHAiOjQxMDI0NDQ4MDB9.s"))
	}
	return res, nil
}

// Not parallel, because it replaces the transport and the logger.
// spec: web-app/Devices
// spec: garmin-sync/Private key entry
func TestGarminKey(t *testing.T) {
	s := newSite(t, config.Config{GarminSecret: strings.Repeat("ab", 32)})
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	var logs bytes.Buffer
	transport, logger := http.DefaultTransport, slog.Default()
	t.Cleanup(func() { http.DefaultTransport = transport; slog.SetDefault(logger) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	fake := &answers{status: http.StatusUnauthorized}
	// The browsers must still reach the test server.
	for _, b := range []*browser{anna, ben} {
		b.http.Transport = transport
	}
	http.DefaultTransport = fake

	const key = "synthetic-key"
	day := time.Now().AddDate(0, 3, 0).Format(time.DateOnly)
	form := url.Values{"key": {key}, "ends": {day}}
	seen := ""
	refused := func(form url.Values, text string) {
		t.Helper()
		r := anna.post("/devices/garmin", form)
		if r.Status != http.StatusUnprocessableEntity {
			t.Errorf("got %d, want 422", r.Status)
		}
		contains(t, r.Body, text)
		seen += r.Body
	}
	refused(form, "did not accept this key")
	fake.status = http.StatusServiceUnavailable
	refused(form, "could not check the key")
	refused(url.Values{"key": {key}}, "last day of the key")
	refused(url.Values{"key": {key}, "ends": {"2020-01-01"}}, "within the next year")
	refused(url.Values{"key": {"two words"}, "ends": {day}}, "does not look like")
	s.want(t, "0", "SELECT count(*) FROM garmin_account")

	fake.status = http.StatusOK
	r := anna.follow(anna.post("/devices/garmin", form), "/devices?done=garmin", nil)
	contains(t, r.Body, "accepted the key", "going on", "Disconnect")
	seen += r.Body
	r = anna.follow(anna.post("/devices/garmin", form), "/devices?done=garmin-again", nil)
	seen += r.Body + logs.String()
	if strings.Contains(seen, key) {
		t.Error("a page or the log contains the key")
	}
	s.want(t, "1", "SELECT count(tenant_id) FROM garmin_key")
	if strings.Contains(ben.get("/devices").Body, "Disconnect") {
		t.Error("ben sees the connection of anna")
	}
	ben.follow(ben.post("/devices/garmin/disconnect", nil), "/devices?done=garmin-gone", nil)
	s.want(t, "1", "SELECT count(*) FROM garmin_account")
	anna.follow(anna.post("/devices/garmin/disconnect", nil), "/devices?done=garmin-gone", nil)
	s.want(t, "0", "SELECT count(*) FROM garmin_account")
}

func TestGarminNeedsASecret(t *testing.T) {
	t.Parallel()
	anna := newSite(t, config.Config{}).as(t, "anna")
	if strings.Contains(anna.get("/devices").Body, "Garmin") {
		t.Error("Garmin is offered without a secret")
	}
	if r := anna.post("/devices/garmin", nil); r.Status != http.StatusNotFound && r.Status != http.StatusMethodNotAllowed {
		t.Errorf("got %d", r.Status)
	}
}

func TestGarminWarnings(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	before, after := now.Add(-2*time.Hour), now.Add(-time.Hour)
	far := now.AddDate(0, 6, 0)
	for name, c := range map[string]struct {
		a    garmin.Account
		want string
	}{
		"fine":       {garmin.Account{KeyExpiresAt: far, LastSuccessAt: &after, LastErrorAt: &before, LastError: "unreachable"}, ""},
		"ends soon":  {garmin.Account{KeyExpiresAt: now.AddDate(0, 0, 3)}, "ends in 4 days"},
		"ended":      {garmin.Account{KeyExpiresAt: before, Paused: true}, "has ended"},
		"paused":     {garmin.Account{KeyExpiresAt: far, Paused: true, LastErrorAt: &after, LastError: "key_rejected"}, "does not work any more"},
		"wait":       {garmin.Account{KeyExpiresAt: far, LastErrorAt: &after, LastError: "token_rate_limited"}, "asked to wait"},
		"down":       {garmin.Account{KeyExpiresAt: far, LastSuccessAt: &before, LastErrorAt: &after, LastError: "token_http_503"}, "did not answer"},
		"one kind":   {garmin.Account{KeyExpiresAt: far, LastErrorAt: &after, LastError: "sleep_http_403"}, "a part of the data"},
		"unreadable": {garmin.Account{KeyExpiresAt: far, LastErrorAt: &after, LastError: "key_unreadable"}, "Enter it again"},
	} {
		got := visitor{}.garminState(c.a, now).Warnings
		if c.want == "" && len(got) > 0 || c.want != "" && (len(got) != 1 || !strings.Contains(got[0], c.want)) {
			t.Errorf("%s: %q", name, got)
		}
	}
}
