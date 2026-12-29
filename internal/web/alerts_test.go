package web

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/push"
)

// fakeBrowser stands for a browser and its push service.
type fakeBrowser struct {
	address, public, auth string
	key                   *ecdh.PrivateKey

	mu     sync.Mutex
	status int // what the service answers, 0 for 201 and -1 for no answer
	got    []push.Message
}

var fakeBrowsers sync.Map // address to *fakeBrowser

// All tests share the client, so nothing of them ever reaches a real service.
func init() {
	push.Client.Transport = fakeServices{}
}

type fakeServices struct{}

func (fakeServices) RoundTrip(r *http.Request) (*http.Response, error) {
	v, ok := fakeBrowsers.Load(r.URL.String())
	if !ok {
		return nil, io.ErrUnexpectedEOF
	}
	b := v.(*fakeBrowser)
	b.mu.Lock()
	defer b.mu.Unlock()
	status := b.status
	switch status {
	case -1:
		return nil, io.ErrUnexpectedEOF
	case 0:
		status = http.StatusCreated
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		b.got = append(b.got, b.read(body))
	}
	return &http.Response{StatusCode: status, Body: http.NoBody, Request: r}, nil
}

// read decrypts a message as RFC 8291 tells the browser to.
func (b *fakeBrowser) read(body []byte) (m push.Message) {
	salt, theirs, text := body[:16], body[21:86], body[86:]
	shared := must(b.key.ECDH(must(ecdh.P256().NewPublicKey(theirs))))
	auth := must(base64.RawURLEncoding.DecodeString(b.auth))
	secret := must(hkdf.Key(sha256.New, shared, auth, "WebPush: info\x00"+string(b.key.PublicKey().Bytes())+string(theirs), 32))
	key := must(hkdf.Key(sha256.New, secret, salt, "Content-Encoding: aes128gcm\x00", 16))
	nonce := must(hkdf.Key(sha256.New, secret, salt, "Content-Encoding: nonce\x00", 12))
	plain := must(must(cipher.NewGCM(must(aes.NewCipher(key)))).Open(nil, nonce, text, nil))
	if err := json.Unmarshal(plain[:len(plain)-1], &m); err != nil {
		panic(err)
	}
	return m
}

// answers sets the status and returns what came since the last call, as titles.
func (b *fakeBrowser) answers(status int) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var titles []string
	for _, m := range b.got {
		titles = append(titles, m.Title)
	}
	b.got, b.status = nil, status
	return titles
}

var testSecret = strings.Repeat("0123456789abcdef", 4)

// subscribe turns messages on, as alerts.js does.
func (b *browser) subscribe(agent string) *fakeBrowser {
	b.t.Helper()
	key := must(ecdh.P256().GenerateKey(rand.Reader))
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	f := &fakeBrowser{address: "https://fcm.googleapis.com/fcm/send/" + rand.Text(), key: key,
		public: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), auth: base64.RawURLEncoding.EncodeToString(auth)}
	fakeBrowsers.Store(f.address, f)
	if r := b.post("/settings/alerts/key", nil); r.Status != http.StatusOK || len(r.Body) != 87 {
		b.t.Fatalf("key: %d %q", r.Status, r.Body)
	}
	r := b.send(http.MethodPost, "/settings/alerts/devices", url.Values{"endpoint": {f.address}, "key": {f.public}, "auth": {f.auth}}, http.Header{"User-Agent": {agent}})
	if r.Status != http.StatusNoContent {
		b.t.Fatalf("subscribe: %d %s", r.Status, r.Body)
	}
	return f
}

const androidAgent = "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Mobile Safari/537.36"

