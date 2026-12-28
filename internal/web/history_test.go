package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/heliopsy/vitalsink/internal/adapters/healthlog"
	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/jobs"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

const fetchPath, readPath = "/devices/garmin/fetch", historyPath + "/read"

// understand gives the site a parser that reads "steps <n>" and "future", and fails on the rest.
func (s *site) understand(words ...string) {
	s.Ingester.Parsers[generic] = ingest.Parser{Version: fmt.Sprint(len(words)), Parse: func(m ingest.Message) (ingest.Batch, error) {
		word := string(m.Body)
		at := time.Now().Add(-time.Hour)
		if word == "future" {
			at = at.AddDate(1, 0, 0)
		}
		if !strings.HasPrefix(word, "steps") && word != "future" {
			known := false
			for _, w := range words {
				known = known || w == word
			}
			if !known {
				return ingest.Batch{}, errors.New("secret 188 bpm")
			}
		}
		rec := ingest.Record{Source: ingest.Source{Provider: "test"}, ID: word, Version: at}
		return ingest.Batch{Readings: []ingest.Reading{
			{Record: ingest.Record{Source: rec.Source, ID: "ok " + word, Version: rec.Version}, Metric: "steps", Unit: "count", Value: 10, Start: time.Now().Add(-2 * time.Hour), End: time.Now().Add(-time.Hour)},
			{Record: rec, Metric: "steps", Unit: "count", Value: 20, Start: at, End: at.Add(time.Minute)},
		}}, nil
	}}
}

// arrives stores a message as from a device of that person, at some time ago.
func (s *site) arrives(t *testing.T, name, label, body string, ago time.Duration) {
	t.Helper()
	id := tenantID(t, s, name)
	var device string
	err := s.Admin.QueryRow(t.Context(), "SELECT id::text FROM credential WHERE tenant_id = $1 AND label = $2", id, label).Scan(&device)
	if err != nil {
		if err := s.Admin.QueryRow(t.Context(), `INSERT INTO credential (tenant_id, adapter, label, token_hash)
			VALUES ($1, 'generic', $2, sha256(convert_to($1::uuid::text || $2::text, 'UTF8'))) RETURNING id::text`, id, label).Scan(&device); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Ingester.Receive(t.Context(), id, ingest.Message{Adapter: generic, Kind: "batch", DeviceID: device, Body: []byte(body)}); err != nil && !errors.Is(err, ingest.ErrUnparseable) {
		t.Fatal(err)
	}
	if ago > 0 {
		s.owner(t, "SELECT ensure_month('raw_message', now() - $1::interval)", ago)
		s.owner(t, "UPDATE raw_message SET received_at = received_at - $1::interval WHERE body = $2 AND received_at > now() - interval '1 minute'", ago, []byte(body))
	}
}

// spec: web-app/Sync history
func TestHistoryShowsOwnMessages(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{Adapters: identity.Adapters})
	s.understand()
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	contains(t, anna.get(historyPath).Body, "Nothing has arrived yet")

	for i := range 30 {
		s.arrives(t, "anna", "Anna's phone", fmt.Sprint("steps ", i), 0)
	}
	s.arrives(t, "anna", "Anna's phone", "nonsense", 0)
	s.arrives(t, "anna", "Anna's scale", "future", 0)
	s.arrives(t, "ben", "Ben's phone", "steps 1", 0)
	s.arrives(t, "anna", "Old phone", "old nonsense", 60*24*time.Hour)

	all := anna.get(historyPath).Body
	contains(t, all, "Today", "60 values in 30 messages", "Anna&#39;s phone", "1 message could not be read", "2 messages could not be read",
		"Partly read", "left out as impossible", "Older")
	if n := strings.Count(all, `<li class="is-`); n != 3 {
		t.Errorf("%d entries, want 3: the messages of a phone belong together\n%s", n, all)
	}
	for _, not := range []string{"Ben", "Old phone", "188", "secret", "nonsense"} {
		if strings.Contains(all, not) {
			t.Errorf("shows %q", not)
		}
	}
	older := regexp.MustCompile(`href="([^"]+)">Older`).FindStringSubmatch(all)
	contains(t, anna.get(strings.ReplaceAll(older[1], "&amp;", "&")).Body, "Old phone", "Newest")

	wrong := anna.get(historyPath + "?show=problems").Body
	contains(t, wrong, "Partly read", "Failed", "Older")
	if strings.Contains(wrong, "60 values") {
		t.Error("shows what went well as a problem")
	}
	own := ben.get(historyPath).Body
	contains(t, own, "Ben&#39;s phone")
	if strings.Contains(own, "Anna") || strings.Contains(own, "Older") {
		t.Error("ben sees something of anna")
	}
	contains(t, ben.get(historyPath+"?show=problems").Body, "No problems")
	for _, odd := range []string{"?before=x", "?before=9999-01-01", "?before=0001-01-01", "?show=%00", "?before=2020-01-01"} {
		if r := anna.get(historyPath + odd); r.Status != http.StatusOK {
			t.Errorf("%s: %d", odd, r.Status)
		}
	}
	contains(t, anna.get("/devices").Body, `href="/devices/history"`)
	if r := s.browser(t).get(historyPath); r.Status != http.StatusSeeOther {
		t.Errorf("without a session: %d", r.Status)
	}
}

