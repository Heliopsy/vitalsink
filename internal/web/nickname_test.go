package web

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/heliopsy/vitalsink/internal/config"
)

// spec: web-app/Nickname
func TestNickname(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	if err := SetAdmin(t.Context(), s.Admin, "ben", true); err != nil {
		t.Fatal(err)
	}
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	save := func(b *browser, name string) answer {
		return b.post("/settings/nickname", url.Values{"nickname": {name}})
	}
	head := func(b *browser) string {
		_, body, _ := strings.Cut(b.get("/").Body, "<header")
		body, _, _ = strings.Cut(body, "</header>")
		return body
	}
	for name, letter := range map[string]string{
		"  Ани  Б. ": "А", "سارة": "س", "👩‍💻 Coder": "👩‍💻", "🇧🇬x": "🇧🇬", "é1": "é", "<b>&": "<",
	} {
		if r := save(anna, name); r.Header.Get("Location") != "/settings?done=nickname" {
			t.Fatalf("%q: %d", name, r.Status)
		}
		want := html.EscapeString(strings.Join(strings.Fields(name), " "))
		contains(t, head(anna), `<bdi class="who">`+want+"</bdi>", `aria-hidden="true">`+html.EscapeString(letter)+"</span>")
		if strings.Contains(head(anna), "anna") {
			t.Errorf("%q: the header shows the user name", name)
		}
	}
	save(anna, "Кой")
	for name, reason := range map[string]string{
		"a\u202eb": "direction", "a\u2066b": "direction", "a\nb": "invisible", "a\x00b": "invisible", "a\u200bb": "invisible", "\u3164": "invisible",
		"\u200d": "show nothing", "\xff": "cannot be stored", strings.Repeat("я", 41): "up to 40", "a" + strings.Repeat("\u0323", 6): "too many accents",
	} {
		if r := save(anna, name); r.Status != http.StatusUnprocessableEntity || !strings.Contains(r.Body, reason) {
			t.Errorf("%q: %d, without %q", name, r.Status, reason)
		}
	}
	contains(t, head(anna), "Кой")
	if r := save(anna, strings.Repeat("я", 40)); r.Status != http.StatusSeeOther {
		t.Errorf("40 characters: %d", r.Status)
	}

	// Nobody can pose as somebody else, or change another nickname.
	save(anna, "ben")
	contains(t, head(ben), ">ben<")
	contains(t, ben.get("/people").Body, "<strong>anna</strong>", "<strong>ben</strong>")
	if r := s.browser(t).post("/login", url.Values{"name": {"ben"}, "password": {s.passwords["anna"]}}); r.Status != http.StatusUnauthorized {
		t.Errorf("sign-in with a nickname: %d", r.Status)
	}
	save(anna, "Nana")
	if r := s.browser(t).post("/login", url.Values{"name": {"Nana"}, "password": {s.passwords["anna"]}}); r.Status != http.StatusUnauthorized {
		t.Errorf("sign-in with a nickname: %d", r.Status)
	}
	s.as(t, "anna")
	contains(t, anna.get("/settings").Body, `name="nickname" value="Nana"`)
	if r := anna.send(http.MethodPost, "/settings/nickname", url.Values{"nickname": {"x"}}, http.Header{"Sec-Fetch-Site": {"cross-site"}}); r.Status != http.StatusForbidden {
		t.Errorf("a form of another site: %d", r.Status)
	}

	save(anna, " \u00a0 ")
	contains(t, head(anna), ">anna<", ">a</span>")
	contains(t, anna.get("/settings").Body, `name="nickname" value=""`)
}