// spec: alerts/Selectable alerts
// spec: alerts/Delivery to browsers
func TestChooseMessages(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{GarminSecret: testSecret})
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	contains(t, anna.get("/settings").Body, "None yet, so nothing is sent", `value="silent"><span>`, `value="garmin"><span>`, `value="week"><span>`)
	phone := anna.subscribe(androidAgent)
	list := anna.follow(anna.post("/settings/alerts", url.Values{"on": {"silent", "week"}}), "/settings?done=alerts#alerts", nil).Body
	contains(t, list, "Chrome on Android", "Send a test", `value="silent" checked`, `value="garmin"><span>`, `value="week" checked`)
	if strings.Contains(ben.get("/settings").Body, "Chrome on Android") {
		t.Error("ben sees the browser of anna")
	}
	if strings.Contains(list, phone.address) || strings.Contains(list, phone.auth) {
		t.Error("the page holds the address or keys of the browser")
	}
	s.owner(t, `DO $$ BEGIN IF EXISTS (SELECT FROM push_device WHERE strpos(encode(sealed, 'escape'), 'googleapis') > 0) THEN RAISE 'readable'; END IF; END $$`)

	if r := anna.post("/settings/alerts/test", nil); r.Status != http.StatusSeeOther || !slices.Equal(phone.answers(0), []string{"It works"}) {
		t.Errorf("test message: %d", r.Status)
	}
	phone.answers(http.StatusForbidden)
	if r := anna.post("/settings/alerts/test", nil); r.Status != http.StatusBadGateway || !strings.Contains(r.Body, "HTTP 403") {
		t.Errorf("a refused message: %d", r.Status)
	}
	// Subscribing again keeps one entry.
	if r := anna.post("/settings/alerts/devices", url.Values{"endpoint": {phone.address}, "key": {phone.public}, "auth": {phone.auth}}); r.Status != http.StatusNoContent ||
		strings.Count(anna.get("/settings").Body, "data-browser=") != 1 {
		t.Errorf("the same browser again: %d", r.Status)
	}
	for _, e := range []string{"https://127.0.0.1/x", "http://fcm.googleapis.com/x", "https://health.example.org/x"} {
		if r := anna.post("/settings/alerts/devices", url.Values{"endpoint": {e}, "key": {phone.public}, "auth": {phone.auth}}); r.Status != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d", e, r.Status)
		}
	}
	second := anna.subscribe("curl")
	phone.answers(http.StatusGone)
	if anna.post("/settings/alerts/test", nil); !strings.Contains(anna.get("/settings").Body, "does not know this browser yet") {
		t.Error("a browser that has just subscribed is not kept for another try")
	}
	second.answers(0)
	s.run(t, "anna", "UPDATE push_device SET created_at = created_at - interval '2 hours' WHERE tenant_id = $person")
	if r := anna.post("/settings/alerts/test", nil); r.Status != http.StatusSeeOther || len(second.answers(0)) != 1 {
		t.Errorf("one of two browsers has gone: %d", r.Status)
	}
	body := anna.get("/settings").Body
	if strings.Contains(body, "Chrome on Android") || strings.Count(body, "data-browser=") != 1 {
		t.Error("a browser that has gone stays in the list")
	}
	id, _, _ := strings.Cut(body[strings.Index(body, `name="device" value="`)+len(`name="device" value="`):], `"`)
	ben.post("/settings/alerts/devices/remove", url.Values{"device": {id}})
	if !strings.Contains(anna.get("/settings").Body, "data-browser=") {
		t.Error("ben removed the browser of anna")
	}
	anna.post("/settings/alerts/devices/remove", url.Values{"device": {id}})
	contains(t, anna.get("/settings").Body, "None yet, so nothing is sent")
	for range maxPushed {
		anna.subscribe("x")
	}
	if r := anna.post("/settings/alerts/devices", url.Values{"endpoint": {"https://web.push.apple.com/x"}, "key": {phone.public}, "auth": {phone.auth}}); r.Status != http.StatusUnprocessableEntity {
		t.Errorf("one browser too many: %d", r.Status)
	}
}

