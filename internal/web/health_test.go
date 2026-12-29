package web

import (
	_ "embed"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/insights"
)

//go:embed testdata/year.sql
var yearOfData string

var healthPages = []string{"/", "/heart", "/sleep", "/activity", "/body"}

// run executes SQL as the owner of the database. $person stands for the id of a person.
func (s *site) run(t *testing.T, person, sql string) {
	t.Helper()
	c, err := pgx.Connect(t.Context(), s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(t.Context()) }()
	if _, err := c.Exec(t.Context(), "SELECT set_config('seed.person', $1, false)", person); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec(t.Context(), strings.ReplaceAll(sql, "$person", "(SELECT id FROM tenant WHERE name = '"+person+"')")); err != nil {
		t.Fatal(err)
	}
}

var tags = regexp.MustCompile(`<[^>]*>|\s+`)

// text is what a person reads.
func text(body string) string {
	return strings.Join(strings.Fields(tags.ReplaceAllString(body, " ")), " ")
}

func (b *browser) shows(path string, want ...string) string {
	b.t.Helper()
	r := b.get(path)
	if r.Status != http.StatusOK {
		b.t.Fatalf("%s: %d", path, r.Status)
	}
	got := text(r.Body)
	for _, w := range want {
		if !strings.Contains(got, w) {
			b.t.Errorf("%s does not say %q", path, w)
		}
	}
	return r.Body
}

// One test for all, because a year of data takes some seconds.
func TestHealthPagesWithAYearOfData(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", yearOfData)
	if err := insights.Run(t.Context(), s.App); err != nil {
		t.Fatal(err)
	}
	anna, ben := s.as(t, "anna"), s.as(t, "ben")

	// spec: web-app/Today and details
	t.Run("today", func(t *testing.T) {
		b := *anna
		b.t = t
		b.shows("/", "Sleep", "Last night", "Resting pulse", "HRV", "Today so far", "Yesterday", "Weight",
			"Resting pulse higher than usual", "not medical advice", "Nothing new from Demo phone since", "The last 14 days as a table")
		if body := b.shows("/"); strings.Contains(body, "from Demo watch") {
			t.Error("the watch still sends")
		}
	})

	// spec: web-app/Today and details
	t.Run("periods", func(t *testing.T) {
		b := *anna
		b.t = t
		for _, d := range []struct {
			query string
			slots int
		}{{"", 30}, {"?days=7", 7}, {"?days=30", 30}, {"?days=90", 90}, {"?days=365", 53}, {"?days=12", 30}, {"?days=x&skip=-4", 30}} {
			for _, p := range healthPages[1:] {
				body := b.shows(p+d.query, "7 days", "1 year")
				if !strings.Contains(body, fmt.Sprintf(`data-slots="%d"`, d.slots)) {
					t.Errorf("%s%s has no chart with %d slots", p, d.query, d.slots)
				}
			}
		}
		b.shows("/heart", "Pulse in the last 24 hours", "Resting pulse", "Heart rate variability", "Blood pressure", "Normal range")
		b.shows("/sleep", "Deep", "REM", "Target 7 h 20 min", "Bed and wake times", "regularity")
		b.shows("/activity", "Steps", "Active minutes", "Training load", "Running", "Average pulse")
		b.shows("/activity?days=365&skip=15", "16 to 30 of", "Newer", "Older")
		b.shows("/body", "Weight", "7-day average", "Blood oxygen")
	})

	// spec: web-app/Workouts of one sport
	t.Run("sports", func(t *testing.T) {
		b := *anna
		b.t = t
		all := b.get("/activity?days=90").Body
		contains(t, all, `aria-current="true">All <span>`, `days=90&amp;sport=running#workouts`, "Strength training <span>")
		if strings.Contains(all, " in all</p>") {
			t.Error("the sum is only for one sport")
		}
		one := b.get("/activity?days=90&sport=running").Body
		contains(t, one, `aria-current="true">Running <span>`, " workouts, ", " in all</p>",
			`href="?days=7&amp;sport=running#period"`, `<input type="hidden" name="sport" value="running">`)
		list := one[strings.Index(one, `<ul class="workouts">`):]
		if strings.Contains(list, ">Cycling</a>") || !strings.Contains(list, ">Running</a>") {
			t.Error("the list has another sport")
		}
		contains(t, b.get("/activity?days=365&sport=running").Body, "days=365&amp;sport=running&amp;skip=15#workouts")
		contains(t, b.get("/activity?days=90&sport=curling").Body, "No Curling in this period.", "Curling <span>0</span>", "Running <span>")
		if body := b.get("/activity?days=90&sport=" + url.QueryEscape("<b>x")).Body; strings.Contains(body, "<b>x") {
			t.Error("the address is not escaped")
		}
	})

	// spec: web-app/Usable on phones
	t.Run("values as text", func(t *testing.T) {
		b := *anna
		b.t = t
		for _, p := range healthPages[1:] {
			body := b.get(p).Body
			charts, tables := strings.Count(body, `class="plot"`), strings.Count(body, "<table>")
			if charts == 0 || tables < charts {
				t.Errorf("%s: %d charts, %d tables", p, charts, tables)
			}
		}
		// The watch was off 12 days ago. That day has no value and says so.
		day := time.Now().In(berlin(t)).AddDate(0, 0, -12).Format("Mon 2 Jan")
		if !regexp.MustCompile(`<th scope="row">` + day + `</th><td class="hint" colspan="2">no data</td>`).MatchString(b.get("/heart").Body) {
			t.Errorf("%s has to be shown without data", day)
		}
	})

	// spec: web-app/Self-contained pages
	t.Run("nothing inline", func(t *testing.T) {
		b := *anna
		b.t = t
		inline := regexp.MustCompile(`(?i)<style|\sstyle=|\son[a-z]+=|<script(?: [^>]*)?>[^<]|(src|href)="(https?:)?//|NaN|Inf|ZgotmplZ`)
		for _, p := range healthPages {
			if m := inline.FindString(b.get(p).Body); m != "" {
				t.Errorf("%s: %q", p, m)
			}
		}
	})

	var workout string
	if err := s.Admin.QueryRow(t.Context(), "SELECT id::text FROM session WHERE activity = 'cycling' ORDER BY start_at DESC LIMIT 1").Scan(&workout); err != nil {
		t.Fatal(err)
	}
	t.Run("workout", func(t *testing.T) {
		b := *anna
		b.t = t
		body := b.shows("/activity/"+workout, "Cycling", "Average speed", "Average pulse", "Zone 5", "Recorded by Demo watch", "No data")
		if strings.Contains(body, "52.0") {
			t.Error("the page holds a position")
		}
	})

	// spec: web-app/Own data only
	t.Run("another person", func(t *testing.T) {
		b := *ben
		b.t = t
		for _, id := range []string{workout, "0", "-1", "x", "99999999999999999999"} {
			if r := b.get("/activity/" + id); r.Status != http.StatusNotFound || strings.Contains(r.Body, "Cycling") {
				t.Errorf("workout %s: %d", id, r.Status)
			}
		}
		// spec: web-app/Today and details
		if body := b.shows("/", "There is no data yet"); !strings.Contains(body, `href="/devices">Connect a device`) {
			t.Error("no way to connect a device")
		}
		for _, p := range healthPages[1:] {
			if body := b.shows(p, "No data here yet"); strings.Contains(body, "<table>") || strings.Contains(body, "Demo") {
				t.Errorf("%s shows something", p)
			}
		}
	})
}

