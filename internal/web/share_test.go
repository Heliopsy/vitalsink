package web

import (
	"context"
	"encoding/binary"
	"fmt"
	"html"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/insights"
	"github.com/heliopsy/vitalsink/internal/picture"
)

// A round of about 8 km at an invented place.
const roundRoute = `UPDATE session SET details = jsonb_set(details, '{curve}', (SELECT jsonb_agg(p || jsonb_build_object(
		'lat', 52 + 0.009 * sin(a), 'lon', 13 + 0.017 * cos(a)) ORDER BY (p->>'t')::int)
	FROM (SELECT p, (p->>'t')::float8 / 2700 * 6.28 AS a FROM jsonb_array_elements(details->'curve') p) x))
	WHERE tenant_id = $person AND activity = 'running'`

var shareLink = regexp.MustCompile(`href="(/share\?[^"]+)"`)

// pictureOf returns the picture behind an address of the share page.
func (b *browser) pictureOf(address, options string) answer {
	b.t.Helper()
	r := b.get(strings.Replace(address, sharePath, picturePath, 1) + options)
	if r.Status != http.StatusOK || !strings.HasPrefix(r.Body, "\x89PNG") {
		b.t.Fatalf("%s%s: %d", address, options, r.Status)
	}
	return r
}

// One test for all, because a year of data takes some seconds.
func TestShare(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", yearOfData)
	s.run(t, "anna", roundRoute)
	if err := insights.Run(t.Context(), s.App); err != nil {
		t.Fatal(err)
	}
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	var run string
	if err := s.Admin.QueryRow(t.Context(), "SELECT max(id)::text FROM session WHERE activity = 'running'").Scan(&run); err != nil {
		t.Fatal(err)
	}
	const steps = "/share?of=today&what=steps"
	workout := "/share?of=workout&id=" + run

	// spec: web-app/Share a picture
	// spec: web-app/Private pictures
	t.Run("everything that is offered", func(t *testing.T) {
		b := *anna
		b.t = t
		seen := map[string]bool{}
		for page, least := range map[string]int{"/": 5, "/?day=" + dayIn(t, "Europe/Berlin", 5).Format(time.DateOnly): 4, "/heart?days=90": 5, "/sleep": 4,
			"/activity?from=2026-01-01&to=2026-02-01": 0, "/activity": 4, "/body": 4, "/activity/" + run: 4, "/share": 4, "/compare": 0} {
			links := shareLink.FindAllStringSubmatch(b.get(page).Body, -1)
			if len(links) < least {
				t.Errorf("%s: %d things to share", page, len(links))
			}
			if page == "/compare" && len(links) > 0 {
				t.Error("a comparison names devices")
			}
			drawn := false
			for _, l := range links {
				address := html.UnescapeString(l[1])
				if seen[address] {
					continue
				}
				seen[address] = true
				body := b.get(address).Body
				if strings.Contains(body, "Demo ") || !strings.Contains(body, `alt="Picture: `) {
					t.Errorf("%s: the page names a device or shows nothing", address)
				}
				if drawn { // one of each page, because the race detector makes drawing slow
					continue
				}
				drawn = true
				p := b.pictureOf(address, "")
				for rest := p.Body[8:]; len(rest) >= 12; {
					if k := rest[4:8]; k != "IHDR" && k != "IDAT" && k != "IEND" {
						t.Errorf("%s: chunk %s", address, k)
					}
					rest = rest[12+binary.BigEndian.Uint32([]byte(rest)):]
				}
				h := p.Header
				if h.Get("Cache-Control") != "no-store" || h.Get("Cross-Origin-Resource-Policy") != "same-origin" || h.Get("Content-Security-Policy") != policy || h.Get("Content-Type") != "image/png" {
					t.Errorf("%s: headers %v", address, h)
				}
			}
		}
	})

	// spec: web-app/Share a picture
	t.Run("choices", func(t *testing.T) {
		b := *anna
		b.t = t
		plain := b.pictureOf(steps, "").Body
		for _, o := range []string{"&date=1", "&look=dark", "&shape=tall"} {
			if b.pictureOf(steps, o).Body == plain {
				t.Errorf("%s changes nothing", o)
			}
		}
		if b.pictureOf(workout, "").Body == b.pictureOf(workout, "&route=1").Body {
			t.Error("no route")
		}
		page := b.get(workout + "&shape=tall&date=1&route=1").Body
		contains(t, page, `height="1920"`, `name="date" value="1" checked`, `name="route" value="1" checked`, `value="tall" checked`, "the shape of the route")
		page = b.get(workout).Body
		if strings.Contains(page, `value="1" checked`) || strings.Contains(page, dayIn(t, "UTC", 0).Format("2006")+", ") {
			t.Error("something is ticked at first")
		}
		r := b.pictureOf(workout, "&download=1")
		if got := r.Header.Get("Content-Disposition"); got != `attachment; filename="running.png"` {
			t.Errorf("download: %s", got)
		}
		// The period on the page is the one in the picture.
		contains(t, b.get("/share?of=heart&what=resting-pulse&from=2026-11-01&to=2026-11-20&date=1").Body, "on average over 20 days", "1 November to 20 November 2026")
	})

	// spec: web-app/Private pictures
	t.Run("names", func(t *testing.T) {
		b := *anna
		b.t = t
		plain := b.pictureOf(steps, "").Body
		if b.pictureOf(steps, "&name=1").Body != plain {
			t.Error("without a nickname the tick changes the picture")
		}
		contains(t, b.get(steps+"&name=1").Body, `name="name" value="1" disabled`, `href="/settings#nickname"`)
		b.post("/settings/nickname", url.Values{"nickname": {"Nana"}})
		if b.pictureOf(steps, "").Body != plain {
			t.Error("the nickname is there without a tick")
		}
		named := b.pictureOf(steps, "&name=1").Body
		if named == plain {
			t.Error("the tick changes nothing")
		}
		contains(t, b.get(steps+"&name=1").Body, `name="name" value="1" checked`, ", Nana\"")
		b.post("/settings/nickname", url.Values{"nickname": {"Nina"}})
		if b.pictureOf(steps, "&name=1").Body == named {
			t.Error("another nickname, the same picture")
		}
		b.post("/settings/nickname", url.Values{"nickname": {"Nana"}})
		// With another user name, every byte stays the same.
		s.run(t, "anna", "UPDATE tenant SET name = 'somebody-else' WHERE id = $person")
		if b.pictureOf(steps, "").Body != plain || b.pictureOf(steps, "&name=1").Body != named {
			t.Error("the picture depends on the user name")
		}
		s.run(t, "somebody-else", "UPDATE tenant SET name = 'anna' WHERE id = $person")
		b.post("/settings/nickname", url.Values{"nickname": {"小明"}})
		contains(t, b.get(steps+"&name=1").Body, "cannot be shown", "disabled")
		if b.pictureOf(steps, "&name=1").Body != plain {
			t.Error("a name that cannot be written")
		}
	})

	// spec: web-app/Share a picture
	// spec: web-app/Own data only
	t.Run("only for the person", func(t *testing.T) {
		b := *ben
		b.t = t
		for _, path := range []string{sharePath, picturePath} {
			other, none := b.get(path+"?of=workout&id="+run), b.get(path+"?of=workout&id=999999999")
			if other.Status != http.StatusNotFound || other.Body != none.Body {
				t.Errorf("%s of somebody else: %d", path, other.Status)
			}
			if r := s.browser(t).get(path + "?of=workout&id=" + run); r.Status != http.StatusSeeOther || r.Header.Get("Location") != "/login" {
				t.Errorf("%s without a session: %d", path, r.Status)
			}
			for _, q := range []string{"?of=x", "?of=today", "?of=week", "?of=sleep-streak", "?of=record", "?of=best-day", "?of=workout", "?of=workout&id=x", "?of=heart&what=x"} {
				if r := b.get(path + q); r.Status != http.StatusNotFound {
					t.Errorf("%s%s: %d", path, q, r.Status)
				}
			}
		}
		contains(t, b.get(sharePath).Body, "Not enough data yet")
	})

	// spec: web-app/Share a picture
	t.Run("true summaries", func(t *testing.T) {
		b := *anna
		b.t = t
		var most, day float64
		var count int
		err := s.Admin.QueryRow(t.Context(), `SELECT max(x.sum) FILTER (WHERE x.day < (now() AT TIME ZONE 'Europe/Berlin')::date AND x.day >= (now() AT TIME ZONE 'Europe/Berlin')::date - 7),
				max(x.sum), count(*) FROM (SELECT DISTINCT ON (s.day) s.day, s.sum FROM summary s JOIN source o ON o.id = s.source_id JOIN metric m ON m.id = s.metric_id
				WHERE m.name = 'steps' AND s.hour_at IS NULL ORDER BY s.day, o.device = 'Demo watch' DESC) x`).Scan(&day, &most, &count)
		if err != nil {
			t.Fatal(err)
		}
		contains(t, b.get("/share?of=record").Body, number(most, 0)+" steps in one day, the most of "+fmt.Sprint(count)+" days")
		contains(t, b.get("/share?of=best-day").Body, number(day, 0)+" steps on ")
	})
}

