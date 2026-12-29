package web

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/insights"
)

func on(date string) time.Time {
	t, err := time.Parse(time.DateOnly, date)
	if err != nil {
		panic(err)
	}
	return t
}

// spec: web-app/Any period
func TestReadDates(t *testing.T) {
	t.Parallel()
	q := query{today: on("2026-06-15")}
	form := func(from, to string) map[string][]string { return map[string][]string{"from": {from}, "to": {to}} }
	for _, x := range []struct {
		form             map[string][]string
		from, to, chosen string
		says             string
	}{
		{form("2026-01-01", "2026-03-31"), "2026-01-01", "2026-03-31", "", ""},
		{form("2026-06-15", "2026-06-15"), "2026-06-15", "2026-06-15", "", ""},
		{form("2026-06-01", ""), "2026-06-01", "2026-06-15", "", ""},
		{form("", "2026-03-31"), "2026-03-02", "2026-03-31", "", ""},
		{form("2026-03-31", "2026-01-01"), "2026-01-01", "2026-03-31", "", "swapped"},
		{form("2026-06-01", "2026-07-01"), "2026-06-01", "2026-06-15", "", "ends today"},
		{form("", "9999-12-31"), "2026-05-17", "2026-06-15", "", "ends today"},
		{form("0001-01-01", "2026-06-15"), "2006-06-16", "2026-06-15", "", "20 years, so the period begins on 16 June 2006."},
		{form("2026-07-01", "2026-08-01"), "2026-05-17", "2026-06-15", usualPeriod, "not begun"},
		{form("2026-07-01", ""), "2026-05-17", "2026-06-15", usualPeriod, "not begun"},
		{form("2026-02-30", "2026-03-31"), "2026-05-17", "2026-06-15", usualPeriod, "no such date"},
		{form("x'--", "<b>"), "2026-05-17", "2026-06-15", usualPeriod, "no such date"},
		{form("0001-01-01", "0001-02-01"), "2026-05-17", "2026-06-15", usualPeriod, "before 1970"},
		{map[string][]string{"days": {"7"}, "from": {"2026-01-01"}, "to": {"2026-01-02"}}, "2026-01-01", "2026-01-02", "", ""},
		{map[string][]string{"days": {"90"}}, "2026-03-18", "2026-06-15", "days=90", ""},
		{map[string][]string{"days": {"0"}}, "2026-05-17", "2026-06-15", usualPeriod, ""},
		{map[string][]string{"days": {"all"}}, "2025-06-15", "2026-06-15", "days=all", ""},
	} {
		d := q.readDates(x.form, -365)
		if q.date(d.from) != on(x.from) || q.date(d.to) != on(x.to) || d.chosen != x.chosen {
			t.Errorf("%v: %s to %s, %q", x.form, q.date(d.from), q.date(d.to), d.chosen)
		}
		if !strings.Contains(d.correction, x.says) || (x.says == "") != (d.correction == "") {
			t.Errorf("%v says %q", x.form, d.correction)
		}
	}
}

