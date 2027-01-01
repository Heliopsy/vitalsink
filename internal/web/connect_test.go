package web

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/adapters"
	"github.com/heliopsy/vitalsink/internal/adapters/garmin"
	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/imports"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

var everyWay = config.Config{Adapters: []string{"generic", "healthlog-sync", "health-bridge"}, GarminSecret: strings.Repeat("ab", 32)}

var shownBlock = regexp.MustCompile(`(?s)<pre[^>]*>(.*?)</pre>`)

// blocks returns the commands of a page as somebody would copy them.
func blocks(body string) []string {
	var all []string
	for _, m := range shownBlock.FindAllStringSubmatch(body, -1) {
		all = append(all, html.UnescapeString(m[1]))
	}
	return all
}

// spec: web-app/Steps for every client
func TestAndroidAppFromTwoPlaces(t *testing.T) {
	t.Parallel()
	s := newSite(t, everyWay)
	page := s.browser(t).send(http.MethodGet, "/devices/connect/samsung", nil, s.overHTTPS(t, "anna")()).Body
	contains(t, page, "<h4>The official app</h4>", "<h4>Your own build</h4>", "docs/android.md",
		`href="https://github.com/MBombeck/healthlog-android-sync/releases/latest/download/healthlog-sync.apk"`)
}

// spec: web-app/Steps for every client
func TestEveryWayHasAPage(t *testing.T) {
	t.Parallel()
	s := newSite(t, everyWay)
	b, secured := s.browser(t), s.overHTTPS(t, "anna")()
	choice := b.send(http.MethodGet, "/devices/connect", nil, secured).Body
	for _, th := range things {
		contains(t, choice, `href="/devices/connect/`+th.Slug+`"`)
		question := b.send(http.MethodGet, "/devices/connect/"+th.Slug, nil, secured)
		for _, w := range th.Ways {
			path := "/devices/connect/" + target{th, w}.Path()
			if len(th.Ways) > 1 {
				contains(t, question.Body, `href="`+path+`"`, th.Ask)
			}
			r := b.send(http.MethodGet, path, nil, secured)
			if r.Status != http.StatusOK {
				t.Errorf("%s: %d", path, r.Status)
				continue
			}
			contains(t, r.Body, "What you need", "Step by step", "Look whether it arrives", "What does not arrive", "If nothing arrives", w.Client.App)
			for _, s := range slices.Concat(w.Source, w.Client.Install, w.Client.After, w.After) {
				contains(t, r.Body, "<h3>"+strings.ReplaceAll(s.Title, "'", "&#39;")+"</h3>")
			}
			if strings.Contains(r.Body, "This way is turned off") || strings.Contains(r.Body, "only over HTTPS") {
				t.Errorf("%s: says that it is not possible", path)
			}
			action := `action="/devices"`
			if w.Client.Adapter == garmin.Name {
				action = `action="/devices/garmin"`
			}
			contains(t, r.Body, action)
			if c, ok := findWay(target{th, w}.Path()); !ok || c.Way.Client != w.Client {
				t.Errorf("%s: a form cannot name it", path)
			}
		}
	}
	for _, path := range []string{"/devices/connect/oura", "/devices/connect/garmin/windows", "/devices/connect/iphone/android"} {
		if r := b.send(http.MethodGet, path, nil, secured); r.Status != http.StatusNotFound {
			t.Errorf("%s: %d", path, r.Status)
		}
	}
}

// spec: web-app/Steps for every client
func TestHomeAssistant(t *testing.T) {
	t.Parallel()
	s := newSite(t, everyWay)
	anna, secured := s.as(t, "anna"), s.overHTTPS(t, "anna")
	page := s.browser(t).send(http.MethodGet, "/devices/connect/home-assistant", nil, secured()).Body
	contains(t, page, "Add from link", integration, "Add a machine for workouts", `value="Home Assistant"`)
	contains(t, anna.get("/devices/connect/home-assistant").Body, "Only for Home Assistant on this very computer")

	r := anna.follow(anna.post("/devices", url.Values{"adapter": {"generic"}, "way": {"home-assistant"}, "label": {"Home"}}), codePage, nil)
	contains(t, r.Body, "Type this code into Home Assistant.", "Server address:", "Add integration", "Send older data")
	if strings.Contains(r.Body, "Run this and type the code") {
		t.Error("nobody has to run a script")
	}
	if got := kindTitle(generic); got != "Script or tool" {
		t.Errorf("other devices of the adapter are called %q", got)
	}
}