// Nothing about the person gets into the structure that is drawn, unless it is ticked.
// spec: web-app/Private pictures
func TestTicksDecideWhatIsDrawn(t *testing.T) {
	route := [][]picture.Point{{{X: 1, Y: 1}, {X: 2, Y: 2}}}
	s := shareable{Card: picture.Card{Title: "Steps", Chart: &picture.Chart{}}, When: "28 December", Times: []picture.Mark{{Text: "1 Dec"}}, Route: route}
	bare := s.card(shareChoices{}, "Nana")
	if bare.Name != "" || bare.Date != "" || bare.Route != nil || bare.Chart.Labels != nil {
		t.Errorf("without ticks: %+v", bare)
	}
	full := s.card(shareChoices{Name: true, Date: true}, "Nana")
	if full.Name != "Nana" || full.Date != "28 December" || len(full.Chart.Labels) != 1 || s.Chart.Labels != nil {
		t.Errorf("with ticks: %+v", full)
	}
	if c := s.card(shareChoices{Route: true}, ""); len(c.Route) != 1 || c.Chart != nil {
		t.Errorf("route: %+v", c)
	}
}

// spec: web-app/Share a picture
func TestFewPicturesAtOnce(t *testing.T) {
	p := pictures{slots: make(chan struct{}, maxPictures), people: map[string]int{}}
	var ends []func()
	for range maxPictures {
		ends = append(ends, must(p.start(t.Context(), "a")))
	}
	ctx, cancel := context.WithCancel(t.Context())
	waited := make(chan error)
	for range maxPicturesOfPerson - maxPictures {
		go func() { _, err := p.start(ctx, "a"); waited <- err }()
	}
	for full := false; !full; time.Sleep(time.Millisecond) {
		p.mu.Lock()
		full = p.people["a"] == maxPicturesOfPerson
		p.mu.Unlock()
	}
	if _, err := p.start(ctx, "a"); err != errTooMany { //nolint:errorlint // never wrapped
		t.Errorf("one more: %v", err)
	}
	cancel()
	for range maxPicturesOfPerson - maxPictures {
		if err := <-waited; err == nil {
			t.Error("more than allowed at once")
		}
	}
	for _, end := range ends {
		end()
	}
	must(p.start(t.Context(), "b"))()
	if len(p.people) != 0 {
		t.Errorf("left behind: %v", p.people)
	}
}