// spec: web-app/Sync history
func TestHistoryOfWhatIsOnlyKept(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	anna := s.as(t, "anna")
	id := tenantID(t, s, "anna")
	send := func(body string) {
		t.Helper()
		if _, err := s.Ingester.Receive(t.Context(), id, ingest.Message{Adapter: healthlog.Name, Kind: "batch", Body: []byte(body)}); err != nil {
			t.Fatal(err)
		}
	}
	send(`{"records":[{"id":"a","type":"NutritionRecord"},{"id":"b","type":"MindfulnessSessionRecord"}]}`)
	page := anna.get(historyPath).Body
	contains(t, page, "Kept, not shown", "2 items kept, not shown.", "has no place for this kind of data yet")
	if strings.Contains(page, "without new values") || strings.Contains(page, "Failed") || strings.Contains(page, "NutritionRecord") {
		t.Error("what is only kept looks like nothing or like an error")
	}
	contains(t, anna.get(historyPath+"?show=problems").Body, "No problems")

	send(`{"records":[{"id":"c","type":"NutritionRecord"}],"aggregates":[{"metric":"STEPS_COUNT_TOTAL","day":"2026-06-01","value":10}]}`)
	contains(t, anna.get(historyPath).Body, "Arrived", "1 value in 2 messages", "3 items kept, not shown.")
}

