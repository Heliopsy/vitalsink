package web

import (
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
)

func dayIn(t *testing.T, zone string, ago int) time.Time {
	t.Helper()
	l, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	return time.Now().In(l).AddDate(0, 0, -ago)
}

// One test for all, because a year of data takes some seconds.
func TestDaysOfAYear(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", yearOfData)
	if err := insights.Run(t.Context(), s.App); err != nil {
		t.Fatal(err)
	}
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	at := func(ago int) string { return dayAddress(dayIn(t, "Europe/Berlin", ago)) }

	// spec: web-app/Any day
	t.Run("look back", func(t *testing.T) {
		b := *anna
		b.t = t
		body := b.shows(at(2), dayIn(t, "Europe/Berlin", 2).Format("Monday, 2 January"), "less than usual that night", "320", "Below your normal range",
			"Unusual on this day", "Steps lower than usual")
		for _, later := range []string{"Today so far", "Last night", "last night", "Nothing new from", "Values that move together", "over the last 12 weeks"} {
			if strings.Contains(text(body), later) {
				t.Errorf("%q belongs to today", later)
			}
		}
		for _, link := range []string{`rel="prev" href="` + at(3), `rel="next" href="` + at(1)} {
			if !strings.Contains(body, link) {
				t.Errorf("no link %s", link)
			}
		}
		if body := b.shows(at(1)); !strings.Contains(body, `rel="next" href="/"`) {
			t.Error("the day after yesterday is today")
		}
		if body := b.shows("/"); !strings.Contains(body, `rel="prev" href="`+at(1)) || strings.Contains(body, `rel="next"`) {
			t.Error("today leads to yesterday and not to tomorrow")
		}
		// The unusual day was two days ago. The day before knows nothing of it.
		if got := text(b.shows(at(3))); strings.Contains(got, "Steps lower than usual") || strings.Contains(got, dayIn(t, "Europe/Berlin", 2).Format("Mon 2 Jan")+" 5 h") {
			t.Error("a day shows what came after it")
		}
		// The watch was off: no night of another day, but the steps of the phone.
		if got := text(b.shows(at(12))); strings.Contains(got, "Night to") {
			t.Error("the night of another day is shown")
		}
		b.shows(at(500), "Nothing was recorded up to this day")
	})

	// Deleting everything after a day must not change its page: nothing on it came later.
	// spec: web-app/Any day
	t.Run("nothing later", func(t *testing.T) {
		b := *anna
		b.t = t
		before := b.get(at(100)).Body
		cut := `'` + dayIn(t, "Europe/Berlin", 100).Format(time.DateOnly) + `'`
		s.run(t, "anna", `BEGIN; CREATE TABLE s_copy AS SELECT tenant_id, source_id, metric_id, day, hour_at, min, max, sum, count FROM summary;
			CREATE TABLE i_copy AS SELECT * FROM insight;
			DELETE FROM summary WHERE day > `+cut+`; DELETE FROM insight WHERE day > `+cut+`; COMMIT`)
		after := b.get(at(100)).Body
		s.run(t, "anna", `INSERT INTO summary (tenant_id, source_id, metric_id, day, hour_at, min, max, sum, count) SELECT * FROM s_copy WHERE day > `+cut+`;
			INSERT INTO insight SELECT * FROM i_copy WHERE day > `+cut+`; DROP TABLE s_copy, i_copy`)
		if before != after || !strings.Contains(before, "class=\"value\"") {
			t.Error("the page of an earlier day depends on later data")
		}
	})

	// spec: web-app/Any day
	t.Run("impossible day", func(t *testing.T) {
		b := *anna
		b.t = t
		for _, day := range []string{at(0), at(-1), at(-400), "/?day=9999-12-31", "/?day=2026-02-30", "/?day=yesterday", "/?day=", "/?day=0001-01-01",
			"/?day=1969-12-31", "/?day=2026-1-1", "/?day=" + url.QueryEscape("2026-01-01'; --"), "/?day=%00", "/?day=-1"} {
			body := b.shows(day, "Today", "Today so far")
			if strings.Contains(body, `rel="next"`) {
				t.Errorf("%s is not today", day)
			}
		}
	})

	// spec: web-app/The week at a glance
	t.Run("week", func(t *testing.T) {
		b := *anna
		b.t = t
		body := text(b.shows("/", "The week at a glance", "7 of 7 days", "5 of 7 days"))
		if strings.Contains(body, "Not compared") {
			t.Error("both weeks have enough days")
		}
	})

	// spec: web-app/Values that move together
	t.Run("links", func(t *testing.T) {
		b := *anna
		b.t = t
		body := text(b.shows("/", "When you sleep longer, your heart rate variability is often higher.", "A link is not a cause"))
		if !regexp.MustCompile(`A (weak|moderate|strong) pattern over 1[67]\d days`).MatchString(body) {
			t.Error("no number of days")
		}
	})

	// spec: web-app/Today and details
	t.Run("calendar", func(t *testing.T) {
		b := *anna
		b.t = t
		cell := regexp.MustCompile(`<li><a href="([^"]+)" aria-label="([^"]+)"`)
		for days, n := range map[string]int{"7": 7, "30": 30, "90": 90, "365": 365} {
			cells := cell.FindAllStringSubmatch(b.get("/activity?days="+days).Body, -1)
			if len(cells) != n {
				t.Errorf("%s days: %d cells", days, len(cells))
				continue
			}
			if last, first := cells[n-1], cells[0]; last[1] != "/" || first[1] != at(n-1) {
				t.Errorf("%s days: from %s to %s", days, first[1], last[1])
			}
		}
		body := b.get("/activity?days=365").Body
		for _, size := range []string{"long", "middle", "rest"} {
			if !strings.Contains(body, "day-mark "+size+`"></i></a>`) {
				t.Errorf("no day of the kind %q", size)
			}
		}
		// Every day says in words what its mark shows, and leads to its training.
		for _, c := range cell.FindAllStringSubmatch(body, -1) {
			if strings.Contains(c[2], "of training") {
				b.shows(strings.ReplaceAll(c[1], "&amp;", "&"), "Training on this day", "Average pulse")
				break
			}
		}
	})

	// spec: web-app/Own data only
	t.Run("another person", func(t *testing.T) {
		b := *ben
		b.t = t
		for _, p := range []string{at(2), at(100), "/activity?days=365"} {
			body := b.get(p).Body
			body = regexp.MustCompile(`\?v=[0-9a-f]+`).ReplaceAllString(body, "") // the hash of a file can have any digits
			for _, theirs := range []string{"Demo", "class=\"value\"", "day-mark", "pattern over", "320", "rel=\"prev\""} {
				if strings.Contains(body, theirs) {
					t.Errorf("%s shows %q", p, theirs)
				}
			}
		}
		b.shows(at(2), "Nothing was recorded up to this day")
	})

	// spec: insights/Selectable insights
	t.Run("links turned off", func(t *testing.T) {
		if err := insights.Turn(t.Context(), s.Admin, "anna", "links", false); err != nil {
			t.Fatal(err)
		}
		b := *anna
		b.t = t
		if strings.Contains(b.get("/").Body, "Values that move together") {
			t.Error("a page shows an insight that is off")
		}
	})
}

