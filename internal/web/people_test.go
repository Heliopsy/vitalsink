package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/thereisnotime/vitalsink/internal/config"
)

var passwordPattern = regexp.MustCompile(`class="code">([A-Z2-7]{26})<`)

// spec: web-app/People
func TestPeople(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	if err := SetAdmin(t.Context(), s.Admin, "anna", true); err != nil {
		t.Fatal(err)
	}
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	contains(t, anna.get("/people").Body, "ben", "administrator", "just admin tenant delete", "just admin dashboards sync", `value="Europe/Berlin"`)

	shown := func(r answer) string {
		t.Helper()
		page := anna.follow(r, passwordPage, nil)
		m := passwordPattern.FindStringSubmatch(page.Body)
		if m == nil {
			t.Fatalf("no password\n%s", page.Body)
		}
		if again := anna.get(passwordPage); strings.Contains(again.Body, m[1]) || !strings.Contains(again.Body, "already shown") {
			t.Error("the password is shown again")
		}
		return m[1]
	}
	s.passwords["carl"] = shown(anna.post("/people", url.Values{"name": {"carl"}, "zone": {"Asia/Tokyo"}}))
	carl := s.as(t, "carl")
	if r := carl.get("/people"); r.Status != http.StatusForbidden {
		t.Errorf("a new person is an administrator: %d", r.Status)
	}
	if r := anna.post("/people", url.Values{"name": {"carl"}, "zone": {"UTC"}}); r.Status != http.StatusUnprocessableEntity {
		t.Errorf("the same name twice: %d", r.Status)
	}

	s.passwords["ben"] = shown(anna.post(passwordPage, url.Values{"name": {"ben"}}))
	if r := ben.get("/"); r.Status != http.StatusSeeOther {
		t.Errorf("the session of ben goes on: %d", r.Status)
	}
	ben = s.as(t, "ben")
	// The own password would be lost together with the session.
	if r := anna.post(passwordPage, url.Values{"name": {"anna"}}); r.Status != http.StatusUnprocessableEntity {
		t.Errorf("own password: %d", r.Status)
	}
	if r := anna.get("/people"); r.Status != http.StatusOK {
		t.Errorf("anna: %d", r.Status)
	}

	if r := ben.get("/people"); r.Status != http.StatusForbidden || strings.Contains(r.Body, "carl") {
		t.Errorf("ben: %d", r.Status)
	}
	for path, f := range map[string]url.Values{"/people": {"name": {"dora"}, "zone": {"UTC"}}, passwordPage: {"name": {"carl"}}} {
		if r := ben.post(path, f); r.Status != http.StatusForbidden {
			t.Errorf("ben sends %s: %d", path, r.Status)
		}
	}
	s.want(t, "3", "SELECT count(*) FROM tenant")
	if r := carl.get("/"); r.Status != http.StatusOK {
		t.Errorf("carl was signed out: %d", r.Status)
	}
}