// spec: web-app/Any period
func TestSlotsOfOwnDates(t *testing.T) {
	t.Parallel()
	for _, x := range []struct {
		from, to     string
		sunday       bool
		slots, ticks int
		unit         string
		first, last  string
	}{
		{"2026-03-05", "2026-03-05", false, 1, 1, "day", "Thu 5 Mar", "Thu 5 Mar"},
		{"2026-01-01", "2026-03-31", false, 90, 5, "day", "Thu 1 Jan", "Tue 31 Mar"},
		// 1 January was a Thursday, 30 April too.
		{"2026-01-01", "2026-04-30", false, 18, 4, "week", "1 Jan 2026 to 4 Jan 2026", "27 Apr 2026 to 30 Apr 2026"},
		{"2026-01-01", "2026-04-30", true, 18, 4, "week", "1 Jan 2026 to 3 Jan 2026", "26 Apr 2026 to 30 Apr 2026"},
		{"2026-01-05", "2026-05-10", false, 18, 5, "week", "Week of 5 Jan 2026", "Week of 4 May 2026"},
		{"2023-01-15", "2026-03-31", false, 39, 4, "month", "15 Jan 2023 to 31 Jan 2023", "March 2026"},
	} {
		q := query{today: on(x.to), past: true, show: region{Sunday: x.sunday}}
		from := int(on(x.from).Sub(q.today).Hours() / 24)
		p := period{Days: 1 - from, Own: true}
		p.slots(q, from)
		if len(p.Slots) != x.slots || p.Unit != x.unit || p.Slots[0].Label != x.first || p.Slots[len(p.Slots)-1].Label != x.last {
			t.Errorf("%s to %s: %d of a %s, %q to %q", x.from, x.to, len(p.Slots), p.Unit, p.Slots[0].Label, p.Slots[len(p.Slots)-1].Label)
		}
		if n := len(p.Ticks); n != x.ticks {
			t.Errorf("%s to %s: %d labels", x.from, x.to, n)
		}
		all := days{}
		for day := from - 3; day <= 0; day++ {
			all[day] = figure{Value: 1}
		}
		sum := 0.0
		for _, n := range p.each(all, true, func(f []figure) float64 { return float64(len(f)) }) {
			sum += n
		}
		if int(sum) != p.Days {
			t.Errorf("%s to %s: the marks hold %v days instead of %d", x.from, x.to, sum, p.Days)
		}
		if s := p.Slots[len(p.Slots)-1]; s.Today || s.Partial {
			t.Errorf("%s to %s: the last day is over", x.from, x.to)
		}
	}
}

// spec: web-app/Any period
func TestCalendarOfManyYears(t *testing.T) {
	t.Parallel()
	l := loaded{query: query{today: on("2026-03-31"), past: true}, period: period{Days: 3000}}
	c := l.calendar([]session{{Day: -2000}, {Day: -500}, {Day: 0}})
	n := 0
	for _, g := range c.Groups {
		n += len(g.Days)
	}
	if !c.Latest || n > calendarDays || c.Headline.Value != "3 days" {
		t.Errorf("%d days, headline %q", n, c.Headline.Value)
	}
	if l.calendar([]session{{Day: -500}}).Latest {
		t.Error("nothing is left out")
	}
}

// spec: web-app/Region and format
func TestSpanOfDates(t *testing.T) {
	t.Parallel()
	for _, x := range []struct{ dates, from, to, want string }{
		{"", "2026-01-01", "2026-03-31", "1 January to 31 March 2026"},
		{"", "2025-12-01", "2026-03-31", "1 December 2025 to 31 March 2026"},
		{"", "2026-01-01", "2026-01-01", "1 January 2026"},
		{"dots", "2026-01-01", "2026-03-31", "01.01.2026 to 31.03.2026"},
		{"iso", "2026-01-01", "2026-03-31", "2026-01-01 to 2026-03-31"},
	} {
		if got := (region{Dates: x.dates}).span(on(x.from), on(x.to)); got != x.want {
			t.Errorf("%q instead of %q", got, x.want)
		}
	}
}

// between is an address with the days a to b before today.
func between(t *testing.T, a, b int) string {
	t.Helper()
	return ownDates(dayIn(t, "Europe/Berlin", a), dayIn(t, "Europe/Berlin", b))
}

func (b *browser) lacks(path string, unwanted ...string) {
	b.t.Helper()
	got := text(b.get(path).Body)
	for _, w := range unwanted {
		if strings.Contains(got, w) {
			b.t.Errorf("%s says %q", path, w)
		}
	}
}