// spec: web-app/Try again
func TestReadAgain(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.understand()
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	s.arrives(t, "anna", "phone", "first", 0)
	s.arrives(t, "anna", "phone", "second", 0)
	s.arrives(t, "anna", "phone", "third", 0)
	var id string
	if err := s.Admin.QueryRow(t.Context(), "SELECT id::text FROM raw_message WHERE body = 'first'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	contains(t, anna.get(historyPath).Body, id, "Read all again")
	one := url.Values{"message": {id}, "show": {"problems"}}
	const failed = "SELECT count(*) FROM raw_message WHERE status = 'failed'"
	const visible = "SELECT count(*) FROM reading WHERE deleted_at IS NULL"

	if r := anna.post(readPath, one); r.Status != http.StatusUnprocessableEntity || !strings.Contains(r.Body, "still cannot be read") {
		t.Errorf("still unreadable: %d", r.Status)
	}
	s.want(t, "3", failed)

	s.understand("first", "second")
	for _, h := range []http.Header{{"Sec-Fetch-Site": {"cross-site"}}, {"Origin": {"https://evil.example"}}} {
		for _, path := range []string{readPath, "/settings/job"} {
			if r := anna.send(http.MethodPost, path, one, h); r.Status != http.StatusForbidden {
				t.Errorf("a form of another site: %d", r.Status)
			}
		}
	}
	// Somebody else's id gets the same answer as one that does not exist.
	for _, bad := range []string{id, "00000000-0000-0000-0000-000000000000", "x", "\x00", strings.Repeat("a", 5000)} {
		ben.follow(ben.post(readPath, url.Values{"message": {bad}}), historyPath+"?done=gone", nil)
	}
	ben.follow(ben.post(readPath, nil), historyPath+"?done=gone", nil)
	s.want(t, "3", failed)

	contains(t, anna.follow(anna.post(readPath, one), historyPath+"?done=read&show=problems", nil).Body, "could be read", "2 messages could not be read")
	s.want(t, "2", failed)
	s.want(t, "2", visible)
	anna.follow(anna.post(readPath, one), historyPath+"?done=gone&show=problems", nil)
	s.want(t, "2", visible)

	// The job does the rest, also for messages that just arrived. A second click changes nothing.
	contains(t, anna.follow(anna.post(readPath, nil), historyPath+"?done=all", nil).Body, "2 messages wait", "Waiting")
	anna.follow(anna.post(readPath, nil), historyPath+"?done=gone", nil)
	if len(s.Engine.started) != 1 || s.Engine.started[0] != "waiting-messages" {
		t.Errorf("started %v", s.Engine.started)
	}
	for range 2 {
		if err := s.Ingester.ParseWaiting(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	s.want(t, "1", failed)
	s.want(t, "4", visible)
}

func (s *site) connectGarmin(t *testing.T, name string) {
	t.Helper()
	s.exec(t, `INSERT INTO garmin_account (tenant_id, key_expires_at, imported_from, import_done, next_sync_at, last_success_at)
		VALUES ($1, now() + interval '90 days', current_date, true, now() + interval '40 minutes', now() - interval '15 minutes')`, tenantID(t, s, name))
}

func (s *site) garminRun(t *testing.T, name string, ago time.Duration, answers int, failed bool, problem string) {
	t.Helper()
	s.owner(t, "INSERT INTO garmin_run VALUES ($1, now() - $2::interval, $3, $4, nullif($5, ''))", tenantID(t, s, name), ago, answers, failed, problem)
}

// owner runs a statement that no role of the service may.
func (s *site) owner(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := testdb.Pool(t, s.Owner).Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// spec: web-app/Try again
func TestFetchNow(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{GarminSecret: strings.Repeat("ab", 32)})
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	refused := func(b *browser, text string) {
		t.Helper()
		if r := b.post(fetchPath, nil); r.Status != http.StatusConflict {
			t.Errorf("got %d, want 409", r.Status)
		} else {
			contains(t, r.Body, text)
		}
	}
	refused(anna, "Garmin is not connected")
	s.connectGarmin(t, "anna")
	contains(t, anna.get(historyPath).Body, "Fetch from Garmin now")
	refused(ben, "Garmin is not connected")
	if strings.Contains(ben.get(historyPath).Body, "Fetch from Garmin") {
		t.Error("ben can fetch without a key")
	}
	if r := anna.send(http.MethodPost, fetchPath, nil, http.Header{"Sec-Fetch-Site": {"cross-site"}}); r.Status != http.StatusForbidden {
		t.Errorf("a form of another site: %d", r.Status)
	}

	const due = "SELECT next_sync_at <= now() FROM garmin_account"
	s.owner(t, "UPDATE garmin_pace SET next_at = now() + interval '30 minutes'")
	refused(anna, "asked this server to wait")
	s.owner(t, "UPDATE garmin_pace SET next_at = now() + interval '3 seconds'")
	s.garminRun(t, "anna", 2*time.Minute, 0, false, "")
	refused(anna, "asked a moment ago")
	s.owner(t, "UPDATE garmin_run SET started_at = now() - interval '6 minutes'")
	s.exec(t, "UPDATE garmin_account SET paused = true")
	refused(anna, "key does not work")
	s.exec(t, "UPDATE garmin_account SET paused = false")
	s.want(t, "false", due)
	if len(s.Engine.started) != 0 {
		t.Errorf("started %v", s.Engine.started)
	}

	// The engine being away does not matter: the account is due, so the next run takes it.
	s.Engine.err = jobs.ErrWaiting
	contains(t, anna.follow(anna.post(fetchPath, nil), historyPath+"?done=fetch", nil).Body, "asked for new data", "asked now or within")
	s.want(t, "true", due)
	anna.follow(anna.post(fetchPath, nil), historyPath+"?done=due", nil)
	if len(s.Engine.started) != 1 || s.Engine.started[0] != "garmin-sync" {
		t.Errorf("started %v", s.Engine.started)
	}
}

// spec: web-app/Sync history
func TestHistoryOfGarmin(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{GarminSecret: strings.Repeat("ab", 32)})
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	s.connectGarmin(t, "anna")
	const day = 24 * time.Hour
	s.garminRun(t, "anna", 3*day, 0, false, "")
	s.garminRun(t, "anna", 3*day+time.Second, 0, false, "hrv_http_403")
	s.garminRun(t, "anna", 2*day, 0, true, "unreachable")
	s.garminRun(t, "anna", 1*day, 0, true, "key_rejected")
	s.garminRun(t, "anna", 4*day, 2, false, "") // its messages are not there as read
	page := anna.get(historyPath).Body
	if strings.Count(page, "Nothing new.") != 1 {
		t.Error("says nothing new although something came")
	}
	contains(t, page, "Nothing new. Asked twice.", "may not measure it", "Garmin did not answer", "Fetching failed once", "did not accept the key", "worked again")
	if strings.Contains(page, "http_403") || strings.Contains(page, "key_rejected") {
		t.Error("shows a code")
	}
	s.exec(t, "UPDATE garmin_account SET last_success_at = NULL")
	contains(t, anna.get(historyPath).Body, "Enter a new key")
	wrong := anna.get(historyPath + "?show=problems").Body
	if strings.Contains(wrong, "Nothing new.") {
		t.Error("nothing new is not a problem")
	}
	contains(t, ben.get(historyPath).Body, "Nothing has arrived yet")
}

// spec: web-app/Start background work
func TestRunJob(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	if err := SetAdmin(t.Context(), s.Admin, "anna", true); err != nil {
		t.Fatal(err)
	}
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	form := func(job string) url.Values { return url.Values{"job": {job}} }
	if r := ben.post("/settings/job", form("summaries")); r.Status != http.StatusForbidden {
		t.Errorf("not an administrator: %d", r.Status)
	}
	if strings.Contains(ben.get("/settings").Body, "/settings/job") {
		t.Error("the button is offered to everybody")
	}
	page := anna.get("/settings").Body
	contains(t, page, "Daily and hourly figures", "Run now")
	if strings.Contains(page, `value="retention"`) || strings.Contains(page, `value="garmin-sync"`) {
		t.Error("offers a job that cannot be started")
	}
	for _, job := range []string{"retention", "garmin-sync", "", "nonsense"} {
		if r := anna.post("/settings/job", form(job)); r.Status != http.StatusUnprocessableEntity {
			t.Errorf("%q: %d", job, r.Status)
		}
	}
	if len(s.Engine.started) != 0 {
		t.Errorf("started %v", s.Engine.started)
	}
	contains(t, anna.follow(anna.post("/settings/job", form("summaries")), "/settings?done=job", nil).Body, "job is started")
	s.Engine.err = fmt.Errorf("%w: gone", jobs.ErrWaiting)
	if r := anna.post("/settings/job", form("insights")); r.Status != http.StatusServiceUnavailable {
		t.Errorf("no engine: %d", r.Status)
	}
	if got := strings.Join(s.Engine.started, " "); got != "summaries insights" {
		t.Errorf("started %s", got)
	}
}
