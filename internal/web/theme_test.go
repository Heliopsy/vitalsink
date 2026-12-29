package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/heliopsy/vitalsink/internal/config"
)

// spec: web-app/Light or dark
func TestTheme(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	contains(t, anna.get("/heart").Body, `<html lang="en">`, `content="light dark"`, `value="auto" aria-pressed="true"`)
	if r := anna.post("/settings/theme", url.Values{"theme": {"dark"}}); r.Status != http.StatusSeeOther || r.Header.Get("Location") != "/settings" {
		t.Fatalf("%d %s", r.Status, r.Header.Get("Location"))
	}
	for _, page := range []string{"/", "/heart", "/settings", "/devices"} {
		contains(t, anna.get(page).Body, `<html lang="en" data-theme="dark">`, `name="color-scheme" content="dark"`, `value="dark" aria-pressed="true"`)
	}
	contains(t, ben.get("/heart").Body, `<html lang="en">`)
	// The other form writes the same row.
	anna.post("/settings/region", chosen("units=us"))
	contains(t, anna.get("/heart").Body, `data-theme="dark"`)
	if r := anna.post("/settings/theme", url.Values{"theme": {"pink"}}); r.Status != http.StatusUnprocessableEntity {
		t.Errorf("pink: %d", r.Status)
	}
	anna.post("/settings/theme", url.Values{"theme": {"auto"}})
	contains(t, anna.get("/heart").Body, `<html lang="en">`)
}

// spec: web-app/Light or dark
func TestBackToThePage(t *testing.T) {
	t.Parallel()
	a := &app{mux: http.NewServeMux()}
	a.mux.HandleFunc("GET /heart", func(http.ResponseWriter, *http.Request) {})
	a.mux.HandleFunc("POST /settings/region", func(http.ResponseWriter, *http.Request) {})
	for from, want := range map[string]string{
		"":                                   "/other",
		"http://here.test/heart?days=30":     "/heart?days=30",
		"http://here.test/settings/region":   "/other", // the answer to a form
		"http://evil.test/heart":             "/other",
		"https://here.test/heart":            "/other",
		"http://here.test//evil.test/heart":  "/other",
		`http://here.test/\evil.test`:        "/other",
		"http://here.test/%5Cevil.test":      "/other",
		"http://here.test@evil.test/heart":   "/other",
		"http://here.test/heart?x=%0d%0aA:b": "/heart?x=%0d%0aA:b",
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://here.test/settings/theme", strings.NewReader(""))
		r.Header.Set("Referer", from)
		if got := a.back(r, "/other"); got != want {
			t.Errorf("%q: got %q, want %q", from, got, want)
		}
	}
}

// spec: web-app/Which source to show
// spec: web-app/Own data only
func TestFirstSource(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	anna := s.as(t, "anna")
	s.as(t, "ben")
	watch, phone := s.measured(t, "anna")
	bens, _ := s.measured(t, "ben")
	s.run(t, "anna", `INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count)
		SELECT s.tenant_id, s.id, m.id, date '2026-06-02', 1, 1, 1, 1 FROM source s, metric m WHERE s.device = 'anna-watch' AND m.name IN ('steps', 'distance')
		UNION ALL SELECT s.tenant_id, s.id, m.id, date '2026-06-02', 1, 1, 1, 1 FROM source s, metric m WHERE s.device = 'anna-phone' AND m.name = 'distance'`)
	order := func(metric string) string {
		return "SELECT coalesce(string_agg(device, ' ' ORDER BY rank), '') FROM source_priority p JOIN source s ON s.id = p.source_id AND s.tenant_id = p.tenant_id JOIN metric m ON m.id = metric_id WHERE m.name = '" + metric + "'"
	}
	choose := func(metric, first string) answer {
		return anna.post("/settings/first", url.Values{"metric": {metric}, "first": {first}})
	}
	contains(t, anna.get("/settings").Body, `<option value="auto" selected>`)
	if r := choose("steps", phone); r.Header.Get("Location") != "/settings?done=sources&metric=steps#steps" {
		t.Fatalf("%d %s", r.Status, r.Header.Get("Location"))
	}
	choose("distance", watch)
	s.want(t, "anna-phone", order("steps"))
	s.want(t, "anna-watch", order("distance"))
	contains(t, anna.get("/settings").Body, `<option value="`+phone+`" selected>`)
	contains(t, anna.get("/compare?metric=steps&days=all").Body, `action="/settings/first"`, `<option value="`+phone+`" selected>`)
	choose("steps", watch)
	s.want(t, "anna-watch anna-phone", order("steps"))
	for _, x := range [][2]string{{"steps", bens}, {"steps", ""}, {"steps", "x"}, {"nothing", watch}, {"nothing", "auto"}} {
		if r := choose(x[0], x[1]); r.Status != http.StatusNotFound && r.Status != http.StatusUnprocessableEntity {
			t.Errorf("%v: %d", x, r.Status)
		}
	}
	s.want(t, "anna-watch anna-phone", order("steps"))
	choose("steps", "auto")
	s.want(t, "", order("steps"))
	s.want(t, "anna-watch", order("distance"))
}
