package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/heliopsy/vitalsink/internal/config"
)

// spec: web-app/Own names for devices
// spec: dashboards/Same names as the web app
func TestOwnNames(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	for _, name := range []string{"anna", "ben"} {
		s.run(t, name, `INSERT INTO source (tenant_id, provider, device) VALUES ($person, 'test', 'SM-R930'), ($person, 'test', 'Watch B');
			INSERT INTO summary (tenant_id, source_id, metric_id, day, count, sum, min, max)
			SELECT $person, o.id, m.id, current_date - n, 1, 5000 + n, 5000, 5000 FROM source o, metric m, generate_series(1, 20) n WHERE m.name = 'steps' AND o.tenant_id = $person;
			INSERT INTO credential (tenant_id, adapter, label, token_hash) VALUES ($person, 'healthlog-sync', 'Old phone', sha256(convert_to($person::text, 'UTF8'))),
				($person, 'healthlog-sync', 'Tablet', sha256(convert_to($person::text || '2', 'UTF8')))`)
	}
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	id := func(sql string) (out string) {
		t.Helper()
		if err := s.Admin.QueryRow(t.Context(), sql+" AND tenant_id = (SELECT id FROM tenant WHERE name = 'anna')").Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	watch, other := id("SELECT id::text FROM source WHERE device = 'SM-R930'"), id("SELECT id::text FROM source WHERE device = 'Watch B'")
	phone := id("SELECT id::text FROM credential WHERE label = 'Old phone'")
	source := func(b *browser, id, name string) answer {
		return b.post("/devices/sources", url.Values{"source": {id}, "name": {name}})
	}
	device := func(b *browser, id, name string) answer {
		return b.post("/devices/rename", url.Values{"device": {id}, "name": {name}})
	}

	if r := source(anna, watch, " My <Galaxy>  Watch "); r.Header.Get("Location") != "/devices?done=renamed&names=1#names" {
		t.Fatalf("source: %d", r.Status)
	}
	for _, page := range []string{"/devices", "/settings", "/compare?metric=steps"} {
		body := anna.get(page).Body
		contains(t, body, "My &lt;Galaxy&gt; Watch")
		if page != "/devices" && strings.Contains(body, "SM-R930") {
			t.Errorf("%s has the old name", page)
		}
		if strings.Contains(ben.get(page).Body, "Galaxy") {
			t.Errorf("ben sees the name on %s", page)
		}
	}
	// The owner sees all people, and the view is the one of the dashboards.
	s.owner(t, "DO $$ BEGIN IF (SELECT count(*) FROM chart_source WHERE name = 'My <Galaxy> Watch') <> 1 THEN RAISE 'the dashboards have another name'; END IF; END $$")

	if r := device(anna, phone, "Pixel"); r.Header.Get("Location") != "/devices?done=renamed" {
		t.Fatalf("device: %d", r.Status)
	}
	contains(t, anna.get("/devices?done=renamed").Body, "Pixel", "The new name is saved.")

	for name, r := range map[string]answer{
		"name of the other source": source(anna, other, "my <galaxy> watch"), "too long": source(anna, other, strings.Repeat("a", maxName+1)),
		"turns the text": source(anna, other, "a\u202eb"), "name of the other phone": device(anna, phone, "tablet"), "no name": device(anna, phone, " "),
	} {
		if r.Status != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d", name, r.Status)
		}
	}
	for name, r := range map[string]answer{
		"source of anna": source(ben, watch, "x"), "phone of anna": device(ben, phone, "x"), "no number": source(anna, "x", "x"), "no phone": device(anna, "x", "x"),
	} {
		if r.Status != http.StatusNotFound {
			t.Errorf("%s: %d", name, r.Status)
		}
	}
	source(anna, watch, "")
	contains(t, anna.get("/devices").Body, "SM-R930")
	s.want(t, "0", "SELECT count(*) FROM source WHERE own_name IS NOT NULL")
}