func TestPagesWithOwnDates(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", yearOfData)
	if err := insights.Run(t.Context(), s.App); err != nil {
		t.Fatal(err)
	}
	anna := s.as(t, "anna")
	past := "?" + between(t, 129, 100)
	pages := append([]string{}, healthPages[1:]...)

	// spec: web-app/Any period
	t.Run("past", func(t *testing.T) {
		b := *anna
		b.t = t
		title := region{}.span(dayIn(t, "Europe/Berlin", 129), dayIn(t, "Europe/Berlin", 100))
		for _, p := range pages {
			if body := b.shows(p+past, title, "30 days", "Later", "Earlier"); !strings.Contains(body, `data-slots="30"`) || strings.Contains(body, `class="say"`) {
				t.Errorf("%s does not show the 30 days alone", p)
			}
			b.lacks(p+past, "so far", "last 7 days", "last 24 hours", "last 12 weeks", "Last night", "today")
		}
		b.shows("/heart"+past, "Normal range", "the 30 days before")
		night := dayIn(t, "Europe/Berlin", 100)
		b.shows("/sleep"+past, "Night to "+night.Format("Monday, 2 January 2006"), "the 4 weeks up to then")
		b.shows("/activity"+past, "Training load", "in the week of", "Workouts")
	})

	// spec: web-app/Any period
	t.Run("training days", func(t *testing.T) {
		b := *anna
		b.t = t
		cells := regexp.MustCompile(`<li><a href="([^"]+)" aria-label="[^"]+"([^>]*)>`).FindAllStringSubmatch(b.get("/activity"+past).Body, -1)
		if len(cells) != 30 || cells[0][1] != dayAddress(dayIn(t, "Europe/Berlin", 129)) || cells[29][1] != dayAddress(dayIn(t, "Europe/Berlin", 100)) || cells[29][2] != "" {
			t.Errorf("%d cells: %v", len(cells), cells)
		}
	})

	// spec: web-app/Any period
	t.Run("same period on other pages", func(t *testing.T) {
		b := *anna
		b.t = t
		keep := strings.ReplaceAll(past, "&", "&amp;")
		for _, p := range append(pages, comparePath) {
			body := b.get(p + past).Body
			for _, other := range append(pages, comparePath) {
				if !strings.Contains(body, `href="`+other+keep+`"`) {
					t.Errorf("%s forgets the period for %s", p, other)
				}
			}
			if !strings.Contains(body, `href="/"`) || strings.Contains(b.get(p).Body, `href="/heart?`) {
				t.Errorf("%s: a period where none belongs", p)
			}
		}
		if body := b.get("/heart?days=90").Body; !strings.Contains(body, `href="/sleep?days=90"`) {
			t.Error("a quick choice is forgotten")
		}
		if body := b.get("/activity?" + between(t, 200, 100) + "&skip=15").Body; !strings.Contains(body, "&amp;skip=30#workouts") || !strings.Contains(body, "from=") {
			t.Error("older workouts are from another period")
		}
	})

	// spec: web-app/Any period
	t.Run("steps", func(t *testing.T) {
		b := *anna
		b.t = t
		link := func(path, rel string) string {
			m := regexp.MustCompile(`<a rel="` + rel + `" href="([^"]+)"`).FindStringSubmatch(b.get(path).Body)
			if m == nil {
				return ""
			}
			return strings.ReplaceAll(m[1], "&amp;", "&")
		}
		for _, x := range []struct{ path, rel, want string }{
			{"/heart" + past, "prev", "?" + between(t, 159, 130) + "#period"},
			{"/heart" + past, "next", "?" + between(t, 99, 70) + "#period"},
			{"/heart?" + between(t, 40, 11), "next", "?days=30#period"},
			{"/heart?" + between(t, 20, 5), "next", "?" + between(t, 15, 0) + "#period"},
			{"/heart", "prev", "?" + between(t, 59, 30) + "#period"},
			{"/heart", "next", ""},
			{"/heart?days=all", "prev", ""},
		} {
			if got := link(x.path, x.rel); got != x.want {
				t.Errorf("%s: %s leads to %q instead of %q", x.path, x.rel, got, x.want)
			}
		}
	})

	// spec: web-app/Any period
	t.Run("long", func(t *testing.T) {
		b := *anna
		b.t = t
		b.shows("/heart?days=all", "All data", "one mark stands for a week")
		b.shows("/activity?"+between(t, 1000, 0), "one mark stands for a month", "average a week", "1,001 days")
		b.lacks("/activity?"+between(t, 1000, 0), "The last two years of the period.")
	})

	// spec: web-app/Any period
	t.Run("nonsense", func(t *testing.T) {
		b := *anna
		b.t = t
		for query, want := range map[string]string{
			"?from=2026-02-30&to=2026-03-01":   "There is no such date. These are the last 30 days.",
			"?" + between(t, 100, 129):         "both were swapped",
			"?" + between(t, 10, -10):          "The period ends today",
			"?from=0001-01-01&to=2020-01-01":   "One page can show",
			"?from=%3Cb%3E&to=%27%3B--&days=7": "There is no such date.",
		} {
			for _, p := range append(pages, comparePath) {
				b.shows(p+query, want)
			}
		}
	})

	// spec: web-app/Any period
	t.Run("no data", func(t *testing.T) {
		b := *anna
		b.t = t
		first := region{}.longDate(dayIn(t, "Europe/Berlin", 400))
		for _, p := range pages {
			b.shows(p+"?from=2001-01-01&to=2001-01-31", "Nothing was measured in this period.", "is from")
			b.lacks(p+"?from=2001-01-01&to=2001-01-31", "No data here yet")
		}
		b.shows("/activity?from=2001-01-01&to=2001-01-31", "The first data for this page is from "+first+".")
	})
}

