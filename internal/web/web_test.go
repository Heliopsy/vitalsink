package web

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/thereisnotime/vitalsink/internal/config"
	"github.com/thereisnotime/vitalsink/internal/db"
	"github.com/thereisnotime/vitalsink/internal/identity"
)

// spec: web-app/Sign-in
func TestSignIn(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	b := s.browser(t)
	if r := b.get("/"); r.Status != http.StatusSeeOther || r.Header.Get("Location") != "/login" {
		t.Errorf("without a session: %d %s", r.Status, r.Header.Get("Location"))
	}
	for _, name := range []string{"anna", "nobody", "", "a\x00b", strings.Repeat("x", 500)} {
		if r := b.post("/login", url.Values{"name": {name}, "password": {"wrong"}}); r.Status != http.StatusUnauthorized ||
			!strings.Contains(r.Body, "name or the password is wrong") {
			t.Errorf("%.10q: %d", name, r.Status)
		}
	}
	anna := s.as(t, "anna")
	if r := anna.get("/"); r.Status != http.StatusOK || !strings.Contains(r.Body, "anna") {
		t.Errorf("signed in: %d", r.Status)
	}
	// Nothing in the database can be used to sign in.
	var hashes, leaked int
	err := s.Admin.QueryRow(t.Context(), `SELECT count(*), count(*) FILTER (WHERE password NOT LIKE 'pbkdf2-sha256$600000$%' OR strpos(password, $1) > 0)
		FROM web_login`, s.passwords["anna"]).Scan(&hashes, &leaked)
	if err != nil || hashes != 2 || leaked != 0 {
		t.Errorf("stored passwords: %d, bad %d, %v", hashes, leaked, err)
	}
	if r := anna.post("/logout", nil); r.Status != http.StatusSeeOther {
		t.Errorf("sign out: %d", r.Status)
	}
	var left int
	if err := s.Admin.QueryRow(t.Context(), "SELECT count(*) FROM web_session").Scan(&left); err != nil || left != 0 {
		t.Errorf("%d sessions after signing out, %v", left, err)
	}
}

func TestSessionEnds(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	if _, err := SetPassword(t.Context(), s.Admin, "anna"); err != nil {
		t.Fatal(err)
	}
	if r := anna.get("/"); r.Status != http.StatusSeeOther {
		t.Errorf("a new password must end the session: %d", r.Status)
	}
	if r := ben.get("/"); r.Status != http.StatusOK {
		t.Errorf("ben: %d", r.Status)
	}
	err := db.InTenant(t.Context(), s.App, tenantID(t, s, "ben"), func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), "DELETE FROM web_session")
		if err != nil {
			return err
		}
		h := sha256.Sum256([]byte("old"))
		_, err = tx.Exec(t.Context(), "INSERT INTO web_session (tenant_id, token_hash, expires_at) VALUES (current_tenant(), $1, now() - interval '1 second')", h[:])
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	old := s.browser(t)
	if r := old.send(http.MethodGet, "/", nil, http.Header{"Cookie": {"vitalsink=old"}}); r.Status != http.StatusSeeOther {
		t.Errorf("an expired session: %d", r.Status)
	}
}

// spec: web-app/Sign-in
func TestThrottle(t *testing.T) {
	th := throttle{names: map[string]attempts{}}
	now := time.Now()
	for i := range freeAttempts {
		if w := th.start("anna", now); w != 0 {
			t.Fatalf("attempt %d waits %s", i, w)
		}
	}
	last := time.Duration(0)
	for range 12 {
		w := th.start("anna", now)
		if w < last || w > longestWait {
			t.Fatalf("wait %s after %s", w, last)
		}
		last = w
		now = now.Add(w)
		if w := th.start("anna", now); w != 0 {
			t.Fatalf("still waits %s", w)
		}
	}
	if last != longestWait {
		t.Errorf("the longest wait is %s", last)
	}
	if w := th.start("ben", now); w != 0 {
		t.Errorf("another name waits %s", w)
	}
	for i := range 3 * maxNames {
		th.start(strings.Repeat("x", i%60)+time.Duration(i).String(), now)
	}
	if len(th.names) > maxNames {
		t.Errorf("%d names", len(th.names))
	}
}

