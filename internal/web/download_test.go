package web

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/config"
)

// Some of everything, with a device that has a formula as its name.
const someData = `SELECT set_config('app.tenant_id', $person::text, false);
SELECT ensure_month(t, m) FROM unnest(ARRAY['raw_message', 'reading']) t, unnest(ARRAY['2026-06-01Z', '2026-10-01Z']::timestamptz[]) m;
INSERT INTO source (tenant_id, provider, device, app) VALUES ($person, 'generic', '=HYPERLINK("http://x","y")', '@app;=1+1');
INSERT INTO reading (tenant_id, source_id, metric_id, start_at, end_at, value, offset_minutes, record_id, record_version, deleted_at)
SELECT $person, s.id, m.id, at, at, value, minutes, 'r' || at, now(), deleted FROM source s, metric m, (VALUES
    ('2026-06-01 22:30Z'::timestamptz, -0.25::float8, NULL::int, NULL::timestamptz),
    ('2026-06-02 22:30Z', 0.5, -300, NULL),
    ('2026-10-25 00:30Z', 0.75, NULL, NULL), ('2026-10-25 01:30Z', 1, NULL, NULL),
    ('2026-06-04 22:30Z', 987654, NULL, now())) v (at, value, minutes, deleted)
WHERE s.tenant_id = $person AND s.app LIKE '@app%' AND m.name = 'skin_temperature_change';
INSERT INTO session (tenant_id, source_id, kind, activity, start_at, end_at, record_id, record_version, details, deleted_at)
SELECT $person, s.id, kind, activity, '2026-06-01 20:00Z'::timestamptz + n * interval '1 day', '2026-06-01 21:00Z'::timestamptz + n * interval '1 day', 's' || n, now(), details::jsonb, deleted
FROM source s, (VALUES (1, 'workout', '-2+3', '{"totals": {"distance_m": 5000, "avg_hr": "=1+1"}}', NULL::timestamptz),
    (2, 'sleep', NULL, '{"totals": {"asleep_s": 3000}}', NULL), (3, 'sleep', NULL, NULL, now())) v (n, kind, activity, details, deleted)
WHERE s.tenant_id = $person AND s.app LIKE '@app%';
INSERT INTO raw_message (tenant_id, received_at, adapter, kind, body, sha256)
SELECT $person, at, 'generic', '../../=evil', body, sha256(body) FROM (VALUES
    ('2026-06-01 23:59Z'::timestamptz, '{"device": "=evil"}'::bytea), ('2026-10-02 00:00Z', '\x7b7d00ff'::bytea)) v (at, body);
INSERT INTO credential (tenant_id, adapter, label, token_hash) VALUES ($person, 'generic', 'phone', sha256(uuidv7()::text::bytea));`

func unpack(t *testing.T, body string) map[string]string {
	t.Helper()
	z, err := zip.NewReader(strings.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r) // also compares the checksum
		if err != nil {
			t.Fatal(f.Name, err)
		}
		files[f.Name] = string(b)
	}
	return files
}

func rowsOf(t *testing.T, file string) [][]string {
	t.Helper()
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(file, "\ufeff"))).ReadAll()
	if err != nil || len(rows) == 0 {
		t.Fatal(len(rows), err)
	}
	return rows[1:]
}