// The figures are those of the range alone: its last day in full, and the same number of days before it.
// spec: web-app/Any period
func TestAveragesOfOwnDates(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "ben", `INSERT INTO source (tenant_id, provider, device) VALUES ($person, 'generic', 'A'), ($person, 'generic', 'B');
		INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
		SELECT $person, s.id, m.id, (now() AT TIME ZONE 'Europe/Berlin')::date - n,
			CASE WHEN n < 20 THEN 99999 WHEN n = 20 THEN 9000 WHEN n < 30 THEN 4000 WHEN n < 40 THEN 3000 ELSE 77777 END + CASE s.device WHEN 'B' THEN 100 ELSE 0 END, 1
		FROM source s, metric m, generate_series(0, 60) n WHERE m.name = 'steps' AND s.tenant_id = $person`)
	ben := s.as(t, "ben")
	// (9,000 + 9 x 4,000) / 10
	ben.shows("/activity?"+between(t, 29, 20), "4,500 a day on average, 1,500 more than the 10 days before", "9,000")
	ben.shows("/compare?metric=steps&"+between(t, 29, 20), "B measures 100 more steps a day than A.", "4,600", "10 of 10")
	for _, path := range []string{"/activity?", "/compare?"} {
		ben.lacks(path+between(t, 29, 20), "99,999", "77,777")
	}
	if r := s.browser(t).get("/heart?" + between(t, 29, 20)); r.Status != http.StatusSeeOther {
		t.Errorf("not signed in: %d", r.Status)
	}
	if body := ben.get("/compare?metric=steps&" + between(t, 29, 20)).Body; !strings.Contains(body, fmt.Sprintf(`<input type="hidden" name="metric" value="%s">`, "steps")) {
		t.Error("own dates forget the metric")
	}
}

// spec: web-app/Step of the charts
func TestStepOfTheCharts(t *testing.T) {
	t.Parallel()
	for _, x := range []struct {
		days      int
		by, unit  string
		slots     int
		offered   string
		keep      string
		mostTicks int
	}{
		{30, "", "day", 30, "day week", "", 5},
		{30, "week", "week", 5, "day week", "by=week", 6},
		{30, "month", "day", 30, "day week", "by=month", 5},
		{365, "", "week", 53, "day week month", "days=365", 7},
		{365, "day", "day", 365, "day week month", "days=365&by=day", 7},
		{365, "month", "month", 13, "day week month", "days=365&by=month", 7},
		{2700, "day", "month", 90, "week month", "days=2700&by=day", 9},
		{2700, "week", "week", 387, "week month", "days=2700&by=week", 9},
		{1, "week", "day", 1, "", "days=1&by=week", 1},
	} {
		q := query{today: on("2026-06-17")}
		p := period{Days: x.days, By: x.by, chosen: quickAddress(x.days)}
		p.slots(q, 1-x.days)
		if len(p.Slots) != x.slots || p.Unit != x.unit || strings.Join(p.steps(), " ") != x.offered || p.Keep() != x.keep {
			t.Errorf("%d by %q: %d of a %s, offered %v, keeps %q", x.days, x.by, len(p.Slots), p.Unit, p.steps(), p.Keep())
		}
		if n := len(p.Ticks); n > x.mostTicks || n == 0 {
			t.Errorf("%d by %q: %d labels", x.days, x.by, n)
		}
	}
}