func TestMessagesNeedASecret(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	anna := s.as(t, "anna")
	contains(t, anna.get("/settings").Body, "This server cannot send messages")
	if r := anna.post("/settings/alerts/key", nil); r.Status != http.StatusNotFound && r.Status != http.StatusMethodNotAllowed {
		t.Errorf("key: %d", r.Status)
	}
}

// A secret that was lost must not leave messages broken for ever.
func TestNewSecretForMessages(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{GarminSecret: testSecret})
	anna := s.as(t, "anna")
	phone := anna.subscribe(androidAgent)
	other := alerts{s.App, must(push.NewBox(strings.Repeat("ab", 32)))}
	id := tenantID(t, s, "anna")
	if o, err := other.send(t.Context(), id, push.Message{}); err != nil || o != (outcome{refused: 1}) || len(phone.answers(0)) != 0 {
		t.Errorf("%+v, %v", o, err)
	}
	contains(t, anna.get("/settings").Body, "The secret of the server has changed")
	k, err := other.newKey(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := other.newKey(t.Context(), id); err != nil || again.Public() != k.Public() {
		t.Errorf("the key changes: %v", err)
	}
	contains(t, anna.get("/settings").Body, "None yet, so nothing is sent")
}

// sends adds messages of a device, each some time before at.
func (s *site) sends(t *testing.T, device string, at time.Time, ago ...time.Duration) {
	t.Helper()
	for _, d := range ago {
		if err := db.EnsureMonths(t.Context(), s.App, "raw_message", at.Add(-d)); err != nil {
			t.Fatal(err)
		}
		s.run(t, "anna", `INSERT INTO raw_message (tenant_id, received_at, adapter, kind, credential_id, body, sha256, status)
			SELECT tenant_id, '`+at.Add(-d).Format(time.RFC3339)+`', adapter, 'batch', id, 'x', sha256('x'), 'parsed' FROM credential WHERE id = '`+device+`'`)
	}
}

// spec: alerts/Selectable alerts
// spec: alerts/Private messages
func TestSilentSources(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{GarminSecret: testSecret})
	anna := s.as(t, "anna")
	phone := anna.subscribe(androidAgent)
	job := alerts{s.App, must(push.NewBox(testSecret))}
	// The partitions of the test database exist around now.
	start := time.Now().Add(-26 * time.Hour).Truncate(time.Second)
	told := func(after time.Duration, want ...string) {
		t.Helper()
		if err := job.run(t.Context(), start.Add(after)); err != nil {
			t.Fatal(err)
		}
		if got := phone.answers(0); !slices.Equal(got, want) {
			t.Errorf("after %s: %q, want %q", after, got, want)
		}
	}
	device := s.device(t, "anna", "annas phone")
	// Every hour, for 5 days.
	var hours []time.Duration
	for h := range 120 {
		hours = append(hours, time.Duration(h)*time.Hour)
	}
	s.sends(t, device, start, hours...)
	told(24 * time.Hour) // off by default
	anna.post("/settings/alerts", url.Values{"on": {"silent"}})
	told(11 * time.Hour)
	told(12*time.Hour + time.Minute)
	told(12*time.Hour + 30*time.Minute) // could still be a short break
	phone.answers(-1)
	if err := job.run(t.Context(), start.Add(13*time.Hour+2*time.Minute)); err != nil || len(phone.answers(0)) != 0 {
		t.Errorf("without a connection: %v", err)
	}
	told(13*time.Hour+7*time.Minute, "annas phone stopped sending") // tried again
	told(14 * time.Hour)
	told(24 * time.Hour)
	s.sends(t, device, start, -25*time.Hour)
	told(25*time.Hour+time.Minute, "annas phone is sending again")
	told(25*time.Hour + 6*time.Minute)

	// A blocked device is not missed.
	s.run(t, "anna", "UPDATE credential SET revoked_at = now()")
	told(60 * time.Hour)
	told(62 * time.Hour)
	var left int
	err := db.InTenant(t.Context(), s.App, tenantID(t, s, "anna"), func(tx pgx.Tx) error {
		return tx.QueryRow(t.Context(), "SELECT count(*) FROM alert_state").Scan(&left)
	})
	if err != nil || left != 0 {
		t.Errorf("%d notes left, %v", left, err)
	}
}