func berlin(t *testing.T) *time.Location {
	t.Helper()
	l, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// spec: web-app/Today and details
func TestOldAndFirstValues(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	ben := s.as(t, "ben")
	const today = "(now() AT TIME ZONE 'Europe/Berlin')::date"
	s.run(t, "ben", `INSERT INTO source (tenant_id, provider, device) VALUES ($person, 'generic', 'Scale <b>');
		INSERT INTO dirty_period (tenant_id, source_id, metric_id, day) SELECT $person, s.id, m.id, `+today+` FROM source s, metric m WHERE m.name = 'weight'`)
	ben.shows("/", "Your first data has arrived")
	s.run(t, "ben", `INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count)
		SELECT $person, s.id, m.id, `+today+` - 40, 81.5, 81.5, 81.5, 1 FROM source s, metric m WHERE m.name = 'weight'`)
	day := time.Now().In(berlin(t)).AddDate(0, 0, -40).Format("Mon 2 January")
	body := ben.shows("/", "81.5 kg", day, "After about two weeks of data")
	if strings.Contains(body, "There is no data") {
		t.Error("there is data")
	}
	ben.shows("/body?days=7", "Nothing was measured in this period")
	ben.shows("/body?days=90", "81.5 kg")
	// Quiet for more than a month is no news any more.
	if strings.Contains(body, "Nothing new from") {
		t.Error("an old source is still mentioned")
	}

	s.run(t, "ben", `INSERT INTO source (tenant_id, provider, device) VALUES ($person, 'generic', 'Band <b>');
		INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
		SELECT $person, s.id, m.id, `+today+` - d, 5000, 1 FROM source s, metric m, generate_series(6, 9) d WHERE m.name = 'steps' AND s.device LIKE 'Band%'`)
	if body := ben.shows("/", "Nothing new from Band"); strings.Contains(body, "Band <b>") {
		t.Error("a device name is not escaped")
	}
	for _, g := range []struct{ set, want string }{
		{"key_expires_at = now() + interval '5 days'", "The Garmin key ends in 5 days."},
		{"key_expires_at = now() - interval '1 day'", "The Garmin key has ended."},
		{"key_expires_at = now() + interval '90 days', paused = true", "Garmin is paused until you enter a new key."},
	} {
		s.run(t, "ben", `INSERT INTO garmin_account (tenant_id, key_expires_at, imported_from) VALUES ($person, now(), now()) ON CONFLICT DO NOTHING;
			UPDATE garmin_account SET `+g.set+` WHERE tenant_id = $person`)
		ben.shows("/", g.want)
	}
}

// Two devices that record the same night or workout must not show it twice, and what a source
// sends in an unknown form must not break a page.
func TestSessionsFromTwoSources(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "ben", `INSERT INTO source (tenant_id, provider, device) VALUES ($person, 'generic', 'A'), ($person, 'generic', 'B');
		INSERT INTO session (tenant_id, source_id, kind, activity, start_at, end_at, record_id, record_version, details)
		SELECT $person, s.id, 'workout', 'über_run', now() - interval '26 hours', now() - interval '25 hours', 'w', now(),
			CASE device WHEN 'A' THEN '{"totals": {"distance_m": "far", "avg_hr": 140}, "curve": "none"}'::jsonb ELSE '{"totals": 3}' END FROM source s;
		INSERT INTO session (tenant_id, source_id, kind, start_at, end_at, record_id, record_version, details)
		SELECT $person, s.id, 'sleep', now() - interval '9 hours', now() - interval '1 hour', 's', now(), '{"totals": {"asleep_s": 25200}}' FROM source s;
		INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
		SELECT $person, s.id, m.id, ((now() - interval '1 hour') AT TIME ZONE 'Europe/Berlin')::date, 420, 1 FROM source s, metric m WHERE m.name = 'sleep_duration'`)
	ben := s.as(t, "ben")
	body := ben.shows("/activity", "Über run", "140 bpm")
	if n := strings.Count(body, "Über run"); n != 1 {
		t.Errorf("the workout is shown %d times", n)
	}
	ben.shows("/sleep", "7 h")
	ben.shows("/", "7 h")
	var id string
	if err := s.Admin.QueryRow(t.Context(), "SELECT min(id)::text FROM session WHERE kind = 'workout'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	ben.shows("/activity/"+id, "sent no pulse curve")
}

// spec: web-app/Pulse of another device
func TestPulseOfAnotherDevice(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "ben", `SELECT ensure_month('reading', now() - interval '26 hours'), ensure_month('reading', now());
		INSERT INTO source (tenant_id, provider, device) VALUES ($person, 'generic', 'Pad'), ($person, 'generic', 'Watch');
		INSERT INTO session (tenant_id, source_id, kind, activity, start_at, end_at, record_id, record_version, details)
		SELECT $person, id, 'workout', 'walking', date_trunc('hour', now()) - interval '26 hours', date_trunc('hour', now()) - interval '25 hours', 'w', now(), '{"totals": {"distance_m": 5000}}' FROM source WHERE device = 'Pad';
		INSERT INTO reading (tenant_id, source_id, metric_id, start_at, end_at, value, record_id, record_version)
		SELECT $person, o.id, m.id, t, t, 110 + extract(minute FROM t) / 10, t::text, now() FROM source o, metric m,
			generate_series(date_trunc('hour', now()) - interval '26 hours', date_trunc('hour', now()) - interval '25 hours', '1 minute') t WHERE o.device = 'Watch' AND m.name = 'heart_rate'`)
	if err := insights.Run(t.Context(), s.App); err != nil {
		t.Fatal(err)
	}
	ben := s.as(t, "ben")
	ben.shows("/activity", "Average pulse", "113 bpm")
	var id string
	if err := s.Admin.QueryRow(t.Context(), "SELECT id::text FROM session").Scan(&id); err != nil {
		t.Fatal(err)
	}
	body := ben.shows("/activity/"+id, "Recorded by Pad", "the pulse is what Watch measured", "Average pulse", "Highest pulse")
	if !strings.Contains(body, `data-slots`) || strings.Contains(body, "sent no pulse curve for this workout") {
		t.Error("no curve")
	}
}

