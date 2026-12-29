package web

import (
	"encoding/json"
	"net/http"
)

// homeRoutes lets phones put the app on the home screen. The browser fetches the manifest
// without the session, so it is open to everybody and says nothing about people.
func (a *app) homeRoutes() error {
	type icon struct {
		Src     string `json:"src"`
		Sizes   string `json:"sizes"`
		Type    string `json:"type"`
		Purpose string `json:"purpose"`
	}
	manifest, err := json.Marshal(map[string]any{
		"id": "/", "start_url": "/", "scope": "/", "display": "standalone", "lang": "en",
		"name": "vitalsink", "short_name": "vitalsink", "description": "Your health data, on your own server.",
		// --ground of the light mode. A manifest has no second colour for the dark one.
		"background_color": "#f2f3f7", "theme_color": "#f2f3f7",
		"icons": []icon{
			{a.assets["icon.svg"], "any", "image/svg+xml", "any"},
			{a.assets["icon-192.png"], "192x192", "image/png", "any"},
			// Android cuts this one into its own shape, so it has no round corners and more room.
			{a.assets["icon-512.png"], "512x512", "image/png", "maskable"},
		},
	})
	if err != nil {
		return err
	}
	a.open("GET /manifest.webmanifest", func(w http.ResponseWriter, _ *http.Request) error {
		w.Header().Set("Content-Type", "application/manifest+json")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_, _ = w.Write(manifest)
		return nil
	})
	// At the top, because a worker is only responsible for addresses below its own.
	worker, err := files.ReadFile("static/worker.js")
	if err != nil {
		return err
	}
	a.open("GET /worker.js", func(w http.ResponseWriter, _ *http.Request) error {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(worker)
		return nil
	})
	return nil
}