// spec: web-app/Self-contained pages
func TestPagesAreSelfContained(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	if err := SetAdmin(t.Context(), s.Admin, "anna", true); err != nil {
		t.Fatal(err)
	}
	anna := s.as(t, "anna")
	pages := []string{"/login"}
	for _, l := range (visitor{Admin: true}).Links() {
		pages = append(pages, l.Address)
	}
	outside := regexp.MustCompile(`(?i)(src|href|action|url)\s*[=(]\s*["']?\s*(https?:)?//|<style|\sstyle=|\son[a-z]+=|<script(?: [^>]*)?>[^<]`)
	for _, p := range pages {
		r := anna.get(p)
		if r.Status == http.StatusNotFound {
			t.Errorf("%s is in the menu but does not exist", p)
			continue
		}
		if r.Header.Get("Content-Security-Policy") != policy || r.Header.Get("Cache-Control") != "no-store" ||
			r.Header.Get("Referrer-Policy") != "same-origin" {
			t.Errorf("%s: headers %v", p, r.Header)
		}
		if m := outside.FindString(r.Body); m != "" {
			t.Errorf("%s: %q would be blocked or loads from another host", p, m)
		}
	}
	for _, h := range []http.Header{{"Sec-Fetch-Site": {"cross-site"}}, {"Origin": {"https://evil.example"}}} {
		if r := anna.send(http.MethodPost, "/logout", nil, h); r.Status != http.StatusForbidden {
			t.Errorf("a form of another site: %d", r.Status)
		}
	}
	if r := anna.get("/"); r.Status != http.StatusOK {
		t.Errorf("the session ended: %d", r.Status)
	}
}

func TestCookieOverHTTPS(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	r := s.browser(t).send(http.MethodPost, "/login", url.Values{"name": {"anna"}, "password": {s.passwords["anna"]}},
		http.Header{"X-Forwarded-Proto": {"https"}})
	c := r.Header.Get("Set-Cookie")
	for _, want := range []string{"__Host-vitalsink=", "Path=/", "HttpOnly", "Secure", "SameSite=Lax"} {
		if !strings.Contains(c, want) {
			t.Errorf("no %s", want)
		}
	}
}

// The database refuses, whatever the pages do.
// spec: web-app/People
func TestPeopleFunctionsNeedAnAdministrator(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	_ = s.as(t, "ben")
	_ = s.as(t, "anna")
	if err := SetAdmin(t.Context(), s.Admin, "anna", true); err != nil {
		t.Fatal(err)
	}
	session := func(name string) []byte {
		var h []byte
		if err := s.Admin.QueryRow(t.Context(), "SELECT token_hash FROM web_session WHERE tenant_id = $1", tenantID(t, s, name)).Scan(&h); err != nil {
			t.Fatal(err)
		}
		return h
	}
	bens := session("ben")
	for _, sql := range []string{"SELECT web_people($1)", "SELECT web_add_person($1, 'carl', 'UTC', 'x')", "SELECT web_set_password($1, 'ben', 'x')"} {
		for _, h := range [][]byte{bens, nil, make([]byte, 32)} {
			_, err := s.App.Exec(t.Context(), sql, h)
			if pg, ok := errors.AsType[*pgconn.PgError](err); !ok || pg.Code != "42501" {
				t.Errorf("%s: %v", sql, err)
			}
		}
		if _, err := s.App.Exec(t.Context(), sql, session("anna")); err != nil {
			t.Errorf("%s as administrator: %v", sql, err)
		}
	}
	if _, err := s.App.Exec(t.Context(), "SELECT web_require_admin($1)", session("anna")); err == nil {
		t.Error("the inner function is open to the service")
	}
	for sql, want := range map[string]bool{
		"SELECT web_set_retention($1, 400, NULL)": true,
		"SELECT web_revoke_device($1, 'other')":   false,
	} {
		var got bool
		if err := s.App.QueryRow(t.Context(), sql, bens).Scan(&got); err != nil || got {
			t.Errorf("%s with an ended session: %v, %v", sql, got, err)
		}
		if err := s.App.QueryRow(t.Context(), sql, session("anna")).Scan(&got); err != nil || got != want {
			t.Errorf("%s: %v, %v", sql, got, err)
		}
	}
	var n int
	if err := s.App.QueryRow(t.Context(), "SELECT count(*) FROM web_login").Scan(&n); err != nil || n != 0 {
		t.Errorf("without a tenant the service sees %d logins, %v", n, err)
	}
}

func tenantID(t *testing.T, s *site, name string) string {
	t.Helper()
	return must(identity.TenantID(t.Context(), s.Admin, name))
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
