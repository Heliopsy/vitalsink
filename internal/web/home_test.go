package web

import (
	"encoding/json"
	"image/png"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/heliopsy/vitalsink/internal/config"
)

// spec: web-app/On the home screen
func TestHomeScreen(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	anna, nobody := s.as(t, "anna"), s.browser(t)
	r := nobody.get("/manifest.webmanifest")
	if r.Status != http.StatusOK || r.Header.Get("Content-Type") != "application/manifest+json" {
		t.Fatalf("manifest: %d %s", r.Status, r.Header.Get("Content-Type"))
	}
	if anna.get("/manifest.webmanifest").Body != r.Body || strings.Contains(r.Body, "anna") {
		t.Error("the manifest depends on the person")
	}
	var m struct {
		Name       string
		StartURL   string `json:"start_url"`
		Scope      string
		Display    string
		ThemeColor string `json:"theme_color"`
		Icons      []struct{ Src, Sizes, Type, Purpose string }
	}
	if err := json.Unmarshal([]byte(r.Body), &m); err != nil {
		t.Fatal(err)
	}
	if m.Name != "vitalsink" || m.StartURL != "/" || m.Scope != "/" || m.Display != "standalone" || len(m.Icons) != 3 {
		t.Errorf("manifest %+v", m)
	}
	for _, i := range m.Icons {
		icon := nobody.get(i.Src)
		if icon.Status != http.StatusOK || icon.Header.Get("Content-Type") != i.Type {
			t.Errorf("%s: %d %s", i.Src, icon.Status, icon.Header.Get("Content-Type"))
		}
	}
	for _, page := range []answer{nobody.get("/login"), anna.get("/")} {
		contains(t, page.Body, `<link rel="manifest" href="/manifest.webmanifest">`, `rel="apple-touch-icon"`, `content="`+m.ThemeColor+`"`)
		touch := regexp.MustCompile(`apple-touch-icon" href="([^"]+)"`).FindStringSubmatch(page.Body)
		if touch == nil || nobody.get(touch[1]).Status != http.StatusOK {
			t.Error("no icon for iPhones")
		}
		// Without a connection nothing earlier can be shown: the browser stores no page.
		if page.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("a page can stay on the phone: %v", page.Header)
		}
	}
	// A service worker could keep pages. Ours must stay without everything that this needs.
	worker := nobody.get("/worker.js")
	if worker.Status != http.StatusOK || !strings.HasPrefix(worker.Header.Get("Content-Type"), "text/javascript") {
		t.Fatalf("worker: %d %s", worker.Status, worker.Header.Get("Content-Type"))
	}
	code := regexp.MustCompile(`(?m)^\s*//.*$`).ReplaceAllString(worker.Body, "")
	if m := regexp.MustCompile(`(?i)fetch|cache|indexedDB|importScripts|XMLHttpRequest`).FindString(code); m != "" {
		t.Errorf("the worker uses %q", m)
	}
	if got := regexp.MustCompile(`addEventListener\("(\w+)"`).FindAllStringSubmatch(code, -1); len(got) != 2 || got[0][1] != "push" || got[1][1] != "notificationclick" {
		t.Errorf("the worker listens to %v", got)
	}
}

func TestIconSizes(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]int{"icon-180.png": 180, "icon-192.png": 192, "icon-512.png": 512} {
		f, err := files.Open("static/" + name)
		if err != nil {
			t.Fatal(err)
		}
		c, err := png.DecodeConfig(f)
		_ = f.Close()
		if err != nil || c.Width != want || c.Height != want {
			t.Errorf("%s: %d x %d, %v", name, c.Width, c.Height, err)
		}
	}
}
