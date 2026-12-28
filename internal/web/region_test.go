package web

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/insights"
	"github.com/heliopsy/vitalsink/internal/summary"
)

// spec: web-app/Region and format
func TestDatesAndTimes(t *testing.T) {
	t.Parallel()
	// A Monday, with one digit in the day, the month and the hour.
	at := time.Date(2026, 6, 1, 9, 5, 0, 0, time.UTC)
	for r, want := range map[region]string{
		{}:                             "1 Jun 2026|1 Jun|1 June 2026|1 June|09:05|21:00",
		{Dates: "words", Twelve: true}: "1 Jun 2026|1 Jun|1 June 2026|1 June|9:05 AM|9 PM",
		{Dates: "dots"}:                "01.06.2026|01.06.|01.06.2026|01.06.|09:05|21:00",
		{Dates: "slashes"}:             "6/1/2026|6/1|6/1/2026|6/1|09:05|21:00",
		{Dates: "iso"}:                 "2026-06-01|06-01|2026-06-01|06-01|09:05|21:00",
	} {
		got := strings.Join([]string{r.date(at), r.day(at), r.longDate(at), r.longDay(at), r.time(at), r.hour(at.Truncate(time.Hour).Add(12 * time.Hour))}, "|")
		if got != want {
			t.Errorf("%+v: got %s, want %s", r, got, want)
		}
	}
	twelve := region{Twelve: true}
	for got, want := range map[string]string{
		twelve.clock(-55): "11:05 PM", twelve.clock(0): "12:00 AM", twelve.clock(720): "12:00 PM", twelve.clock(1439.7): "12:00 AM",
		region{}.clock(1439.7): "00:00", region{}.clock(-1440): "00:00",
		stop("since " + region{Dates: "dots"}.day(at)): "since 01.06.", stop("since " + region{}.day(at)): "since 1 Jun.",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	sunday := at.AddDate(0, 0, -1)
	if a, b, c, d := (region{}).intoWeek(at), (region{}).intoWeek(sunday), (region{Sunday: true}).intoWeek(at), (region{Sunday: true}).intoWeek(sunday); a != 0 || b != 6 || c != 1 || d != 0 {
		t.Error(a, b, c, d)
	}
}

// spec: web-app/Region and format
func TestUnits(t *testing.T) {
	t.Parallel()
	us := region{US: true}
	weight, warm, change := us.metric("weight"), us.metric("body_temperature"), us.metric("skin_temperature_change")
	run := workout{session: session{Activity: "running", Start: time.Unix(0, 0), End: time.Unix(1800, 0),
		Totals: map[string]float64{"distance_m": 5000, "elevation_gain_m": 100}}}
	ride := run
	ride.Activity = "cycling"
	figures := func(w workout, r region) string { return fmt.Sprint(w.view(r).Figures[1:]) }
	usual := map[int]usual{0: {Low: 76, Median: 77, High: 78}}
	for got, want := range map[string]string{
		weight.format(77): "169.8 lb", weight.about(-0.21): "0.46 lb", weight.difference(78, 77): "2.2 higher than",
		warm.format(37): "98.6 °F", warm.about(0.5): "0.9 °F", warm.gap(38, 37): "1.8", warm.trend(0.5): "Rising over the last 12 weeks, by about 0.9 °F a week.",
		change.format(0.5): "0.9 °F", change.format(0): "0.0 °F",
		us.metric("distance").format(5230): "3.2 mi", us.metric("blood_glucose").format(5): "5.0 mmol/L", us.metric("steps").format(900): "900",
		sayWeight(weight, 78.4, usual, 0): "Your weight is 3.1 lb higher than usual in the last 30 days.",
		run.say(us):                       "You covered 3.11 mi in 30 min.",
		figures(run, region{}):            "[{5.00 km Distance} {6:00 min/km Average pace} {100 m Climbed}]",
		figures(run, us):                  "[{3.11 mi Distance} {9:39 min/mi Average pace} {328 ft Climbed}]",
		figures(ride, region{}):           "[{5.00 km Distance} {10.0 km/h Average speed} {100 m Climbed}]",
		figures(ride, us):                 "[{3.11 mi Distance} {6.2 mph Average speed} {328 ft Climbed}]",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	for name, m := range metrics {
		if got := (region{}).metric(name); got.Unit != m.Unit || got.shown(5) != m.shown(5) || got.Span != m.Span {
			t.Errorf("%s is not as defined", name)
		}
	}
}

func chosen(changed ...string) url.Values {
	f := url.Values{"dates": {"words"}, "clock": {"24"}, "week": {"1"}, "units": {"metric"}, "zone": {"Europe/Berlin"}}
	for _, c := range changed {
		name, value, _ := strings.Cut(c, "=")
		f.Set(name, value)
	}
	return f
}

// spec: web-app/Region and format
func TestEveryPageFollowsTheRegion(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	for _, name := range []string{"anna", "ben"} {
		s.run(t, name, yearOfData)
	}
	if err := insights.Run(t.Context(), s.App); err != nil {
		t.Fatal(err)
	}
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	var ride string
	if err := s.Admin.QueryRow(t.Context(), `SELECT s.id::text FROM session s JOIN tenant t ON t.id = s.tenant_id
		WHERE t.name = 'anna' AND activity = 'cycling' ORDER BY start_at DESC LIMIT 1`).Scan(&ride); err != nil {
		t.Fatal(err)
	}
	pages := []string{"/", "/?day=" + time.Now().AddDate(0, 0, -9).Format(time.DateOnly), "/activity/" + ride, "/devices", "/settings"}
	for _, p := range healthPages[1:] {
		pages = append(pages, p, p+"?days=7", p+"?days=365")
	}
	before := map[string]string{}
	for _, p := range pages[3:] {
		before[p] = ben.get(p).Body
	}

	r := anna.post("/settings/region", chosen("dates=slashes", "clock=12", "week=0", "units=us"))
	contains(t, anna.follow(r, "/settings?done=region", nil).Body, "are saved", `value="slashes" selected`, `value="12" selected`, `value="0" selected`, `value="us" selected`)
	// The settings themselves show all choices, and one address needs the date in one form.
	months := "Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec"
	old := regexp.MustCompile(`\b\d{1,2} (` + months + `)|\d (km|kg|km/h|m|°C)\b|\b\d{2}:\d{2}( to|</|,|$)`)
	for _, p := range pages {
		if p == "/settings" {
			continue
		}
		if m := old.FindString(tags.ReplaceAllString(anna.get(p).Body, " ")); m != "" {
			t.Errorf("%s still says %q", p, m)
		}
	}
	for _, p := range healthPages[1:] { // the pattern itself has to find something
		if !old.MatchString(tags.ReplaceAllString(before[p], " ")) {
			t.Errorf("%s of ben has no date or unit", p)
		}
	}
	anna.shows("/body", " lb")
	anna.shows("/activity", "Sun Mon Tue Wed Thu Fri Sat", " mi")
	anna.shows("/activity/"+ride, " mph")
	anna.shows("/sleep", " AM", " PM")
	if body := anna.get("/sleep").Body; regexp.MustCompile(`<text[^>]*>\d+:00 [AP]M`).MatchString(body) {
		t.Error("the minutes do not fit beside a chart")
	}
	for p, was := range before {
		if ben.get(p).Body != was {
			t.Errorf("%s of ben changed", p)
		}
	}
	ben.shows("/body", " kg")

	for _, f := range []url.Values{chosen("dates=x"), chosen("clock=13"), chosen("week="), chosen("units=UK"), {}} {
		if r := anna.post("/settings/region", f); r.Status != http.StatusUnprocessableEntity || !strings.Contains(r.Body, `value="slashes" selected`) {
			t.Errorf("%v: %d", f, r.Status)
		}
	}
	anna.post("/settings/region", chosen())
	anna.shows("/body", " kg")
}

// spec: web-app/Change the time zone
func TestChangeTheTimeZone(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	// Half past midnight of today in Berlin is yesterday in New York.
	at := time.Now().In(berlin(t)).AddDate(0, 0, -1)
	at = time.Date(at.Year(), at.Month(), at.Day(), 0, 30, 0, 0, berlin(t))
	if err := db.EnsureMonths(t.Context(), s.App, "reading", at); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"anna", "ben"} {
		s.run(t, name, `INSERT INTO source (tenant_id, provider, device) VALUES ($person, 'test', 'watch');
			INSERT INTO reading (tenant_id, source_id, metric_id, start_at, end_at, value, record_id, record_version)
			SELECT $person, s.id, m.id, x, x, 66, 'r', x FROM source s, metric m, (VALUES ('`+at.Format(time.RFC3339)+`'::timestamptz)) v (x)
			WHERE s.tenant_id = $person AND m.name = 'resting_heart_rate';
			INSERT INTO dirty_period (tenant_id, source_id, metric_id, day)
			SELECT $person, s.id, m.id, '`+at.Format(time.DateOnly)+`' FROM source s, metric m WHERE s.tenant_id = $person AND m.name = 'resting_heart_rate'`)
	}
	rebuild := func() {
		t.Helper()
		if err := summary.Rebuild(t.Context(), s.App); err != nil {
			t.Fatal(err)
		}
	}
	day := func(name string) (d string) {
		t.Helper()
		err := s.Admin.QueryRow(t.Context(), "SELECT string_agg(y.day::text, ' ') FROM summary y JOIN tenant t ON t.id = y.tenant_id WHERE t.name = $1 AND hour_at IS NULL", name).Scan(&d)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	rebuild()
	page := anna.get("/settings").Body
	contains(t, page, "past days and insights are calculated again", "brought their own local time", `value="Europe/Berlin" selected`)
	if strings.Contains(page, "already deleted keep") {
		t.Error("nothing was deleted")
	}

	for _, zone := range []string{"Mars/Base", "", "localtime"} {
		if r := anna.post("/settings/region", chosen("zone="+zone, "units=us")); r.Status != http.StatusUnprocessableEntity || !strings.Contains(r.Body, "nknown time zone") {
			t.Errorf("%q: %d", zone, r.Status)
		}
	}
	contains(t, anna.get("/settings").Body, `value="Europe/Berlin" selected`, `value="metric" selected`)

	r := anna.post("/settings/region", chosen("zone=America/New_York"))
	contains(t, anna.follow(r, "/settings?done=zone", nil).Body, "Your time zone is changed", `value="America/New_York" selected`)
	rebuild()
	if got, want := day("anna"), at.AddDate(0, 0, -1).Format(time.DateOnly); got != want {
		t.Errorf("anna: %s, want %s", got, want)
	}
	if got, want := day("ben"), at.Format(time.DateOnly); got != want {
		t.Errorf("ben: %s, want %s", got, want)
	}
	contains(t, ben.get("/settings").Body, `value="Europe/Berlin" selected`)

	s.run(t, "anna", "INSERT INTO expired_day SELECT tenant_id, source_id, metric_id, day - 100 FROM summary WHERE tenant_id = $person AND hour_at IS NULL")
	contains(t, anna.get("/settings").Body, "already deleted keep")
}

// spec: web-app/Region and format
func TestRegionOfOthersIsOutOfReach(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	anna, ben := tenantID(t, s, "anna"), tenantID(t, s, "ben")
	s.run(t, "ben", "INSERT INTO region_setting (tenant_id) VALUES ($person)")
	err := db.InTenant(t.Context(), s.App, anna, func(tx pgx.Tx) error {
		tag, err := tx.Exec(t.Context(), "UPDATE region_setting SET units = 'us'")
		if err == nil && tag.RowsAffected() != 0 {
			t.Error("the setting of ben was changed")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	err = db.InTenant(t.Context(), s.App, anna, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), "INSERT INTO region_setting (tenant_id, units) VALUES ($1, 'us') ON CONFLICT (tenant_id) DO UPDATE SET units = 'us'", ben)
		return err
	})
	if !db.Refused(err) {
		t.Errorf("got %v", err)
	}
}

// spec: web-app/Change the time zone
func TestZoneForANewPerson(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", "UPDATE web_login SET admin = true WHERE tenant_id = $person")
	anna := s.as(t, "anna")
	contains(t, anna.get("/people").Body, "data-browser-zone", `value="Europe/Berlin" selected`, `value="Asia/Tokyo"`)
	// After a mistake the choice of the administrator stays.
	body := anna.post("/people", url.Values{"name": {"Not a name"}, "zone": {"Asia/Tokyo"}}).Body
	contains(t, body, `value="Asia/Tokyo" selected`)
	if strings.Contains(body, "data-browser-zone") {
		t.Error("the browser would replace the choice")
	}
}