func TestCharts(t *testing.T) {
	t.Parallel()
	slots := make([]slot, 5)
	p := plot{Kind: "line", Slots: slots, Format: region{}.clock, Axis: short, Series: []series{{"x", "s1", []float64{1, 2, none, 4, none}}}}
	c := p.draw()
	if d := c.Lines[0].D; strings.Count(d, "M") != 2 || strings.Count(d, "L") != 1 {
		t.Errorf("a line crosses a missing day: %s", d)
	}
	if len(c.Shaded) != 2 || len(c.Rows) != 5 || c.Rows[2].Cells != nil {
		t.Errorf("missing days are not marked: %+v", c.Shaded)
	}
	p.Slots[4].Today = true
	if c = p.draw(); len(c.Shaded) != 1 {
		t.Error("today is not over and must not be marked")
	}
	p.Series[0].Values = []float64{none, none, none, none, none}
	if p.draw() != nil {
		t.Error("a chart without any value")
	}
	for _, x := range []struct{ low, high, from, to float64 }{{0, 14200, 0, 15000}, {52, 64, 50, 65}, {76.6, 79.6, 76, 80}, {0, 1, 0, 1}, {38, 146, 25, 150}} {
		if from, to, step := scale(x.low, x.high, nil); from > x.low || to < x.high || from != x.from && x.low != 0 || (to-from)/step > 5.01 {
			t.Errorf("%v to %v: %v to %v by %v", x.low, x.high, from, to, step)
		}
	}
}