// The day is the one of the person, not of the server.
// spec: web-app/Any day
func TestDaysInOtherTimeZones(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	ben := s.as(t, "ben")
	// These two are 25 hours apart, so they never have the same date.
	for _, zone := range []string{"Pacific/Kiritimati", "Pacific/Pago_Pago"} {
		s.run(t, "ben", `DELETE FROM source WHERE tenant_id = $person; UPDATE tenant SET time_zone = '`+zone+`' WHERE name = 'ben';
			INSERT INTO source (tenant_id, provider, device) VALUES ($person, 'generic', 'Band');
			INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
			SELECT $person, s.id, m.id, (now() AT TIME ZONE '`+zone+`')::date - n, 5000 + n, 1 FROM source s, metric m, generate_series(0, 1) n
			WHERE m.name = 'steps' AND s.device = 'Band';
			INSERT INTO session (tenant_id, source_id, kind, activity, start_at, end_at, record_id, record_version)
			SELECT $person, s.id, 'workout', 'late_run', x.at, x.at + interval '20 minutes', 'w', now() FROM source s,
				(SELECT ((now() AT TIME ZONE '`+zone+`')::date - interval '10 minutes') AT TIME ZONE '`+zone+`' AS at) x WHERE s.device = 'Band'`)
		today, yesterday := dayIn(t, zone, 0), dayIn(t, zone, 1)
		ben.shows("/", today.Format("Monday, 2 January"), "5,000", "Today so far")
		ben.shows(dayAddress(today), "Today so far")
		// The workout began ten minutes before midnight and belongs to that day.
		ben.shows(dayAddress(yesterday), "5,001", "Late run", "23:50", "Training on this day")
		if strings.Contains(ben.get("/").Body, "Late run") {
			t.Errorf("%s: the workout of yesterday is on today", zone)
		}
		if body := ben.get("/activity?days=7").Body; !strings.Contains(body, `<a href="`+dayAddress(yesterday)+`" aria-label="`+
			yesterday.Format("Monday, 2 January 2006")+`: 20 min of training"`) {
			t.Errorf("%s: the calendar has the workout on another day", zone)
		}
	}
}

