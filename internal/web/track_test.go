package web

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/heliopsy/vitalsink/internal/config"
)

// walks adds workouts of invented places: two walks in Berlin, one of them recorded by two
// devices, a ride in Wellington, and one workout without a route.
const walks = `
INSERT INTO source (tenant_id, provider, device, app) VALUES ($person, 'garmin', '', ''), ($person, 'samsung_health', 'SM-R965F', '');
INSERT INTO session (tenant_id, source_id, kind, activity, start_at, end_at, offset_minutes, record_id, record_version, details)
SELECT $person, (SELECT id FROM source WHERE tenant_id = $person AND provider = v.provider), 'workout', v.activity, v.at::timestamptz, v.at::timestamptz + interval '10 minutes', 60, v.record, now(),
	jsonb_build_object('totals', jsonb_build_object('distance_m', v.meters), 'curve', (SELECT jsonb_agg(CASE WHEN v.lat IS NULL THEN jsonb_build_object('t', t, 'hr', 100)
		ELSE jsonb_build_object('t', t, 'lat', v.lat + t / 1e5, 'lon', v.lon + t / 1e5, 'speed', 1 + t / 600.0)
			|| CASE WHEN v.provider = 'garmin' THEN jsonb_build_object('hr', 90 + t / 10) ELSE '{}' END END) FROM generate_series(0, 600, 5) t))
FROM (VALUES ('garmin', 'walking', '2025-03-01 10:00+01', 'w1', 1200, 52.52, 13.40), ('garmin', 'walking', '2026-05-02 10:00+01', 'w2', 1300, 52.50, 13.38),
	('samsung_health', 'walking', '2026-05-02 10:01+01', 'w3', 1290, 52.50, 13.38), ('garmin', 'cycling', '2026-06-03 10:00+01', 'w4', 4000, -41.29, 174.77),
	('garmin', 'strength_training', '2026-07-04 10:00+01', 'w5', 0, NULL, NULL)) v (provider, activity, at, record, meters, lat, lon);`

func (s *site) session(t *testing.T, record string) (id int64) {
	t.Helper()
	if err := s.Admin.QueryRow(t.Context(), "SELECT id FROM session WHERE record_id = $1", record).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// spec: web-app/Route of a workout
func TestRouteOfAWorkout(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", walks)
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	page := fmt.Sprintf("/activity/%d", s.session(t, "w1"))
	body := anna.shows(page, "Route", "Start", "Finish", "Speed: 3.", "km/h")
	for _, want := range []string{`class="way w1"`, `class="way w5"`, `?colour=pulse#route`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %s", want)
		}
	}
	anna.shows(page+"?colour=pulse", "Pulse: 9", "bpm")
	if body := anna.shows(fmt.Sprintf("/activity/%d", s.session(t, "w3"))); strings.Contains(body, "?colour=") {
		t.Error("offers the pulse although the watch sent none")
	}
	if body := anna.shows(fmt.Sprintf("/activity/%d", s.session(t, "w5"))); strings.Contains(body, "Route") {
		t.Error("speaks of a route that is not there")
	}
	if r := ben.get(page); r.Status != http.StatusNotFound {
		t.Errorf("another person: %d", r.Status)
	}
}

// spec: web-app/Map of all routes
func TestMapOfAllRoutes(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", walks)
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	// The walk of two devices counts once.
	body := anna.shows("/map", "2 routes near Berlin, 2.50 km in all", "Near Berlin 2", "Near Wellington 1", "All years 3", "2026 2", "2025 1")
	if n := strings.Count(body, `data-month=`); n != 2 {
		t.Errorf("%d routes on the map", n)
	}
	if !strings.Contains(body, `data-month="14"`) || !strings.Contains(body, "May 2026") {
		t.Error("no months for the timeline")
	}
	wellington := fmt.Sprintf("/map?area=%d", s.session(t, "w4"))
	if !strings.Contains(body, wellington) {
		t.Errorf("no link to %s", wellington)
	}
	anna.shows(wellington, "1 route near Wellington, 4.00 km in all")
	anna.shows("/map?year=2025", "1 route near Berlin")
	anna.shows("/map?year=1&area=x", "2 routes near Berlin")
	ben.shows("/map", "No routes yet")
}

// spec: web-app/All-time figures
func TestAllTimeFigures(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", walks+`
		INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
		SELECT $person, (SELECT id FROM source WHERE tenant_id = $person AND provider = 'garmin'), (SELECT id FROM metric WHERE name = 'steps'), '2025-01-01'::date + n, 100000 + n, 1 FROM generate_series(0, 11) n;
		INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
		SELECT $person, (SELECT id FROM source WHERE tenant_id = $person AND provider = 'samsung_health'), (SELECT id FROM metric WHERE name = 'steps'), '2025-01-05'::date, 5, 1;
		-- The last day has a bike ride in it.
		INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
		SELECT $person, (SELECT id FROM source WHERE tenant_id = $person AND provider = 'garmin'), (SELECT id FROM metric WHERE name = 'distance'), '2025-01-01'::date + n, CASE n WHEN 11 THEN 200000 ELSE 70000 + n END, 1 FROM generate_series(0, 11) n;`)
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	body := anna.shows("/all-time", "Since 1 January 2025", "1,200,066", "on 12 days", "Most steps in a day", "100,011", "12 January 2025",
		"770.1 km on 11 days", "Farthest on foot in a day 70.0 km 11 January 2025",
		"1,000,000 steps", "10 January 2025", "Farthest workout 4.00 km Cycling, 3 June 2026", "in a row with 10,000 steps 12 days 1", "Walking 2 20 min 2.50 km 1.30 km",
		"3,799,934 more to 5,000,000 steps")
	for _, not := range []string{"Floors", "Heartbeats", "Lowest resting pulse"} {
		if strings.Contains(text(body), not) {
			t.Errorf("shows %s, which was never measured", not)
		}
	}
	ben.shows("/all-time", "No data here yet")
}
