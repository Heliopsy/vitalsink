package web

import (
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/heliopsy/vitalsink/internal/config"
)

// spec: web-app/About page
func TestAbout(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	anna := s.as(t, "anna")
	contains(t, anna.get("/").Body, `<a href="/about">`)
	body := anna.get("/about").Body
	contains(t, body, `<a href="/about" aria-current="page">`, "Version "+version, "no telemetry", "not a medical device", "AGPL-3.0 license", "no warranty",
		`href="https://github.com/Heliopsy/vitalsink"`, `href="https://github.com/Heliopsy/vitalsink/releases/tag/v`+version+`"`)
	// The address of this server is nobody else's business, and the page stays open.
	links := regexp.MustCompile(`<a [^>]*href="https://[^>]*>`).FindAllString(body, -1)
	if len(links) < 5 {
		t.Errorf("only %d links", len(links))
	}
	for _, l := range links {
		if !strings.Contains(l, `rel="noreferrer"`) || !strings.Contains(l, `target="_blank"`) {
			t.Errorf("link without noreferrer or a tab of its own: %s", l)
		}
	}
	if r := s.browser(t).get("/about"); r.Status != http.StatusSeeOther || r.Header.Get("Location") != "/login" {
		t.Errorf("without signing in: %d", r.Status)
	}
}

// spec: web-app/About page
func TestVersionIsTheRelease(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("../../.release-please-manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var released map[string]string
	if err := json.Unmarshal(b, &released); err != nil {
		t.Fatal(err)
	}
	if released["."] != version {
		t.Errorf("the page says %s, the release is %s", version, released["."])
	}
}
