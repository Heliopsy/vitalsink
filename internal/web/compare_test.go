package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/heliopsy/vitalsink/internal/adapters/garmin"
	"github.com/heliopsy/vitalsink/internal/adapters/healthbridge"
	"github.com/heliopsy/vitalsink/internal/adapters/healthlog"
	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/imports"
	"github.com/heliopsy/vitalsink/internal/summary"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

// Days are counted from the present one of the person: n = 1 is yesterday.
const severalWatches = `
SELECT set_config('app.tenant_id', $person::text, false);
INSERT INTO source (tenant_id, provider, device) VALUES
	($person, 'generic', 'Watch A'), ($person, 'generic', 'Watch B'), ($person, 'generic', 'Copy of A'), ($person, 'generic', 'Phone <b>');
INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
SELECT $person, s.id, m.id, (now() AT TIME ZONE t.time_zone)::date - n, x.v, 1
FROM tenant t, metric m, generate_series(0, 20) n CROSS JOIN LATERAL (VALUES
	('Watch A', CASE WHEN n = 0 THEN 1 ELSE 8000 + n END),
	-- 1,000 less, once 3,000 less, and far more on days on which A was not worn.
	('Watch B', CASE WHEN n = 0 THEN 99999 WHEN n = 4 THEN 5004 WHEN n > 10 THEN 50000 ELSE 7000 + n END),
	('Copy of A', 8000 + n)) x (device, v)
JOIN source s ON s.device = x.device
WHERE s.tenant_id = $person AND t.id = $person AND m.name = 'steps' AND NOT (x.device <> 'Watch B' AND n > 10);
INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count)
SELECT $person, s.id, m.id, (now() AT TIME ZONE t.time_zone)::date - n, 50, 60, CASE s.device WHEN 'Watch A' THEN 110 ELSE 116 END, 2
FROM tenant t, metric m, source s, generate_series(1, 5) n
WHERE s.tenant_id = $person AND t.id = $person AND m.name = 'resting_heart_rate' AND s.device IN ('Watch A', 'Watch B');
INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count)
SELECT $person, s.id, m.id, (now() AT TIME ZONE t.time_zone)::date - CASE s.device WHEN 'Watch A' THEN 3 ELSE 6 END, 80, 80, 80, 1
FROM tenant t, metric m, source s
WHERE s.tenant_id = $person AND t.id = $person AND m.name = 'weight' AND s.device IN ('Watch A', 'Phone <b>');
INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
SELECT $person, s.id, m.id, (now() AT TIME ZONE t.time_zone)::date - 1, 5, 1
FROM tenant t, metric m, source s WHERE s.tenant_id = $person AND t.id = $person AND m.name = 'floors' AND s.device = 'Watch A';`

func TestCompare(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", severalWatches)
	anna, ben := s.as(t, "anna"), s.as(t, "ben")

	// spec: web-app/Compare sources
	t.Run("two watches", func(t *testing.T) {
		b := *anna
		b.t = t
		body := b.shows("/compare", "Watch B measures 1,200 fewer steps a day than Watch A.", "Difference to Watch A",
			"−1,200 (15%)", "−3,000 on", "8,006", "6,806", "10 of 29", "20 of 29")
		// What only one of them has, and today, would change all of these figures.
		if n := strings.Count(body, `class="line a`); n != 5 {
			t.Errorf("%d lines instead of 3 and 2", n)
		}
		if strings.Contains(text(body), "99,999") {
			t.Error("today is not over and must not be compared")
		}
		if strings.Contains(body, "metric=floors") {
			t.Error("floors come from one source only")
		}
		b.shows("/compare?metric=resting_heart_rate&days=7", "Watch B measures 3 bpm more than Watch A.", "&#43;3 bpm", "5 of 7")
		if strings.Contains(b.shows("/compare?metric=resting_heart_rate"), "exactly the same values") {
			t.Error("an equal pulse is no sign of a copy")
		}
		b.shows("/compare?days=365", "The last year", "−1,200")
		b.shows("/compare?metric=nothing%27--&days=x", "Watch B measures")
	})

	// spec: web-app/Compare sources
	t.Run("copy", func(t *testing.T) {
		b := *anna
		b.t = t
		body := text(b.shows("/compare", "Copy of A and Watch A have exactly the same values"))
		if strings.Contains(body, "Watch B and Watch A have exactly") {
			t.Error("B is no copy")
		}
	})

	// spec: web-app/Compare sources
	t.Run("no common day", func(t *testing.T) {
		b := *anna
		b.t = t
		body := b.shows("/compare?metric=weight", "no day on which both have data")
		if strings.Contains(body, "Difference to") || strings.Contains(body, "Phone <b>") {
			t.Error("there is no difference to show, and names are text")
		}
	})

	// spec: web-app/Own data only
	t.Run("another person", func(t *testing.T) {
		b := *ben
		b.t = t
		if body := b.shows("/compare?metric=steps", "Nothing to compare yet"); strings.Contains(body, "Watch A") {
			t.Error("ben sees a source of anna")
		}
		if r := s.browser(t).get("/compare"); r.Status != http.StatusSeeOther {
			t.Errorf("not signed in: %d", r.Status)
		}
	})
}