// spec: alerts/Selectable alerts
func TestSilenceFollowsHabits(t *testing.T) {
	t.Parallel()
	hour := time.Hour.Seconds()
	at := func(h float64) *float64 { h *= hour; return &h }
	for _, c := range []struct {
		usual *float64
		c     *client
		want  time.Duration
	}{
		{nil, androidApp, 48 * time.Hour}, {nil, nil, 0}, {nil, &client{}, 0},
		{at(0.1), androidApp, 12 * time.Hour}, {at(8), androidApp, 16 * time.Hour}, {at(168), nil, 336 * time.Hour},
	} {
		if got := quietLimit(c.usual, c.c); got != c.want {
			t.Errorf("%v: %s, want %s", c.usual, got, c.want)
		}
	}
}

// spec: alerts/Selectable alerts
// spec: alerts/Silence on the page
func TestWatchBehindAPhone(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{GarminSecret: testSecret})
	anna := s.as(t, "anna")
	phone := anna.subscribe(androidAgent)
	anna.post("/settings/alerts", url.Values{"on": {"silent"}})
	job := alerts{s.App, must(push.NewBox(testSecret))}
	device := s.device(t, "anna", "annas phone")
	s.exec(t, "UPDATE credential SET adapter = 'healthlog-sync'")
	now := time.Now()
	s.sends(t, device, now, time.Minute)
	const today = "(now() AT TIME ZONE 'Europe/Berlin')::date"
	// A watch through the phone, one from a file, and one that belongs to no device.
	s.run(t, "anna", `INSERT INTO source (tenant_id, provider, device, app) VALUES ($person, 'health-connect', 'Watch', 'x'), ($person, 'samsung_health', 'Old file', ''), ($person, 'generic', 'Script', '');
		INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
		SELECT $person, s.id, m.id, `+today+` - d, 5000, 1 FROM source s, metric m, generate_series(5, 12) d WHERE m.name = 'steps'`)
	run := func(at time.Time) []string {
		t.Helper()
		if err := job.run(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		return phone.answers(0)
	}
	run(now)
	// Late enough for both the notice and the wait after it.
	if got := run(now.Add(2 * time.Hour)); !slices.Equal(got, []string{"Nothing new from Watch"}) {
		t.Errorf("told %q", got)
	}
	body := text(anna.get("/").Body)
	if !strings.Contains(body, "Nothing new from Watch since") || !strings.Contains(body, "Nothing new from Script since") || strings.Contains(body, "Old file") {
		t.Errorf("today says %.600s", body)
	}
	// What waits for its first summary has arrived.
	s.run(t, "anna", `INSERT INTO dirty_period (tenant_id, source_id, metric_id, day) SELECT $person, s.id, m.id, `+today+` FROM source s, metric m WHERE m.name = 'steps' AND s.device = 'Watch'`)
	if strings.Contains(text(anna.get("/").Body), "Nothing new from Watch") {
		t.Error("new data is waiting")
	}

	// The phone stops: one line for it, none for what it carries.
	s.run(t, "anna", `DELETE FROM dirty_period; DELETE FROM summary; DELETE FROM raw_message;
		INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
		SELECT $person, s.id, m.id, `+today+` - d, 5000, 1 FROM source s, metric m, generate_series(3, 12) d WHERE m.name = 'steps' AND s.device = 'Watch'`)
	s.sends(t, device, now, 74*time.Hour)
	body = text(anna.get("/").Body)
	if !strings.Contains(body, "annas phone is silent, its last data came 3 days ago.") || strings.Contains(body, "Nothing new from Watch") {
		t.Errorf("today says %.600s", body)
	}
	s.run(t, "anna", "UPDATE credential SET revoked_at = now()")
	if body = text(anna.get("/").Body); strings.Contains(body, "is silent") || strings.Contains(body, "Nothing new from Watch") {
		t.Error("a blocked phone is missed")
	}
}