// spec: web-app/Share a picture
func TestLongestStreak(t *testing.T) {
	nights := func(list ...float64) days {
		d := days{}
		for i, v := range list {
			if v > 0 { // 0 stands for a night without data
				d[i+1-len(list)] = figure{Value: v}
			}
		}
		return d
	}
	for _, x := range []struct {
		d        days
		first, n int
	}{
		{nights(), 0, 0},
		{nights(400, 410), 0, 0},
		{nights(430, 430, 0, 430, 420, 419), -2, 2}, // of two that are equal, the later one
		{nights(430, 430, 430, 0, 430), -4, 3},
		{nights(100, 430, 430, 430), -2, 3},
	} {
		first, n := longestStreak(x.d, -10, 420)
		if n != x.n || n > 0 && first != x.first {
			t.Errorf("%v: %d nights from %d", x.d, n, first)
		}
	}
}

// spec: web-app/Private pictures
func TestRouteHidesItsEnds(t *testing.T) {
	const meter = 1 / 111320.0
	walk := func(corners ...[2]float64) []place { // in meters, near the equator where both are equal
		var out []place
		for i := 1; i < len(corners); i++ {
			a, b := corners[i-1], corners[i]
			n := int(math.Hypot(b[0]-a[0], b[1]-a[1]) / 10)
			for k := range n {
				p := float64(k) / float64(n)
				lat, lon := (a[1]+(b[1]-a[1])*p)*meter, (a[0]+(b[0]-a[0])*p)*meter
				out = append(out, place{&lat, &lon})
			}
		}
		return out
	}
	for name, x := range map[string]struct {
		corners [][2]float64
		parts   int
	}{
		"a loop":                   {[][2]float64{{0, 0}, {2000, 0}, {2000, 2000}, {0, 2000}, {0, 0}}, 1},
		"there and back":           {[][2]float64{{0, 0}, {4000, 0}, {0, 0}}, 1},
		"home again in the middle": {[][2]float64{{0, 0}, {2500, 0}, {2500, 100}, {0, 100}, {-2500, 0}, {-2500, -100}, {0, 0}}, 2},
		"short":                    {[][2]float64{{0, 0}, {1500, 0}}, 0},
		"around the block":         {[][2]float64{{0, 0}, {200, 0}, {200, 200}, {0, 200}, {0, 0}, {200, 0}, {200, 200}, {0, 200}, {0, 0}, {200, 0}, {200, 200}, {0, 200}, {0, 0}, {200, 0}, {200, 200}, {0, 200}, {0, 0}}, 0},
	} {
		list := walk(x.corners...)
		got := hideEnds(list)
		if len(got) != x.parts {
			t.Errorf("%s: %d parts, want %d", name, len(got), x.parts)
		}
		middle := list[len(list)/2]
		home := picture.Point{X: -*middle.Lon / meter, Y: -*middle.Lat / meter}
		for _, p := range slices.Concat(got...) {
			if d := distance(p, home); d < hiddenNear-hiddenShift-20 {
				t.Errorf("%s: a point %.0f m from home", name, d)
				break
			}
		}
	}
	if hideEnds(nil) != nil {
		t.Error("a shape from nothing")
	}
}