func TestNumbersForPeople(t *testing.T) {
	t.Parallel()
	for got, want := range map[string]string{
		number(1234567.8, 1): "1,234,567.8", number(999, 0): "999", number(-0.04, 1): "0.0", number(-1200, 0): "−1,200",
		duration(432): "7 h 12 min", duration(59.6): "1 h", duration(120): "2 h", duration(5): "5 min",
		region{}.clock(-55): "23:05", region{}.clock(420): "07:00",
		metrics["weight"].about(-0.0894): "0.09 kg", metrics["steps"].about(1234): "1,200", metrics["resting_heart_rate"].about(0.31): "0.3 bpm",
		metrics["body_fat"].format(20.14): "20.1%", metrics["distance"].format(5230): "5.2 km",
		metrics["steps"].difference(900, 1000): "100 fewer than", metrics["weight"].difference(77.04, 76.96): "the same as",
		short(5000, 15000): "5k", short(5000, 8000): "5,000", activityName(""): "Workout", activityName("strength_training"): "Strength training",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// spec: web-app/VO2 max on the heart page
func TestVO2MaxOrWhyThereIsNone(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", `SELECT set_config('app.tenant_id', $person::text, false);
		INSERT INTO source (tenant_id, provider) VALUES ($person, 'garmin');
		INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count)
		SELECT $person, s.id, m.id, current_date - n, 50, 50, 50, 1 FROM source s, metric m, generate_series(1, 3) n
		WHERE s.tenant_id = $person AND m.name = 'resting_heart_rate';`)
	anna := s.as(t, "anna")
	if page := anna.shows("/heart", "Resting pulse"); strings.Contains(page, "VO2") {
		t.Error("speaks of VO2 max to somebody without Garmin")
	}
	s.run(t, "anna", `INSERT INTO garmin_account (tenant_id, key_expires_at, imported_from) VALUES ($person, now() + interval '90 days', current_date);
		INSERT INTO garmin_kind (tenant_id, kind, asked_at) VALUES ($person, 'vo2-max', now())`)
	anna.shows("/heart", "No VO2 max yet", "a ride with a power meter")
	s.run(t, "anna", `INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count)
		SELECT $person, s.id, m.id, current_date - n, v, v, v, 1 FROM source s, metric m, (VALUES ('vo2_max', 50, 48.3), ('vo2_max_cycling', 60, 52.1)) x (name, n, v)
		WHERE s.tenant_id = $person AND m.name = x.name;`)
	anna.shows("/heart", "VO2 max: the last value is from")
	if page := anna.shows("/heart?days=90", "VO2 max, cycling", "48.3", "52.1"); strings.Contains(page, "the last value is from") {
		t.Error("the value is in the period")
	}
}
