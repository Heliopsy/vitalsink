package web

import (
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/heliopsy/vitalsink/internal/config"
)

var shownText = regexp.MustCompile(`</svg>(?:<span>)?([^<]+)`)

// parts returns what is in the bar and in the menu of a page.
func parts(body string) (bar, menu string) {
	_, rest, _ := strings.Cut(body, `<nav class="tabs"`)
	first, rest, _ := strings.Cut(rest, "</nav>")
	_, rest, _ = strings.Cut(rest, `<nav aria-label="Manage"`)
	second, _, _ := strings.Cut(rest, "</nav>")
	names := func(s string) string {
		var out []string
		for _, m := range shownText.FindAllStringSubmatch(s, -1) {
			out = append(out, m[1])
		}
		return strings.Join(out, ",")
	}
	return names(first), names(second)
}

// spec: web-app/Pages in the bar
func TestOwnBar(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	const usual, others = "Today,Heart,Sleep,Activity,Body", "Your week,All time,Map,Goals,Notes,Compare,Devices,Settings,Choose the bar,Install as an app,About"
	is := func(b *browser, path, bar, menu string) {
		t.Helper()
		if gotBar, gotMenu := parts(b.get(path).Body); gotBar != bar || gotMenu != menu {
			t.Errorf("%s: bar %s, menu %s", path, gotBar, gotMenu)
		}
	}
	save := func(pages ...string) answer { return anna.post("/settings/bar", url.Values{"page": pages}) }
	is(anna, "/", usual, others)

	if r := save("goals", "today", "", "goals", "map"); r.Header.Get("Location") != "/settings?done=bar#bar" {
		t.Fatalf("save: %d", r.Status)
	}
	const rest = "Heart,Sleep,Activity,Body,Your week,All time,Notes,Compare,Devices,Settings,Choose the bar,Install as an app,About"
	is(anna, "/goals", "Goals,Today,Map", rest)
	contains(t, anna.get("/settings?done=bar").Body, "Your bar is saved.", `<option value="map" selected>`)
	// Other settings leave it alone, and so do other people.
	anna.post("/settings/region", chosen("units=us"))
	anna.post("/settings/theme", url.Values{"theme": {"dark"}})
	is(anna, "/", "Goals,Today,Map", rest)
	is(ben, "/", usual, others)

	for _, pages := range [][]string{{}, {"", ""}, {"people"}, {"<b>"}, {"today", "heart", "sleep", "activity", "body", "map"}} {
		if r := save(pages...); r.Status != http.StatusUnprocessableEntity {
			t.Errorf("%v: %d", pages, r.Status)
		}
	}
	is(anna, "/", "Goals,Today,Map", rest)

	anna.post("/settings/bar", url.Values{"page": {"map"}, "usual": {"1"}})
	is(anna, "/", usual, others)
}

// spec: web-app/Pages in the bar
func TestEveryPageIsInTheBarOrTheMenu(t *testing.T) {
	t.Parallel()
	for _, v := range []visitor{{}, {Admin: true}, {bar: []string{"people", "gone"}}, {bar: []string{"people", "notes"}}, {Admin: true, bar: []string{"people", "gone"}}} {
		var got, want []string
		for _, l := range append(v.Bar(""), v.More("")...) {
			got = append(got, l.Page)
		}
		for _, l := range v.links("") {
			want = append(want, l.Page)
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) || len(v.Bar("")) == 0 {
			t.Errorf("%+v: %v", v, got)
		}
	}
	if bar := (visitor{bar: []string{"sleep"}}).Bar("days=90"); bar[0].Address != "/sleep?days=90" {
		t.Errorf("the period is lost: %s", bar[0].Address)
	}
}
