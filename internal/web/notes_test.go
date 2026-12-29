package web

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/heliopsy/vitalsink/internal/config"
)

var noteEdit = regexp.MustCompile(`/notes\?edit=(\d+)`)

// spec: web-app/Notes on days
func TestNotesOnDays(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", `INSERT INTO source (tenant_id, provider, device) VALUES ($person, 'test', 'Watch A'), ($person, 'test', 'Watch B');
		INSERT INTO summary (tenant_id, source_id, metric_id, day, count, sum, min, max)
		SELECT $person, o.id, m.id, current_date - n, 1, 5000 + n, 5000, 5000 FROM source o, metric m, generate_series(1, 60) n WHERE m.name = 'steps' AND o.tenant_id = $person`)
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	day := func(ago int) string { return time.Now().In(zone).AddDate(0, 0, -ago).Format(time.DateOnly) }
	save := func(b *browser, id, from, to, words string) answer {
		return b.post("/notes", url.Values{"id": {id}, "from": {from}, "to": {to}, "text": {words}})
	}

	anna.shows("/notes", "No notes yet")
	contains(t, anna.get("/?day="+day(5)).Body, `href="/notes?day=`+day(5)+`"`)
	contains(t, anna.get("/notes?day="+day(5)).Body, `name="from" value="`+day(5)+`"`)
	const sick = `<b>ill</b> "&`
	if r := save(anna, "", day(6), day(4), "  "+sick+" "); r.Header.Get("Location") != "/notes?done=saved" {
		t.Fatalf("save: %d %s", r.Status, r.Body)
	}
	save(anna, "", day(5), "", "travel")
	save(anna, "", day(-3), "", "holiday")

	body := anna.get("/notes?done=saved").Body
	contains(t, body, "The note is saved.", "&lt;b&gt;ill&lt;/b&gt;", `href="/?day=`+day(6)+`"`)
	if strings.Contains(body, "<b>ill") || strings.Contains(body, `href="/?day=`+day(-3)) {
		t.Error("a note is not escaped, or a day to come has a link")
	}
	ids := noteEdit.FindAllStringSubmatch(body, -1)
	if len(ids) != 3 {
		t.Fatalf("%d notes", len(ids))
	}
	id := ids[2][1] // the oldest is last

	contains(t, anna.get("/?day="+day(5)).Body, "Note: <bdi>&lt;b&gt;ill&lt;/b&gt; &#34;&amp;</bdi>", "Note: <bdi>travel</bdi>")
	if strings.Contains(anna.get("/?day="+day(3)).Body, "Note: ") {
		t.Error("a day after the note has it")
	}
	// One mark for days 6 and 4 each, and one for the day with both.
	for _, page := range []string{"/activity", "/compare"} {
		body := anna.shows(page, "Your note")
		contains(t, body, "Note: <bdi>&lt;b&gt;ill&lt;/b&gt; &#34;&amp;; travel</bdi>")
		chart, _, _ := strings.Cut(body, "</section>")
		if n := strings.Count(chart, `<rect class="noted"`); n != 3 {
			t.Errorf("%s: %d marks", page, n)
		}
	}
	contains(t, anna.get("/activity?days=365").Body, "Note: <bdi>&lt;b&gt;ill")
	if strings.Contains(anna.get("/activity?from="+day(40)+"&to="+day(20)).Body, `class="noted"`) {
		t.Error("a period without notes has a mark")
	}

	// Nobody else can see, change or remove it.
	for _, page := range []string{"/notes?edit=" + id, "/notes", "/?day=" + day(5)} {
		if strings.Contains(ben.get(page).Body, "ill&lt;") {
			t.Errorf("ben sees the note on %s", page)
		}
	}
	if r := save(ben, id, day(1), "", "mine"); r.Status != http.StatusUnprocessableEntity {
		t.Errorf("ben changes it: %d", r.Status)
	}
	ben.post("/notes/remove", url.Values{"id": {id}})
	contains(t, anna.get("/notes?edit="+id).Body, `value="&lt;b&gt;ill&lt;/b&gt; &#34;&amp;"`, `name="to" value="`+day(4)+`"`, "Change this note")

	for _, x := range []struct{ from, to, words, reason string }{
		{day(1), "", "", "few words"},
		{day(1), "", strings.Repeat("я", maxNote+1), "up to 80"},
		{day(1), "", "a\u202eb", "direction"},
		{day(1), "", "a\nb", "line breaks"},
		{"x", "", "a", "Choose the day"},
		{day(1), day(2), "a", "before the first"},
		{day(1), "9999-01-01", "a", "one year from now"},
		{"1900-01-01", "", "a", "1970"},
	} {
		if r := save(anna, "", x.from, x.to, x.words); r.Status != http.StatusUnprocessableEntity || !strings.Contains(r.Body, x.reason) {
			t.Errorf("%+v: %d", x, r.Status)
		}
	}
	contains(t, save(anna, "", "x", "", "typed").Body, `value="typed"`)
	if r := save(anna, "", day(1), "", strings.Repeat("я", maxNote)); r.Status != http.StatusSeeOther {
		t.Errorf("80 characters: %d", r.Status)
	}

	save(anna, id, day(50), "", "other scale")
	if body := anna.shows("/notes", "other scale"); strings.Contains(body, "ill&lt;") {
		t.Error("the old text is still there")
	}
	if r := anna.post("/notes/remove", url.Values{"id": {id}}); r.Header.Get("Location") != "/notes?done=removed" {
		t.Errorf("remove: %d", r.Status)
	}
	if strings.Contains(anna.get("/notes").Body, "other scale") {
		t.Error("the note is still there")
	}
	contains(t, save(anna, id, day(1), "", "late").Body, "does not exist any more", `value="late"`)
}

// spec: web-app/Notes on days
func TestPicturesHaveNoNotes(t *testing.T) {
	p := plot{Title: "Steps", Hue: "activity", Kind: "bars", Series: []series{{"Steps", "s1", []float64{1, 2}}}, Format: metrics["steps"].format, Axis: metrics["steps"].axis,
		Slots: []slot{{Label: "Mon 1 Jan", Note: "secret"}, {Label: "Tue 2 Jan"}}}
	c := p.draw()
	if len(c.Noted) != 1 || c.Rows[1].Note != "secret" {
		t.Fatalf("no note in the chart: %+v", c)
	}
	a := &app{}
	s := a.shareChart(c)
	if got := fmt.Sprintf("%+v %+v", *s, *s.Chart); strings.Contains(got, "secret") || strings.Contains(got, "Your note") {
		t.Errorf("a picture has the note: %s", got)
	}
}