// spec: web-app/The week at a glance
func TestWeekWithFewDays(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	ben := s.as(t, "ben")
	s.run(t, "ben", `INSERT INTO source (tenant_id, provider, device) VALUES ($person, 'generic', 'Band');
		INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
		SELECT $person, s.id, m.id, (now() AT TIME ZONE 'Europe/Berlin')::date - n, 5000, 1 FROM source s, metric m, generate_series(1, 10) n WHERE m.name = 'steps'`)
	body := text(ben.shows("/", "7 of 7 days", "3 of 7 days", "Not compared", "needs 4 days with data in both weeks"))
	if strings.Contains(body, "About the same") {
		t.Error("a week with 3 days is compared")
	}
	// spec: web-app/Values that move together
	ben.shows("/", "Values that move together", "Not known yet")
	if strings.Contains(body, "You ") {
		t.Error("a sentence from too little data")
	}
	s.run(t, "ben", `INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
		SELECT $person, s.id, m.id, (now() AT TIME ZONE 'Europe/Berlin')::date - 11, 5000, 1 FROM source s, metric m WHERE m.name = 'steps'`)
	ben.shows("/", "4 of 7 days", "About the same")
}

// The stored insight of the app role, not only the page.
// spec: web-app/Own data only
func TestLinksOfAnotherPerson(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", `INSERT INTO insight (tenant_id, name, subject, day, formula_version, result) VALUES ($person, 'links', 'sleep_duration/hrv_rmssd',
		(now() AT TIME ZONE 'Europe/Berlin')::date - 1, 1, '{"first": "sleep_duration", "second": "hrv_rmssd", "days_later": 0, "days": 170, "link": true, "rho": 0.4}')`)
	for name, want := range map[string]int{"anna": 1, "ben": 0} {
		err := db.InTenant(t.Context(), s.App, tenantID(t, s, name), func(tx pgx.Tx) error {
			l, err := newQuery(t.Context(), tx, visitor{TimeZone: "Europe/Berlin"}).links()
			if err == nil && len(l.Found) != want {
				t.Errorf("%s: %d links", name, len(l.Found))
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if r := s.browser(t).get("/?day=2026-12-20"); r.Status != http.StatusSeeOther {
		t.Errorf("without a session: %d", r.Status)
	}
}
