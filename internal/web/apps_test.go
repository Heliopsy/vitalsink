package web

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/readapi"
)

// spec: read-api/App tokens
func TestAppTokens(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	if r := anna.get("/settings"); r.Status != http.StatusOK || !strings.Contains(r.Body, "No app can read your data.") {
		t.Fatalf("settings: %d", r.Status)
	}
	for form, want := range map[string]string{"name=&days=365": "Give the app a name", "name=x&days=7": "Choose how long"} {
		values, _ := url.ParseQuery(form)
		if r := anna.post("/settings/apps", values); r.Status != http.StatusUnprocessableEntity || !strings.Contains(r.Body, want) {
			t.Errorf("%s: %d", form, r.Status)
		}
	}
	r := anna.post("/settings/apps", url.Values{"name": {"Records app"}, "days": {"30"}})
	if r.Status != http.StatusSeeOther || r.Header.Get("Location") != newAppPage {
		t.Fatalf("create: %d %s", r.Status, r.Header.Get("Location"))
	}
	r = anna.get(newAppPage)
	token := regexp.MustCompile(`vsr_[A-Z2-7]{26}`).FindString(r.Body)
	if r.Status != http.StatusOK || token == "" || !strings.Contains(r.Body, "Token for Records app") {
		t.Fatalf("shown: %d %q", r.Status, token)
	}
	if r := anna.get(newAppPage); strings.Contains(r.Body, token) || !strings.Contains(r.Body, "already shown") {
		t.Error("the token was shown twice")
	}
	var stored int
	if err := s.Admin.QueryRow(t.Context(), "SELECT count(*) FROM app_token WHERE token_hash = sha256($1)", []byte(token)).Scan(&stored); err != nil || stored != 1 {
		t.Errorf("the token is not stored as its hash: %d, %v", stored, err)
	}
	p, err := readapi.Authenticate(t.Context(), s.App, token)
	if err != nil || p.TenantID != tenantID(t, s, "anna") {
		t.Fatalf("authenticate: %v", err)
	}
	r = anna.get("/settings")
	if !strings.Contains(r.Body, "Records app") || !strings.Contains(r.Body, "last used on") || !strings.Contains(r.Body, "ends on") {
		t.Error("the list misses the token, its last use or its end")
	}
	// Ben can neither see nor revoke it.
	if r := ben.get("/settings"); strings.Contains(r.Body, "Records app") {
		t.Error("ben sees anna's token")
	}
	if r := ben.post("/settings/apps/revoke", url.Values{"app": {p.AppID}}); r.Status != http.StatusNotFound {
		t.Errorf("ben revokes: %d", r.Status)
	}
	if _, err := readapi.Authenticate(t.Context(), s.App, token); err != nil {
		t.Fatalf("after ben tried: %v", err)
	}
	if r := anna.post("/settings/apps/revoke", url.Values{"app": {p.AppID}}); r.Status != http.StatusSeeOther {
		t.Fatalf("revoke: %d", r.Status)
	}
	if _, err := readapi.Authenticate(t.Context(), s.App, token); !errors.Is(err, readapi.ErrRejected) {
		t.Errorf("a revoked token: %v", err)
	}
	if r := anna.get("/settings"); !strings.Contains(r.Body, "revoked on") {
		t.Error("the list does not say that it is revoked")
	}
	// The service cannot bring it back.
	if _, err := s.App.Exec(t.Context(), "UPDATE app_token SET revoked_at = NULL"); err == nil {
		t.Error("the service may change tokens")
	}
}
