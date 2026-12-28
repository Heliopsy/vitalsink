package generic_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/adapters"
	"github.com/thereisnotime/vitalsink/internal/adapters/generic"
	"github.com/thereisnotime/vitalsink/internal/identity"
	"github.com/thereisnotime/vitalsink/internal/ingest"
	"github.com/thereisnotime/vitalsink/internal/testdb"
)

type fixture struct {
	t     *testing.T
	admin *pgxpool.Pool
	in    *ingest.Ingester
	mux   *http.ServeMux
	token string
}

func setup(t *testing.T) *fixture {
	t.Helper()
	d := testdb.New(t)
	f := &fixture{t: t, admin: testdb.Pool(t, d.AdminURL), mux: http.NewServeMux()}
	app := testdb.Pool(t, d.AppURL)
	f.in = &ingest.Ingester{Pool: app, Parsers: map[string]ingest.Parser{"generic": generic.Parser}}
	generic.Routes(f.mux, app, f.in)
	if err := identity.CreateTenant(t.Context(), f.admin, "anna", "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	f.token = f.pair()
	return f
}

func (f *fixture) pair() string {
	f.t.Helper()
	code, err := identity.CreateCode(f.t.Context(), f.admin, "anna", "generic", "script")
	if err != nil {
		f.t.Fatal(err)
	}
	w := f.post("/v1/generic/pair", `{"code":"`+code+`"}`)
	var got struct {
		Token    string `json:"token"`
		MaxBytes int    `json:"max_bytes"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || got.Token == "" || got.MaxBytes != generic.MaxBytes {
		f.t.Fatalf("pair: %d %v", w.Code, err)
	}
	return got.Token
}

// post sends a body. More headers come as name and value.
func (f *fixture) post(path, body string, headers ...string) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequestWithContext(f.t.Context(), http.MethodPost, path, strings.NewReader(body))
	if f.token != "" {
		r.Header.Set("Authorization", "Bearer "+f.token)
	}
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	return w
}

func (f *fixture) upload(status int, body string, headers ...string) string {
	f.t.Helper()
	w := f.post("/v1/generic/upload", body, headers...)
	if w.Code != status {
		f.t.Fatalf("got %d %s, want %d", w.Code, w.Body, status)
	}
	return w.Body.String()
}

// want compares the first column of a query with the expected rows.
func (f *fixture) want(sql string, want ...string) {
	f.t.Helper()
	rows, err := f.admin.Query(f.t.Context(), sql)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			f.t.Fatal(err)
		}
		got = append(got, s)
	}
	if err := rows.Err(); err != nil || !slices.Equal(got, want) {
		f.t.Fatalf("got %q, %v, want %q", got, err, want)
	}
}

func blocks(t *testing.T, language string) []string {
	t.Helper()
	doc, err := os.ReadFile("../../../docs/generic-format.md")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range regexp.MustCompile("(?s)```"+language+"\n(.*?)```").FindAllStringSubmatch(string(doc), -1) {
		out = append(out, m[1])
	}
	return out
}

func weight(source, value, more string) string {
	return `{"format":"vitalsink-generic-1","source":"` + source + `","readings":[{"metric":"weight","value":` + value +
		`,"unit":"kg","start":"2026-06-01T07:00:00+02:00"` + more + `}]}`
}

const (
	visible = `SELECT concat_ws(' ', s.device, m.name, r.value) FROM reading r JOIN metric m ON m.id = r.metric_id
		JOIN source s ON s.id = r.source_id WHERE r.deleted_at IS NULL ORDER BY 1`
	statuses = "SELECT concat_ws(' ', status, count(*)) FROM raw_message GROUP BY status ORDER BY 1"
	stored   = `{"status":"stored","rejected":0,"unknown":{},"expired":0}` + "\n"
)

// spec: source-adapters/Generic upload format
func TestDocumentedExamples(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.upload(200, weight("Kitchen scale", "71.4", "")) // the last example deletes it
	sent := 0
	for _, body := range blocks(t, "json") {
		if strings.Contains(body, generic.Format) {
			sent++
			if got := f.upload(200, body); got != stored {
				t.Errorf("got %s", got)
			}
		}
	}
	if sent != 2 {
		t.Errorf("sent %d messages", sent)
	}
	f.want(visible, "My watch blood_pressure_diastolic 76", "My watch blood_pressure_systolic 118", "My watch heart_rate 62", "My watch steps 840")
	f.want("SELECT concat_ws(' ', kind, activity, details->'totals'->>'distance_m', details->'curve'->1->>'power') FROM session ORDER BY 1",
		"sleep", "workout running 5000 240")
	f.want("SELECT stage FROM session_stage ORDER BY start_at", "light", "deep", "rem")

	// The documented error answer is a real one too.
	bad := `{"metric":"weight","value":70,"unit":"kg","start":"2026-06-01T07:00:00Z"},`
	got := f.upload(422, `{"format":"vitalsink-generic-1","source":"x","readings":[`+strings.Repeat(bad, 3)+`{"metric":"nonsense"}]}`)
	if !slices.Contains(blocks(t, "json"), got) {
		t.Errorf("not documented: %s", got)
	}
}

// Runs the curl command and the script exactly as documented.
//
// spec: source-adapters/Generic upload format
func TestDocumentedCommands(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is not installed")
	}
	f := setup(t)
	s := httptest.NewServer(f.mux)
	defer s.Close()
	dir := t.TempDir()
	header := filepath.Join(dir, "header")
	if err := os.WriteFile(header, []byte("Authorization: Bearer "+f.token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, script := range blocks(t, "sh") {
		if !strings.Contains(script, generic.Format) {
			continue
		}
		ran++
		script = strings.ReplaceAll(script, "http://127.0.0.1:8080", s.URL)
		cmd := exec.CommandContext(t.Context(), "sh", "-c", script, "weight.sh", "70.5") //nolint:gosec // our own documentation
		cmd.Env = append(os.Environ(), "VITALSINK_URL="+s.URL, "VITALSINK_HEADER_FILE="+header)
		cmd.Env = append(cmd.Env, "TOKEN="+f.token)
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), strings.TrimSpace(stored)) {
			t.Errorf("got %s, %v", out, err)
		}
	}
	if ran != 2 {
		t.Errorf("ran %d commands", ran)
	}
	f.want(visible, "Kitchen scale weight 70.5", "Kitchen scale weight 71.4")
}

// spec: source-adapters/Generic upload format
func TestRepeatCorrectDelete(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.upload(200, weight("scale", "70", ""))
	f.upload(200, weight("scale", "70", ""))
	f.want(visible, "scale weight 70")
	f.want("SELECT count(*)::text FROM reading", "1")

	// Same start, so it is a correction. Another device with the same token is another source.
	f.upload(200, weight("scale", "71", ""))
	f.upload(200, weight("other scale", "80", ""))
	f.want(visible, "other scale weight 80", "scale weight 71")

	// With an id, the time can be corrected too. An older version changes nothing.
	at := func(start, updated string) string {
		return `{"format":"vitalsink-generic-1","source":"scale","readings":[{"id":"1","updated":"` + updated +
			`","metric":"body_fat","value":0.2,"unit":"fraction","start":"` + start + `"}]}`
	}
	f.upload(200, at("2026-06-01T07:00:00Z", "2026-06-01T08:00:00Z"))
	f.upload(200, at("2026-06-01T06:00:00Z", "2026-06-01T09:00:00Z"))
	f.upload(200, at("2026-06-01T07:00:00Z", "2026-06-01T08:00:00Z"))
	f.want(`SELECT concat_ws(' ', to_char(start_at AT TIME ZONE 'UTC', 'HH24:MI'), value) FROM reading r JOIN metric m ON m.id = r.metric_id
		WHERE m.name = 'body_fat' AND deleted_at IS NULL`, "06:00 20")

	// Ids count per type and source: deleting a workout "1" leaves the reading "1" alone.
	del := func(source, kind, id string) string {
		return `{"format":"vitalsink-generic-1","source":"` + source + `","deletions":[{"type":"` + kind + `","id":"` + id + `"}]}`
	}
	f.upload(200, del("scale", "workout", "1"))
	f.upload(200, del("other scale", "reading", "1"))
	f.upload(200, del("scale", "reading", "weight@2026-06-01T05:00:00Z"))
	f.want(visible, "other scale weight 80", "scale body_fat 20")
	f.upload(200, weight("scale", "72", ""))
	f.want(visible, "other scale weight 80", "scale body_fat 20", "scale weight 72")
}

// spec: source-adapters/Generic upload format
func TestInvalidMessageIsKeptAndRefused(t *testing.T) {
	t.Parallel()
	f := setup(t)
	got := f.upload(422, `{"format":"vitalsink-generic-1","source":"x","readings":[{"metric":"weight","value":"98765"}]}`)
	if got != `{"error":"must be a number","position":"readings[0].value"}`+"\n" {
		t.Errorf("got %s", got)
	}
	f.want(statuses, "failed 1")
	f.want(visible)
}

func TestIdempotencyKeyRepeatsTheAnswer(t *testing.T) {
	t.Parallel()
	f := setup(t)
	for range 2 {
		f.upload(200, weight("x", "70", ""), "Idempotency-Key", "k")
		f.upload(422, "{}", "Idempotency-Key", "bad")
	}
	f.want(statuses, "failed 1", "parsed 1") // each body once
	f.upload(409, weight("x", "71", ""), "Idempotency-Key", "k")
	f.upload(400, weight("x", "71", ""), "Idempotency-Key", strings.Repeat("k", 201))
	f.want(visible, "x weight 70")
}

func TestSizeAndCompression(t *testing.T) {
	t.Parallel()
	f := setup(t)
	pack := func(s string) string {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		if _, err := z.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	f.upload(200, pack(weight("x", "70", "")), "Content-Encoding", "gzip")
	f.upload(400, "no gzip", "Content-Encoding", "gzip")
	large := strings.Repeat(" ", generic.MaxBytes+1)
	for _, got := range []string{f.upload(413, large), f.upload(413, pack(large), "Content-Encoding", "gzip")} {
		if !strings.Contains(got, `"max_bytes":4194304`) {
			t.Errorf("the limit is missing: %s", got)
		}
	}
	f.want(statuses, "parsed 1")
}

func TestWrongTokenAndCode(t *testing.T) {
	t.Parallel()
	f := setup(t)
	good := f.token
	for _, token := range []string{"", "wrong"} {
		f.token = token
		f.upload(401, weight("x", "70", ""))
	}
	if w := f.post("/v1/generic/pair", `{"code":"ABCDE-FGHJK-LMNPQ"}`); w.Code != 401 {
		t.Errorf("wrong code: got %d", w.Code)
	}
	if w := f.post("/v1/generic/pair", `{"kode":"ABCDE-FGHJK-LMNPQ"}`); w.Code != 422 || !strings.Contains(w.Body.String(), `"position":"kode"`) {
		t.Errorf("wrong field: got %d %s", w.Code, w.Body)
	}
	f.want(statuses)
	f.token = good
	f.upload(200, weight("x", "70", ""))
}

func TestTemporaryFaultAsksForARetry(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.in.Pool.Close()
	w := f.post("/v1/generic/upload", weight("x", "70", ""))
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
}

// spec: source-adapters/Adapters are off by default
func TestDisabledAdapterDoesNotAnswer(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		enabled []string
		want    int
	}{{nil, http.StatusNotFound}, {[]string{"generic"}, http.StatusUnprocessableEntity}} {
		mux := http.NewServeMux()
		if err := adapters.Mount(mux, c.enabled, nil, nil); err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/generic/pair", strings.NewReader("{}")))
		if w.Code != c.want {
			t.Errorf("enabled %v: got %d, want %d", c.enabled, w.Code, c.want)
		}
	}
}

// ServeMux panics when two patterns clash.
func TestAddressesDoNotClashWithThePhoneApps(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	for _, pattern := range []string{
		"/api/", "GET /api/version", "POST /api/health-connect/batch",
		"/health", "/v1/capabilities", "/v1/pairing/redeem", "/v1/batches",
	} {
		mux.Handle(pattern, http.NotFoundHandler())
	}
	generic.Routes(mux, nil, nil)
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/generic/upload", nil)
	if _, pattern := mux.Handler(r); pattern != "POST /v1/generic/upload" {
		t.Errorf("got %q", pattern)
	}
}

// spec: source-adapters/Adapters are independent
func TestBrokenAdapterDoesNotStopTheOthers(t *testing.T) {
	t.Parallel()
	for name, broken := range map[string]func(ingest.Message) (ingest.Batch, error){
		"fails":  func(ingest.Message) (ingest.Batch, error) { return ingest.Batch{}, errors.New("new app version") },
		"panics": func(ingest.Message) (ingest.Batch, error) { panic("new app version") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			var tenant string
			if err := f.admin.QueryRow(t.Context(), "SELECT id::text FROM tenant").Scan(&tenant); err != nil {
				t.Fatal(err)
			}
			body := []byte(weight("phone", "70", ""))
			f.in.Parsers["broken"] = ingest.Parser{Version: "1", Parse: broken}
			if _, err := f.in.Receive(t.Context(), tenant, ingest.Message{Adapter: "broken", Kind: "upload", Body: body}); !errors.Is(err, ingest.ErrUnparseable) {
				t.Fatalf("got %v", err)
			}
			f.upload(200, weight("scale", "71", ""))
			f.want("SELECT concat_ws(' ', adapter, status) FROM raw_message ORDER BY 1", "broken failed", "generic parsed")
			f.want(visible, "scale weight 71")

			// The original is complete, so a repaired parser gets everything back.
			f.in.Parsers["broken"] = ingest.Parser{Version: "2", Parse: generic.Parser.Parse}
			if done, err := f.in.Replay(t.Context(), tenant, ingest.Filter{Status: "failed"}); err != nil || done.Parsed != 1 {
				t.Fatalf("got %+v, %v", done, err)
			}
			f.want(visible, "phone weight 70", "scale weight 71")
		})
	}
}