// Differences in units with another zero, and in minutes.
func TestSigned(t *testing.T) {
	t.Parallel()
	us := region{US: true}
	for _, c := range []struct {
		got, want string
	}{
		{signed(metrics["steps"], -1234.4), "−1,234"},
		{signed(metrics["steps"], 0.2), "0"},
		{signed(metrics["sleep_duration"], -75), "−1 h 15 min"},
		{signed(us.metric("body_temperature"), 0.5), "+0.9 °F"},
		{signed(us.metric("weight"), 1), "+2.2 lb"},
	} {
		if c.got != c.want {
			t.Errorf("%q instead of %q", c.got, c.want)
		}
	}
}

// spec: web-app/Compare sources
func TestSourceNames(t *testing.T) {
	names := sourceNames{phones: map[string]string{"health-bridge": "My iPhone"}}
	for _, x := range []struct{ provider, device, app, title, name string }{
		{"garmin", "", "", "Garmin", "Garmin"},
		{"health-connect", "", "", "Android phone", "Android phone"},
		{"health-connect", "", "com.sec.android.app.shealth", "Samsung Health, Android phone", "Samsung Health"},
		{"health-connect", "", "org.example", "org.example, Android phone", "org.example, Android phone"},
		{"generic", "WALKINGPAD", "", "WALKINGPAD", "WALKINGPAD"},
		{"generic", "", "", "Script or tool", "Script or tool"},
		{"apple_health", "Watch", "", "Watch, My iPhone", "Watch"},
		{"samsung_health", "", "daily totals", "daily totals, Samsung Health file", "daily totals, Samsung Health file"},
	} {
		s := summary.Source{Provider: x.provider, Device: x.device, App: x.app}
		if got := names.title(s); got != x.title {
			t.Errorf("%v: title %q", x, got)
		}
		if got := names.short(s); got != x.name {
			t.Errorf("%v: name %q", x, got)
		}
	}
}

// spec: web-app/Compare sources
func TestPhonesKeepTheirNames(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", `SELECT ensure_month('raw_message', now()::date);
	INSERT INTO credential (tenant_id, id, adapter, label, token_hash, created_at)
		SELECT $person, id::uuid, 'healthlog-sync', label, sha256(label::bytea), now() - interval '9 days'
		FROM (VALUES ('00000000-0000-0000-0000-000000000001', 'Old phone'), ('00000000-0000-0000-0000-000000000002', 'My Samsung'),
			('00000000-0000-0000-0000-000000000003', 'Never sent')) x (id, label);
	INSERT INTO raw_message (tenant_id, id, received_at, adapter, kind, credential_id, body, sha256, status)
		SELECT $person, gen_random_uuid(), now() + n * interval '1 second', 'healthlog-sync', 'batch', ('00000000-0000-0000-0000-00000000000' || n)::uuid, '{}', sha256(n::text::bytea), 'parsed'
		FROM generate_series(1, 2) n;
	INSERT INTO source (tenant_id, provider, app) VALUES ($person, 'health-connect', ''), ($person, 'health-connect', 'com.sec.android.app.shealth');
	INSERT INTO summary (tenant_id, source_id, metric_id, day, count, sum, min, max)
		SELECT $person, s.id, m.id, current_date - 2, 1, 5000, 5000, 5000 FROM source s, metric m WHERE s.provider = 'health-connect' AND m.name = 'steps'`)
	page := s.as(t, "anna").get(comparePath + "?metric=steps").Body
	contains(t, page, "My Samsung", "Samsung Health, My Samsung")
	for _, no := range []string{"health-connect", "shealth", "Old phone", "Never sent"} {
		if strings.Contains(page, no) {
			t.Errorf("the page says %q", no)
		}
	}
}

// The dashboards take the names from the database.
//
// spec: dashboards/Same names as the web app
func TestDashboardsUseTheSameNames(t *testing.T) {
	t.Parallel()
	c := testdb.Pool(t, testdb.New(t).OwnerURL)
	apps := []string{"", "daily totals", "Zepp Life", "Garmin", "org.example"}
	for app := range androidApps {
		apps = append(apps, app)
	}
	compare := func(provider, device, app, phone string) {
		names := sourceNames{phones: map[string]string{}}
		if phone != "" {
			names.phones[adapterOf(provider)] = phone
		}
		var got string
		if err := c.QueryRow(t.Context(), "SELECT source_label($1, $2, $3, $4)", provider, device, app, phone).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if want := names.title(summary.Source{Provider: provider, Device: device, App: app}); got != want {
			t.Errorf("%q, %q, %q, %q: %q in the dashboards, %q in the app", provider, device, app, phone, got, want)
		}
	}
	for _, provider := range []string{garmin.Name, generic, "health-connect", "apple_health", "google_takeout", "samsung_health", "apple_health_export", "mi_fitness", "zepp_life", "garmin_export", "new"} {
		for _, app := range apps {
			for _, device := range []string{"", "Watch", "Garmin", "a\u202e\u200bb\tc"} {
				compare(provider, device, app, "")
				if provider == "health-connect" || provider == "apple_health" {
					compare(provider, device, app, "My phone")
				}
			}
		}
	}
	adapters := []string{healthlog.Name, healthbridge.Name, garmin.Name, generic, "new"}
	for _, f := range imports.Formats {
		adapters = append(adapters, f.Name)
	}
	for _, name := range adapters {
		var got string
		if err := c.QueryRow(t.Context(), "SELECT adapter_label($1)", name).Scan(&got); err != nil || got != kindTitle(name) {
			t.Errorf("%s: %q in the dashboards, %q in the app, %v", name, got, kindTitle(name), err)
		}
	}
}
