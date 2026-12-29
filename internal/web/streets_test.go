package web

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/heliopsy/vitalsink/internal/config"
)

// mapOf returns the start of a map file of that region, and some bytes instead of tiles.
func mapOf(west, south, east, north float64) []byte {
	b := append([]byte("PMTiles\x03"), make([]byte, 119)...)
	b[97], b[98], b[99] = 2, 2, 1
	for i, v := range []float64{west, south, east, north} {
		binary.LittleEndian.PutUint32(b[102+4*i:], uint32(int32(math.Round(v*1e7)))) //nolint:gosec // as in the format
	}
	return append(b, "tiles"...)
}

// spec: web-app/Streets from the own server
func TestStreets(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "streets.pmtiles")
	s := newSite(t, config.Config{MapFile: file})
	s.run(t, "anna", walks)
	anna := s.as(t, "anna")
	walk := fmt.Sprintf("/activity/%d", s.session(t, "w1"))
	plain := func(why, page string) {
		t.Helper()
		body := anna.shows(page)
		for _, not := range []string{"maplibre", "pmtiles", "data-line", "data-lat", "from your own server"} {
			if strings.Contains(body, not) {
				t.Errorf("%s: %s has %s", why, page, not)
			}
		}
	}
	plain("no file", "/map")
	plain("no file", walk)
	if r := anna.get("/map/streets"); r.Status != http.StatusNotFound {
		t.Errorf("no file: %d", r.Status)
	}

	write := func(b []byte) {
		t.Helper()
		if err := os.WriteFile(file, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write([]byte("something else"))
	plain("wrong file", "/map")

	// No restart is needed.
	write(mapOf(13, 52, 14, 53))
	for _, page := range []string{"/map", walk} {
		body := anna.shows(page, "from your own server")
		for _, want := range []string{"/static/maplibre-gl.mjs?v=", "/static/maplibre-gl-worker.mjs?v=", `data-map="/map/streets?v=`, `data-line="M`, `data-unit="metric"`, `data-lat="52.`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s has no %s", page, want)
			}
		}
		if !strings.Contains(body, ` d="M`) {
			t.Errorf("%s has no drawing for browsers without a map", page)
		}
	}
	plain("another area", fmt.Sprintf("/map?area=%d", s.session(t, "w4")))

	ask := func(b *browser) (int, http.Header, string) {
		t.Helper()
		r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.URL+"/map/streets", nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Range", "bytes=127-131")
		res, err := b.http.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, res.Header, string(body)
	}
	if status, h, body := ask(anna); status != http.StatusPartialContent || body != "tiles" || !strings.HasPrefix(h.Get("Cache-Control"), "private") || h.Get("ETag") == "" {
		t.Errorf("part of the file: %d %q %v", status, body, h)
	}
	if status, _, body := ask(s.browser(t)); status != http.StatusSeeOther || body == "tiles" {
		t.Errorf("not signed in: %d %q", status, body)
	}
}

func TestReadStreets(t *testing.T) {
	t.Parallel()
	good := mapOf(-22.3, -41.2, 28.7, 44.3)
	s, err := readStreets(strings.NewReader(string(good)))
	if err != nil || s.west != -22.3 || s.south != -41.2 || s.east != 28.7 || s.north != 44.3 {
		t.Errorf("%+v %v", s, err)
	}
	for i, v := range map[int]byte{0: 'x', 7: 2, 97: 3, 98: 4, 99: 2} {
		b := append([]byte{}, good...)
		b[i] = v
		if _, err := readStreets(strings.NewReader(string(b))); err == nil {
			t.Errorf("accepts byte %d = %d", i, v)
		}
	}
	if _, err := readStreets(strings.NewReader("PMTiles")); err == nil {
		t.Error("accepts a short file")
	}
}