// spec: web-app/Download your data
func TestDownload(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", yearOfData)
	s.run(t, "anna", someData)
	s.run(t, "ben", someData+`UPDATE source SET device = 'only-ben' WHERE tenant_id = $person;`)
	anna, ben := s.as(t, "anna"), s.as(t, "ben")

	anna.shows("/settings", "Download your data", "not encrypted")
	if r := s.browser(t).post("/settings/download", nil); r.Status != http.StatusSeeOther || r.Header.Get("Location") != "/login" {
		t.Errorf("not signed in: %d", r.Status)
	}
	if r := anna.send(http.MethodPost, "/settings/download", nil, http.Header{"Sec-Fetch-Site": {"cross-site"}}); r.Status != http.StatusForbidden {
		t.Errorf("another site: %d", r.Status)
	}

	r := anna.post("/settings/download", nil)
	if r.Status != http.StatusOK || r.Header.Get("Content-Type") != "application/zip" || r.Header.Get("Cache-Control") != "no-store" ||
		!strings.HasPrefix(r.Header.Get("Content-Disposition"), `attachment; filename="vitalsink-anna-20`) {
		t.Fatal(r.Status, r.Header)
	}
	files := unpack(t, r.Body)
	other := unpack(t, ben.post("/settings/download", nil).Body)
	if n := len(rowsOf(t, other["readings.csv"])); n != 4 || !strings.Contains(other["readings.csv"], "only-ben") {
		t.Errorf("ben has %d readings", n)
	}

	count := func(sql string) (n int) {
		t.Helper()
		if err := s.Admin.QueryRow(t.Context(), "SELECT count(*) FROM "+sql+" AND tenant_id = (SELECT id FROM tenant WHERE name = 'anna')").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for name, sql := range map[string]string{
		"daily-summaries.csv": "summary WHERE hour_at IS NULL", "readings.csv": "reading WHERE deleted_at IS NULL",
		"sleep.csv":    "session WHERE kind = 'sleep' AND deleted_at IS NULL",
		"workouts.csv": "session WHERE kind = 'workout' AND deleted_at IS NULL",
	} {
		if got, want := len(rowsOf(t, files[name])), count(sql); got != want || want == 0 {
			t.Errorf("%s has %d rows, the database %d", name, got, want)
		}
	}
	for kind, table := range map[string]string{"reading": "reading", "original": "raw_message", "session": "session", "stage": "session_stage", "summary": "summary"} {
		if got, want := strings.Count(files["complete.jsonl"], `{"kind":"`+kind+`",`), count(table+" WHERE true"); got != want || want == 0 {
			t.Errorf("%d lines of %s, the database has %d", got, kind, want)
		}
	}
	if !strings.Contains(files["complete.jsonl"], "987654") || strings.Contains(files["readings.csv"], "987654") {
		t.Error("a deleted reading belongs only into the complete file")
	}
	if !strings.HasSuffix(files["complete.jsonl"], "}}\n") || !strings.Contains(files["README.txt"], "Europe/Berlin") {
		t.Error("the end or the zone is missing")
	}

	// Local times, also of a device that was elsewhere and of the hour that comes twice.
	const evil = `'=HYPERLINK("http://x","y") / @app =1+1`
	var got []string
	for _, row := range rowsOf(t, files["readings.csv"]) {
		got = append(got, strings.Join(row, "|"))
	}
	const end = "|skin_temperature_change|"
	for i, want := range []string{
		"2026-06-02 00:30:00|2026-06-02 00:30:00|2026-06-01 22:30:00" + end + "-0.25|degC|" + evil,
		"2026-06-02 17:30:00|2026-06-02 17:30:00|2026-06-02 22:30:00" + end + "0.5|degC|" + evil,
		"2026-10-25 02:30:00|2026-10-25 02:30:00|2026-10-25 00:30:00" + end + "0.75|degC|" + evil,
		"2026-10-25 02:30:00|2026-10-25 02:30:00|2026-10-25 01:30:00" + end + "1|degC|" + evil,
	} {
		if i >= len(got) || got[i] != want {
			t.Errorf("reading %d: got %q, want %q", i, got[i:min(i+1, len(got))], want)
		}
	}
	for name, want := range map[string]string{
		"workouts.csv": "2026-06-02 22:00:00|2026-06-02 23:00:00|2026-06-02 20:00:00|'-2+3|60|5000|||||" + evil,
		"sleep.csv":    "2026-06-03 22:00:00|2026-06-03 23:00:00|2026-06-03 20:00:00|60|50|||||" + evil,
	} {
		found := false
		for _, row := range rowsOf(t, files[name]) {
			found = found || strings.Join(row, "|") == want
			for _, cell := range row {
				if cell != "" && strings.ContainsRune("=+@", rune(cell[0])) || strings.Contains(cell, ";") {
					t.Errorf("%s: cell %q", name, cell)
				}
			}
		}
		if !found {
			t.Errorf("%s lacks %q", name, want)
		}
	}

	// The originals, byte by byte. Only ids and dates are in their names.
	rows, err := s.Admin.Query(t.Context(), `SELECT 'originals/generic/_..__evil/' || (received_at AT TIME ZONE 'UTC')::date || '/' || id, body FROM raw_message
		WHERE tenant_id = (SELECT id FROM tenant WHERE name = 'anna') ORDER BY received_at`)
	if err != nil {
		t.Fatal(err)
	}
	var name string
	var body []byte
	endings := []string{".json", ".bin"}
	if _, err := pgx.ForEachRow(rows, []any{&name, &body}, func() error {
		if files[name+endings[0]] != string(body) {
			t.Errorf("%s differs", name+endings[0])
		}
		endings = endings[1:]
		return nil
	}); err != nil || len(endings) != 0 || len(files) != 8 {
		t.Error(err, endings, len(files))
	}

	// Nothing that gives access.
	var secrets []string
	if err := s.Admin.QueryRow(t.Context(), "SELECT array_agg(encode(token_hash, 'hex')) FROM credential").Scan(&secrets); err != nil || len(secrets) != 2 {
		t.Fatal(secrets, err)
	}
	c, err := pgx.Connect(t.Context(), s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(context.Background()) }()
	var more []string
	if err := c.QueryRow(t.Context(), "SELECT array_agg(password) || (SELECT array_agg(encode(token_hash, 'hex')) FROM web_session) FROM web_login").Scan(&more); err != nil || len(more) < 4 {
		t.Fatal(len(more), err)
	}
	for name, content := range files {
		for _, secret := range append(more, append(secrets, "token_hash", "pbkdf2", "only-ben", s.passwords["anna"])...) {
			raw, _ := hex.DecodeString(secret)
			if strings.Contains(content, secret) || len(raw) == 32 && bytes.Contains([]byte(content), raw) {
				t.Errorf("%s holds what it must not", name)
			}
		}
	}
}

// begin starts a download that stops in the middle until the returned function is called.
// Then it reads the first bytes.
func (s *site) begin(t *testing.T, b *browser, base string) (io.Reader, context.CancelFunc, func()) {
	t.Helper()
	c, err := pgx.Connect(t.Context(), s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec(t.Context(), "BEGIN; LOCK TABLE session_stage"); err != nil {
		t.Fatal(err)
	}
	release := func() { _ = c.Close(context.Background()) }
	t.Cleanup(release)
	ctx, cancel := context.WithCancel(t.Context())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/settings/download", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := b.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = res.Body.Close() })
	if res.StatusCode != http.StatusOK {
		t.Fatal(res.StatusCode)
	}
	return res.Body, cancel, release
}

// waiting is the condition for the query of a download that begin holds up.
const waiting = "FROM pg_stat_activity WHERE datname = current_database() AND usename = 'vitalsink_app' AND wait_event_type = 'Lock'"

func (s *site) queries(t *testing.T, want int) {
	t.Helper()
	c, err := pgx.Connect(t.Context(), s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(context.Background()) }()
	n := -1
	for range 100 {
		if err := c.QueryRow(t.Context(), "SELECT count(*) "+waiting).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%d downloads wait, want %d", n, want)
}

// spec: web-app/Download your data
func TestDownloadInterrupted(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", someData)
	anna, ben := s.as(t, "anna"), s.as(t, "ben")

	target, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewServer(httputil.NewSingleHostReverseProxy(target))
	t.Cleanup(proxy.Close)
	for _, base := range []string{s.URL, proxy.URL} {
		download, _, release := s.begin(t, anna, base)
		s.queries(t, 1)
		s.run(t, "anna", "SELECT pg_terminate_backend(pid) "+waiting)
		body, err := io.ReadAll(download)
		if err == nil || len(body) == 0 {
			t.Errorf("the browser got %d bytes and does not notice, %v", len(body), err)
		}
		if _, err := zip.NewReader(bytes.NewReader(body), int64(len(body))); err == nil {
			t.Error("half a file opens")
		}
		release()
	}

	_, cancel, release := s.begin(t, anna, s.URL)
	s.queries(t, 1)
	if r := anna.post("/settings/download", nil); r.Status != http.StatusConflict || !strings.Contains(r.Body, "already running") {
		t.Errorf("a second download: %d", r.Status)
	}
	cancel()
	s.queries(t, 0)
	release()
	for range 100 {
		if r := anna.post("/settings/download", nil); r.Status == http.StatusOK {
			unpack(t, r.Body)
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	unpack(t, ben.post("/settings/download", nil).Body)

	d := downloads{people: map[string]bool{}}
	if d.start("a") != "" || d.start("b") != "" || !strings.Contains(d.start("c"), "Other people") {
		t.Error("two at a time")
	}
	if d.end("a"); d.start("c") != "" {
		t.Error("a place is free again")
	}
}

// spec: web-app/Download your data
func TestDownloadLongerThanTheServerAllows(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", someData)
	anna := s.as(t, "anna")
	mux := http.NewServeMux()
	if err := Routes(mux, s.App, config.Config{}, nil, nil); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.ReadTimeout, srv.Config.WriteTimeout = 500*time.Millisecond, 500*time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)
	download, _, release := s.begin(t, anna, srv.URL)
	time.Sleep(1500 * time.Millisecond)
	release()
	body, err := io.ReadAll(download)
	if err != nil {
		t.Fatal(err)
	}
	unpack(t, string(body))
}
