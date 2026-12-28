package healthbridge_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json/v2"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/adapters"
	"github.com/heliopsy/vitalsink/internal/adapters/healthbridge"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/summary"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

// Made up. The app creates its own random token when it pairs.
var (
	token        = "hb_" + strings.Repeat("synthetic", 5)
	installation = "11111111-1111-4111-8111-111111111111"
)

type phone struct {
	t                 *testing.T
	owner, admin, app *pgxpool.Pool
	in                *ingest.Ingester
	url, code         string
}

func start(t *testing.T) *phone {
	t.Helper()
	d := testdb.New(t)
	p := &phone{t: t, owner: testdb.Pool(t, d.OwnerURL), admin: testdb.Pool(t, d.AdminURL), app: testdb.Pool(t, d.AppURL)}
	if err := identity.CreateTenant(t.Context(), p.admin, "anna", "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	p.code = p.newCode()
	p.in = &ingest.Ingester{Pool: p.app, Parsers: adapters.Parsers}
	p.url = serve(t, p.app, p.in)
	return p
}

func serve(t *testing.T, pool *pgxpool.Pool, in *ingest.Ingester) string {
	t.Helper()
	mux := http.NewServeMux()
	if err := adapters.Mount(mux, []string{"health-bridge"}, pool, in); err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s.URL
}

func (p *phone) newCode() string {
	p.t.Helper()
	code, err := identity.CreateCode(p.t.Context(), p.admin, "anna", "health-bridge", "Anna's iPhone")
	if err != nil {
		p.t.Fatal(err)
	}
	return code
}

func (p *phone) call(method, path, token string, body []byte) (int, http.Header, string) {
	p.t.Helper()
	r, err := http.NewRequestWithContext(p.t.Context(), method, p.url+path, bytes.NewReader(body))
	if err != nil {
		p.t.Fatal(err)
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(r) //nolint:gosec // our own test server
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	got, err := io.ReadAll(res.Body)
	if err != nil {
		p.t.Fatal(err)
	}
	return res.StatusCode, res.Header, string(got)
}

// wants sends a request and compares status and body.
func (p *phone) wants(method, path, token string, body []byte, status int, want string) {
	p.t.Helper()
	code, header, got := p.call(method, path, token, body)
	if code != status || got != want {
		p.t.Fatalf("%s %s: got %d %s, want %d %s", method, path, code, got, status, want)
	}
	if header.Get("Content-Type") != "application/json" || header.Get("Cache-Control") != "no-store" {
		p.t.Fatalf("%s %s: the app does not accept these headers: %v", method, path, header)
	}
}

func (p *phone) redeem(field, code, token string) (int, string) {
	p.t.Helper()
	body, err := json.Marshal(map[string]string{field: code, "installation_id": installation, "device_credential": token, "platform": "ios"})
	if err != nil {
		p.t.Fatal(err)
	}
	status, _, got := p.call("POST", "/v1/pairing/redeem", "", body)
	return status, got
}

func (p *phone) pair() {
	p.t.Helper()
	if status, got := p.redeem("invitation_code", p.code, token); status != 200 {
		p.t.Fatalf("pair: got %d %s", status, got)
	}
}

func (p *phone) count(sql string, want int) {
	p.t.Helper()
	var n int
	if err := p.owner.QueryRow(p.t.Context(), sql).Scan(&n); err != nil {
		p.t.Fatal(err)
	}
	if n != want {
		p.t.Fatalf("%s: got %d, want %d", sql, n, want)
	}
}

func sampleFile(t *testing.T) []byte {
	t.Helper()
	body, err := os.ReadFile("testdata/health_bridge_batch_v1.synthetic.json")
	if err != nil {
		t.Fatal(err)
	}
	return body
}

const confirmed = `{"status":"succeeded","source":"receiver","source_count":2,"health_type_count":4,"sample_count":3,` +
	`"workout_count":1,"sleep_session_count":1,"deleted_record_count":1,"sync_cursor_count":2}`

// From the link the operator prints to the day summary.
//
// spec: iphone-ingest/Compatible with an unchanged app
// spec: iphone-ingest/Limits are visible
func TestPairAndFirstSync(t *testing.T) {
	t.Parallel()
	p := start(t)
	p.wants("GET", "/health", "", nil, 200, `{"status":"ok"}`)

	link, err := healthbridge.Link("https://vitalsink.example/team/", p.code, "Anna's iPhone", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	payload, found := strings.CutPrefix(link, "healthbridge://pair?payload=")
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	var invitation struct {
		Schema  string `json:"schema_id"`
		Version string `json:"schema_version"`
		Secret  string `json:"invitation_secret"`
		Batches string `json:"receiver_url"`
		Redeem  string `json:"redeem_url"`
		Expires string `json:"expires_at"`
		Label   string `json:"label"`
	}
	if !found || err != nil || json.Unmarshal(raw, &invitation) != nil {
		t.Fatalf("unreadable link: %v", err)
	}
	if invitation.Schema != "health_bridge.receiver_pairing_invitation.v2" || invitation.Version != "2.0.0" ||
		invitation.Batches != "https://vitalsink.example/team/v1/batches" || invitation.Label == "" || invitation.Expires == "" ||
		invitation.Redeem != "https://vitalsink.example/team/v1/pairing/redeem" {
		t.Fatal("the app would refuse this link")
	}
	want := `"receiver_url":"https://vitalsink.example/team/v1/batches"`
	for range 2 { // the app repeats the request when the answer got lost
		status, got := p.redeem("invitation_secret", invitation.Secret, token)
		if status != 200 || !strings.Contains(got, want) || !strings.Contains(got, `"label":"Anna's iPhone"`) ||
			!strings.Contains(got, `"schema_id":"health_bridge.receiver_pairing_completion.v1"`) ||
			!strings.Contains(got, `"schema_version":"1.0.0"`) || strings.Contains(got, token) {
			t.Fatalf("pair: got %d %s", status, got)
		}
	}
	p.count("SELECT count(*) FROM credential", 1)

	p.wants("GET", "/v1/capabilities", token, nil, 200,
		`{"schema_id":"health_bridge.receiver_capabilities.v1","batch_schema_id":"health_bridge.batch.v1","nutrition_supported":true}`)

	for range 2 { // a repeated batch is confirmed again, but stored once
		p.wants("POST", "/v1/batches", token, sampleFile(t), 202, confirmed)
	}
	p.count("SELECT count(*) FROM raw_message WHERE status = 'parsed' AND credential_id IS NOT NULL", 1)
	p.count("SELECT count(*) FROM reading", 3)
	p.count("SELECT count(*) FROM session", 2)
	p.count("SELECT count(*) FROM session_stage", 5)
	p.count("SELECT count(*) FROM deleted_record", 1)

	if err := summary.Rebuild(t.Context(), p.app); err != nil {
		t.Fatal(err)
	}
	for metric, sum := range map[string]int{"steps": 4321, "sleep_duration": 420, "workout_duration": 32, "heart_rate": 72} {
		p.count("SELECT sum::int FROM summary s JOIN metric m ON m.id = s.metric_id WHERE hour_at IS NULL AND name = '"+metric+"'", sum)
	}
	status, _, err := ingest.Status(t.Context(), p.admin)
	if err != nil || len(status) != 1 || time.Since(status[0].LastMessage) > time.Minute || status[0].Failed != 0 {
		t.Fatalf("the status does not show the transfer: %+v, %v", status, err)
	}
}

// The app sends food only after the answer above, as five types.
//
// spec: iphone-ingest/Everything the app can send
func TestFoodIsKept(t *testing.T) {
	t.Parallel()
	p := start(t)
	p.pair()
	var b map[string]any
	if err := json.Unmarshal(sampleFile(t), &b); err != nil {
		t.Fatal(err)
	}
	var types, samples []any
	for _, food := range [][2]string{{"dietary_energy_consumed", "kcal"}, {"dietary_protein", "g"}, {"dietary_carbohydrates", "g"}, {"dietary_fat_total", "g"}, {"dietary_fiber", "g"}} {
		types = append(types, map[string]any{"type_code": food[0], "display_name": food[0], "category": "nutrition", "default_unit": food[1], "sensitivity": "high", "aliases": []any{}})
		sample := maps.Clone(b["samples"].([]any)[0].(map[string]any))
		sample["client_record_id"], sample["type_code"], sample["unit"] = "hk-quantity-"+strings.ReplaceAll(food[0], "_", "-")+"-1", food[0], food[1]
		samples = append(samples, sample)
	}
	b["health_types"], b["samples"], b["workouts"], b["sleep_sessions"], b["deleted_records"] = types, samples, []any{}, []any{}, []any{}
	body, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if status, _, got := p.call("POST", "/v1/batches", token, body); status != 202 || !strings.Contains(got, `"sample_count":5`) {
		t.Fatalf("got %d %s", status, got)
	}
	p.count("SELECT count(*) FROM raw_message WHERE status = 'parsed' AND rejected = 0 AND readings = 0 AND (SELECT count(*) FROM jsonb_object_keys(unknown)) = 5", 1)
	p.count("SELECT count(*) FROM reading", 0)
}

// spec: iphone-ingest/Compatible with an unchanged app
func TestTypedCode(t *testing.T) {
	t.Parallel()
	p := start(t)
	for name, code := range map[string]string{"unknown": "AAAAA-AAAAA-AAAAA", "malformed": "x"} {
		if status, got := p.redeem("invitation_code", code, token); status != 400 || got != `{"error":"pairing_invitation_invalid"}` {
			t.Errorf("%s code: got %d %s", name, status, got)
		}
	}
	if status, _ := p.redeem("invitation_code", p.code, "hb_short"); status != 400 {
		t.Errorf("weak token: got %d", status)
	}
	p.wants("POST", "/v1/pairing/redeem", "", bytes.Repeat([]byte(" "), 5000), 413, `{"error":"pairing_request_too_large"}`)

	body, err := json.Marshal(map[string]string{"invitation_code": p.code, "installation_id": installation, "device_credential": token, "platform": "ios"})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "https://vitalsink.example:8443/v1/pairing/redeem", bytes.NewReader(body))
	w := httptest.NewRecorder()
	mux := http.NewServeMux()
	healthbridge.Routes(mux, p.app, p.in)
	mux.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"receiver_url":"https://vitalsink.example:8443/v1/batches"`) {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	// Another phone cannot use the code again.
	if status, _ := p.redeem("invitation_code", p.code, token+"2"); status != 400 {
		t.Errorf("used code: got %d", status)
	}
}

// spec: iphone-ingest/Published format
func TestRefusedUploads(t *testing.T) {
	t.Parallel()
	p := start(t)
	p.pair()
	good := sampleFile(t)

	status, header, got := p.call("POST", "/v1/batches", token+"x", good)
	if status != 401 || got != `{"error":"unauthorized"}` || header.Get("WWW-Authenticate") != "Bearer" {
		t.Fatalf("wrong token: got %d %s", status, got)
	}
	p.wants("GET", "/v1/capabilities", "", nil, 401, `{"error":"unauthorized"}`)
	p.wants("POST", "/v1/batches", token, bytes.Repeat([]byte(" "), 5_000_001), 413, `{"error":"batch_too_large"}`)
	p.count("SELECT count(*) FROM raw_message", 0)

	// The first items are fine, the last one is not.
	bad := bytes.Replace(good, []byte(`"stage": "awake"`), []byte(`"stage": "nap"`), 1)
	p.wants("POST", "/v1/batches", token, bad, 422, `{"error":"payload does not match health_bridge.batch.v1 schema"}`)
	p.count("SELECT count(*) FROM raw_message WHERE status = 'failed'", 1)
	p.count("SELECT count(*) FROM reading", 0)
	p.count("SELECT count(*) FROM session", 0)
}

// spec: iphone-ingest/Compatible with an unchanged app
func TestDatabaseDown(t *testing.T) {
	t.Parallel()
	p := start(t)
	p.pair()
	rename := func(from, to string) {
		t.Helper()
		if _, err := p.owner.Exec(t.Context(), "ALTER TABLE "+from+" RENAME TO "+to); err != nil {
			t.Fatal(err)
		}
	}
	rename("raw_message", "away")
	p.wants("POST", "/v1/batches", token, sampleFile(t), 500, `{"error":"records could not be stored"}`)
	rename("away", "raw_message")
	p.wants("POST", "/v1/batches", token, sampleFile(t), 202, confirmed)

	closed, err := pgxpool.New(t.Context(), "postgres://nobody@127.0.0.1:1/none")
	if err != nil {
		t.Fatal(err)
	}
	defer closed.Close()
	p.url = serve(t, closed, &ingest.Ingester{Pool: closed, Parsers: adapters.Parsers})
	p.wants("GET", "/health", "", nil, 200, `{"status":"ok"}`)
	p.wants("POST", "/v1/batches", token, sampleFile(t), 500, `{"error":"authentication_temporarily_unavailable"}`)
	if status, got := p.redeem("invitation_code", p.code, token); status != 500 || got != `{"error":"pairing_temporarily_unavailable"}` {
		t.Fatalf("pair: got %d %s", status, got)
	}
}

// send uploads a batch made at the given time, with changes to the sample file's lists.
func (p *phone) send(made, sleep, deleted, cursors string) {
	p.t.Helper()
	body := `{"schema_id":"health_bridge.batch.v1","schema_version":"1.0.0","generated_at":"` + made + `",
		"export_window":{"start_time":"2026-06-01T00:00:00Z","end_time":"` + made + `"},
		"sources":[{"source_key":"apple_health.phone","name":"Apple Health on iPhone","kind":"phone","device_model":"iPhone"}],
		"health_types":[{"type_code":"sleep_analysis","display_name":"Sleep","category":"sleep","default_unit":"stage","sensitivity":"moderate","aliases":[]}],
		"samples":[],"workouts":[],"sleep_sessions":[` + sleep + `],"deleted_records":[` + deleted + `],
		"sync":{"sync_window":{"start_time":"2026-06-01T00:00:00Z","end_time":"` + made + `"},"cursors":[` + cursors + `]}}`
	if status, _, got := p.call("POST", "/v1/batches", token, []byte(body)); status != 202 {
		p.t.Fatalf("got %d %s", status, got)
	}
}

func sleepUntil(id, end string) string {
	return `{"client_record_id":"` + id + `","source_key":"apple_health.phone","start_time":"2026-06-01T22:00:00Z","end_time":"` + end +
		`","stage_intervals":[{"stage":"core","start_time":"2026-06-01T22:00:00Z","end_time":"` + end + `"}]}`
}

// The app sends a night again under a new id whenever a piece of it arrives.
func TestNightInPieces(t *testing.T) {
	t.Parallel()
	p := start(t)
	p.pair()
	const shown = "SELECT count(*) FROM session WHERE deleted_at IS NULL"
	minutes := func(want int) {
		t.Helper()
		if err := summary.Rebuild(t.Context(), p.app); err != nil {
			t.Fatal(err)
		}
		p.count("SELECT sum(sum)::int FROM summary", want)
	}
	p.send("2026-06-02T01:00:00Z", sleepUntil("hk-sleep-a-1", "2026-06-02T00:00:00Z"), "", "")
	minutes(120)
	gone := `{"record_family":"sleep_session","source_key":"apple_health.phone","client_record_id":"hk-sleep-a-1","deleted_at":"2026-06-02T05:00:00Z"}`
	p.send("2026-06-02T05:00:00Z", sleepUntil("hk-sleep-a-2", "2026-06-02T04:00:00Z"), gone, "")
	p.count(shown, 1)
	minutes(360)

	// A new installation sends the same night under other ids and does not know the old ones.
	reset := `{"source_key":"apple_health.phone","cursor_kind":"anchored_sleep_sync","cursor_value":"x"},
		{"source_key":"apple_health.phone","cursor_kind":"anchored_sleep_baseline_reset","cursor_value":"v2:2"}`
	p.send("2026-06-03T05:00:00Z", "", "", reset) // nothing readable yet, so nothing is replaced
	p.count(shown, 1)
	p.send("2026-06-03T06:00:00Z", sleepUntil("hk-sleep-b-1", "2026-06-02T04:30:00Z"), "", reset)
	p.count(shown+" AND record_id = 'hk-sleep-b-1'", 1)
	p.count(shown, 1)
	minutes(390)

	// Any later replay gives the same, also of the first messages alone.
	var tenant string
	if err := p.admin.QueryRow(t.Context(), "SELECT id::text FROM tenant").Scan(&tenant); err != nil {
		t.Fatal(err)
	}
	var first time.Time
	if err := p.admin.QueryRow(t.Context(), "SELECT min(received_at) + interval '1 microsecond' FROM raw_message").Scan(&first); err != nil {
		t.Fatal(err)
	}
	for _, f := range []ingest.Filter{{}, {To: first}} {
		if _, err := p.in.Replay(t.Context(), tenant, f); err != nil {
			t.Fatal(err)
		}
		p.count(shown, 1)
		minutes(390)
	}
}

// A day total can change after it was sent. An older batch that arrives late must not win.
func TestCorrectedDayTotal(t *testing.T) {
	t.Parallel()
	p := start(t)
	p.pair()
	total := func(made, value string) []byte {
		b := bytes.Replace(sampleFile(t), []byte("2026-06-08T09:00:00Z"), []byte(made), 1)
		return bytes.Replace(b, []byte(`"value": 4321`), []byte(`"value": `+value), 1)
	}
	const steps = "SELECT sum(value)::int FROM reading r JOIN metric m ON m.id = r.metric_id WHERE name = 'steps' AND deleted_at IS NULL"
	p.wants("POST", "/v1/batches", token, total("2026-06-09T09:00:00Z", "5000"), 202, confirmed)
	p.wants("POST", "/v1/batches", token, total("2026-06-08T09:00:00Z", "4321"), 202, confirmed)
	p.count(steps, 5000)
	p.wants("POST", "/v1/batches", token, total("2026-06-10T09:00:00Z", "4900"), 202, confirmed)
	p.count(steps, 4900)
	p.count("SELECT count(*) FROM raw_message", 3)
}

// spec: source-adapters/Adapters are off by default
func TestDisabledAdapter(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	if err := adapters.Mount(mux, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{"GET /health", "GET /v1/capabilities", "POST /v1/pairing/redeem", "POST /v1/batches"} {
		method, path, _ := strings.Cut(r, " ")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), method, path, nil))
		if w.Code != 404 {
			t.Errorf("%s: got %d", r, w.Code)
		}
	}
}