// spec: alerts/Selectable alerts
// spec: alerts/Private messages
func TestGarminAndWeekMessages(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{GarminSecret: testSecret})
	anna := s.as(t, "anna")
	phone := anna.subscribe(androidAgent)
	job := alerts{s.App, must(push.NewBox(testSecret))}
	now := time.Now()
	told := func(at time.Time, want ...string) {
		t.Helper()
		if err := job.run(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		if got := phone.answers(0); !slices.Equal(got, want) {
			t.Errorf("at %s: %q, want %q", at, got, want)
		}
	}
	s.connectGarmin(t, "anna")
	anna.post("/settings/alerts", url.Values{"on": {"garmin"}})
	told(now)
	s.run(t, "anna", "UPDATE garmin_account SET paused = true")
	told(now, "Garmin needs a new key")
	told(now.Add(time.Hour))
	s.run(t, "anna", "UPDATE garmin_account SET paused = false, key_expires_at = now() + interval '90 days'")
	told(now)
	s.run(t, "anna", "UPDATE garmin_account SET key_expires_at = now() - interval '1 day'")
	told(now, "Garmin needs a new key")

	anna.post("/settings/alerts", url.Values{"on": {"week"}})
	// The next Monday where anna lives.
	monday := now.In(berlin(t))
	for monday.Weekday() != time.Monday {
		monday = monday.AddDate(0, 0, 1)
	}
	monday = time.Date(monday.Year(), monday.Month(), monday.Day(), 8, 1, 0, 0, monday.Location())
	told(monday) // without data there is nothing to look at
	s.run(t, "anna", `INSERT INTO source (tenant_id, provider, device) VALUES ($person, 'generic', 'Band');
		INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
		SELECT $person, s.id, m.id, '`+monday.AddDate(0, 0, -2).Format(time.DateOnly)+`', 54321, 1 FROM source s, metric m WHERE m.name = 'steps'`)
	told(monday.Add(-2 * time.Minute))
	if err := job.run(t.Context(), monday); err != nil {
		t.Fatal(err)
	}
	phone.mu.Lock()
	got := slices.Clone(phone.got)
	phone.mu.Unlock()
	if len(got) != 1 || got[0].Address != "/week" || strings.Contains(got[0].Title+got[0].Text, "54") {
		t.Errorf("the week: %+v", got)
	}
	phone.answers(0)
	told(monday.Add(5 * time.Minute))
	told(monday.AddDate(0, 0, 1))
}

func TestBrowserNames(t *testing.T) {
	t.Parallel()
	for agent, want := range map[string]string{
		androidAgent: "Chrome on Android", "": "A browser", "curl/8": "A browser",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1": "Safari on iPhone",
		"Mozilla/5.0 (X11; Linux x86_64; rv:150.0) Gecko/20100101 Firefox/150.0":                                                                  "Firefox on Linux",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36 Edg/150.0.0.0":           "Edge on Windows",
	} {
		if got := browserName(agent); got != want {
			t.Errorf("%q: %q, want %q", agent, got, want)
		}
	}
}

// spec: web-app/On the home screen
func TestInstall(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{GarminSecret: testSecret})
	h := s.overHTTPS(t, "anna")
	r := s.browser(t).send(http.MethodGet, "/settings", nil, h())
	contains(t, r.Body, "data-install-now", "Add to Home Screen", "data-alerts-on")
	req := &http.Request{Host: "192.0.2.1:8080", Header: http.Header{}}
	if trusted(req) {
		t.Error("plain HTTP from another machine")
	}
	for _, host := range []string{"localhost:8080", "127.0.0.1", "[::1]:8080"} {
		if req.Host = host; !trusted(req) {
			t.Errorf("%s: not trusted", host)
		}
	}
}