// spec: web-app/Steps for every client
func TestStepsPromiseOnlyWhatExists(t *testing.T) {
	seen := map[string]bool{}
	for _, th := range things {
		for _, w := range th.Ways {
			name := w.Client.Adapter
			seen[name] = true
			if _, ok := adapters.Parsers[name]; !ok {
				t.Errorf("%s/%s: there is no adapter %q", th.Slug, w.Slug, name)
			}
			if name != garmin.Name && !slices.Contains(identity.Adapters, name) {
				t.Errorf("%s/%s: %q has no pairing code", th.Slug, w.Slug, name)
			}
		}
	}
	for name := range adapters.Parsers {
		if !seen[name] && imports.Title(name) == "" {
			t.Errorf("no steps for the adapter %q", name)
		}
	}
}

// spec: web-app/Steps for every client
func TestWaysThatAreTurnedOff(t *testing.T) {
	t.Parallel()
	b := newSite(t, config.Config{Adapters: []string{"generic"}}).as(t, "anna")
	for path, change := range map[string]string{
		"garmin/key":     "secrets/garmin_secret",
		"garmin/android": "VITALSINK_ADAPTERS=generic,healthlog-sync",
		"iphone":         "VITALSINK_ADAPTERS=generic,health-bridge",
	} {
		r := b.get("/devices/connect/" + path)
		contains(t, r.Body, "This way is turned off", change)
		if r.Status != http.StatusOK || strings.Contains(r.Body, "<button>Get a code") || strings.Contains(r.Body, "<button>Check and save") {
			t.Errorf("%s: %d, or it has a form", path, r.Status)
		}
	}
	r := b.get("/devices/connect/script/linux").Body
	contains(t, r, "Only for a script on this very computer", "<button>Get a code")
	if strings.Contains(r, "This way is turned off") {
		t.Error("scripts are turned on")
	}
}

// spec: web-app/Steps for every client
func TestCommandsNameThisServer(t *testing.T) {
	t.Parallel()
	s := newSite(t, everyWay)
	b, secured := s.browser(t), s.overHTTPS(t, "anna")()
	for _, system := range []string{"linux", "macos", "windows"} {
		all := strings.Join(blocks(b.send(http.MethodGet, "/devices/connect/script/"+system, nil, secured).Body), "\n")
		contains(t, all, "'https://health.example.org'")
		if strings.Contains(all, exampleAddress) || codePattern.MatchString(all) {
			t.Errorf("%s: a wrong address, or a code", system)
		}
	}
	// The host comes from a header and must not add a command.
	for _, host := range []string{"x';id;'", "$(id)", "a b"} {
		h := secured.Clone()
		h.Set("X-Forwarded-Host", host)
		if all := strings.Join(blocks(b.send(http.MethodGet, "/devices/connect/script/linux", nil, h).Body), "\n"); strings.Contains(all, host) || !strings.Contains(all, exampleAddress) {
			t.Errorf("%q got into a command", host)
		}
	}
}

// spec: web-app/Steps for every client
func TestShellCommandsWork(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is missing")
	}
	const token = "synthetic-token"
	var uploads [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("%s: %v", r.URL.Path, err)
		}
		switch {
		case r.URL.Path == "/v1/generic/pair" && strings.Contains(string(body), "AAAAA-BBBBB-CCCCC"):
			_, _ = fmt.Fprintf(w, `{"token":%q}`, token)
		case r.URL.Path == "/v1/generic/upload" && r.Header.Get("Authorization") == "Bearer "+token:
			uploads = append(uploads, body)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	scripts, err := loadCommands()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	a := &app{scripts: scripts}
	run := func(file, input string) string {
		t.Helper()
		text := a.commands([]command{{File: file}}, srv.URL)[0].Text
		c := exec.CommandContext(t.Context(), "sh", "-c", text) //nolint:gosec // our own commands
		c.Env = append(os.Environ(), "HOME="+home)
		c.Stdin = strings.NewReader(input)
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", file, err, out)
		}
		return string(out)
	}
	out := run("unix-save.sh", "") + run("unix-pair.sh", "AAAAA-BBBBB-CCCCC\n") + run("unix-first.sh", "")
	if strings.Contains(out, token) {
		t.Error("the token is printed")
	}
	info, err := os.Stat(filepath.Join(home, ".config/vitalsink/header"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the token can be read by others: %v %v", info, err)
	}
	if len(uploads) != 1 {
		t.Fatalf("%d uploads, want 1", len(uploads))
	}
	b, err := adapters.Parsers["generic"].Parse(ingest.Message{Kind: "upload", Body: uploads[0], ReceivedAt: time.Now()})
	if err != nil {
		t.Fatalf("%v\n%s", err, uploads[0])
	}
	if len(b.Readings) != 1 || b.Readings[0].Metric != "weight" {
		t.Errorf("got %+v", b)
	}
}

// spec: web-app/Steps for every client
// spec: web-app/Own data only
func TestFirstData(t *testing.T) {
	t.Parallel()
	s := newSite(t, everyWay)
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	id := tenantID(t, s, "anna")
	since := fmt.Sprintf("/devices/check?since=%d", time.Now().Add(-time.Hour).Unix())
	want := func(b *browser, path, step, text string) {
		t.Helper()
		contains(t, b.get(path).Body, `data-arrival="`+step+`"`, text)
	}
	want(anna, "/devices/check", "none", "Nothing is connected yet.")
	want(anna, since, "unpaired", "to use the code")

	s.exec(t, `INSERT INTO credential (tenant_id, adapter, label, token_hash, created_at) VALUES
		($1, 'health-bridge', 'old phone', sha256('o'), now() - interval '1 year'), ($1, 'healthlog-sync', 'annas phone', sha256('a'), now() - interval '10 minutes')`, id)
	var phone, old string
	if err := s.Admin.QueryRow(t.Context(), `SELECT max(id::text) FILTER (WHERE label = 'annas phone'), max(id::text) FILTER (WHERE label = 'old phone') FROM credential`).Scan(&phone, &old); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{since, "/devices/check", "/devices/check/" + phone} {
		want(anna, path, "waiting", "annas phone")
		want(anna, path, "waiting", "Sync now") // what to check
	}
	contains(t, anna.get("/devices").Body, "1 of 2 connections needs a look.")

	message := func(device, status, age string) {
		t.Helper()
		if err := db.EnsureMonths(t.Context(), s.App, "raw_message", time.Now().AddDate(0, 0, -5), time.Now()); err != nil {
			t.Fatal(err)
		}
		err := db.InTenant(t.Context(), s.App, id, func(tx pgx.Tx) error {
			_, err := tx.Exec(t.Context(), `INSERT INTO raw_message (tenant_id, received_at, adapter, kind, credential_id, body, sha256, status)
				SELECT tenant_id, now() - $3::text::interval, adapter, 'batch', id, 'x', sha256('x'), $2 FROM credential WHERE id = $1`, device, status, age)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	message(old, "parsed", "5 days")
	want(anna, "/devices/check/"+old, "quiet", "Nothing has arrived for 5 days.")
	message(phone, "failed", "1 minute")
	want(anna, since, "unreadable", "could not be read")
	message(phone, "parsed", "0 minutes")
	want(anna, since, "arrived", "It works.")
	contains(t, anna.get("/devices").Body, "just now", "5 days ago")

	want(ben, "/devices/check", "none", "Nothing is connected yet.")
	want(ben, since, "unpaired", "to use the code")
	for _, path := range []string{"/devices/check/" + phone, "/devices/check/x"} {
		if r := ben.get(path); r.Status != http.StatusNotFound || strings.Contains(r.Body, "annas phone") {
			t.Errorf("%s: %d", path, r.Status)
		}
	}
	if strings.Contains(ben.get("/devices/connect/samsung").Body, "annas phone") {
		t.Error("ben sees the phone of anna")
	}
}

// spec: web-app/Steps for every client
func TestCodePageKeepsTheChosenWay(t *testing.T) {
	t.Parallel()
	anna := newSite(t, everyWay).as(t, "anna")
	r := anna.follow(anna.post("/devices", url.Values{"adapter": {"generic"}, "way": {"script/windows"}, "label": {"pc"}}), codePage, nil)
	contains(t, r.Body, `href="/devices/connect/script/windows"`, "send.ps1", "/devices/check?since=")
	code := codePattern.FindString(r.Body)
	if code == "" || strings.Contains(strings.Join(blocks(r.Body), "\n"), code) {
		t.Error("no code, or it is part of a command")
	}
	// A way that does not belong to the adapter falls back to the usual one.
	r = anna.follow(anna.post("/devices", url.Values{"adapter": {"generic"}, "way": {"iphone"}, "label": {"pc"}}), codePage, nil)
	contains(t, r.Body, `href="/devices/connect/script/linux"`)
	if r := anna.post("/devices", url.Values{"adapter": {"generic"}, "way": {"script/macos"}, "label": {" "}}); r.Status != http.StatusUnprocessableEntity || !strings.Contains(r.Body, "Library/LaunchAgents") {
		t.Errorf("a mistake leaves the page: %d", r.Status)
	}
}
