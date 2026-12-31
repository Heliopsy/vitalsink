package export

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/adapters"
	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/demo"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/retention"
	"github.com/heliopsy/vitalsink/internal/summary"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

// spec: tenancy/Tenant administration
func TestExportHoldsEverythingOfOneTenant(t *testing.T) {
	d := testdb.New(t)
	app, admin := testdb.Pool(t, d.AppURL), testdb.Pool(t, d.AdminURL)
	in := &ingest.Ingester{Pool: app, Parsers: adapters.Parsers}
	messages, err := demo.Messages(time.Now().Add(-24 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	tokens := map[string]string{}
	for i, name := range []string{"anna", "ben"} {
		if err := identity.CreateTenant(t.Context(), admin, name, "UTC"); err != nil {
			t.Fatal(err)
		}
		code, err := identity.CreateCode(t.Context(), admin, name, "generic", name+"'s phone")
		if err != nil {
			t.Fatal(err)
		}
		token, p, err := identity.Redeem(t.Context(), app, "generic", code)
		if err != nil {
			t.Fatal(err)
		}
		tokens[name] = token
		for _, m := range messages[:6+i] {
			if _, err := in.Receive(t.Context(), p.TenantID, ingest.Message{
				Adapter: "generic", DeviceID: p.DeviceID, Body: m.Body,
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := summary.Rebuild(t.Context(), app); err != nil {
		t.Fatal(err)
	}

	if _, err := testdb.Pool(t, d.OwnerURL).Exec(t.Context(), "INSERT INTO nickname (tenant_id, name) SELECT id, 'Nana' FROM tenant WHERE name = 'anna'"); err != nil {
		t.Fatal(err)
	}
	if _, err := testdb.Pool(t, d.OwnerURL).Exec(t.Context(), "INSERT INTO day_note (tenant_id, first_day, last_day, text) SELECT id, '2026-01-01', '2026-01-02', name || '''s note' FROM tenant"); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := Write(t.Context(), admin, "anna", &out); err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	lines, sum, original := 0, 0, ""
	s := bufio.NewScanner(&out)
	s.Buffer(nil, 64<<20)
	for s.Scan() {
		if strings.Contains(s.Text(), "ben's") || strings.Contains(s.Text(), tokens["anna"]) || strings.Contains(s.Text(), "token_hash") {
			t.Errorf("a line of kind %.20s holds what it must not", s.Text())
		}
		var l struct {
			Kind string
			Data struct {
				Lines int
				Body  string `json:"body_base64"`
			}
		}
		if err := json.Unmarshal(s.Bytes(), &l); err != nil {
			t.Fatal(err)
		}
		if l.Kind == "original" && original == "" {
			original = l.Data.Body
		}
		if l.Kind == "end" {
			sum = l.Data.Lines
			continue
		}
		got[l.Kind]++
		lines++
	}
	if s.Err() != nil || sum != lines {
		t.Errorf("%d lines, the end says %d, %v", lines, sum, s.Err())
	}
	if b, err := base64.StdEncoding.DecodeString(original); err != nil || !bytes.Equal(b, messages[0].Body) {
		t.Errorf("the first original differs, %v", err)
	}
	for kind, table := range map[string]string{
		"device": "credential", "source": "source", "original": "raw_message", "reading": "reading",
		"session": "session", "stage": "session_stage", "summary": "summary",
	} {
		var want int
		if err := admin.QueryRow(t.Context(), "SELECT count(*) FROM "+table+" WHERE tenant_id = (SELECT id FROM tenant WHERE name = 'anna')").Scan(&want); err != nil {
			t.Fatal(err)
		}
		if got[kind] != want || want == 0 {
			t.Errorf("%s: %d lines, %d rows", kind, got[kind], want)
		}
	}
	if got["nickname"] != 1 {
		t.Errorf("nickname: %d lines", got["nickname"])
	}
	if got["note"] != 1 {
		t.Errorf("note: %d lines", got["note"])
	}
	if err := Write(t.Context(), admin, "nobody", &out); err == nil {
		t.Error("an unknown name must fail")
	}
}

// spec: web-app/Download your data
func TestTextIsNoFormula(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "Pixel 9": "Pixel 9", "a=b": "a=b", "=1+1": "'=1+1", "+1": "'+1", "-1": "'-1", "@SUM(A1)": "'@SUM(A1)",
		" \t\r\n=1": "'=1", "\u00a0=1": "'=1", "x;=1": "x =1", "x\n=1": "x =1", "＝1": "'＝1", "\x00=1": "'=1",
	} {
		if got := text(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// received gives both people one readable and one broken message of every kind of every
// adapter, and one of an adapter and a kind that nobody knows any more. It returns the
// bodies of anna by folder.
func received(t *testing.T, d testdb.DB) (anna, ben string, want map[string][]string) {
	t.Helper()
	app, admin := testdb.Pool(t, d.AppURL), testdb.Pool(t, d.AdminURL)
	in := &ingest.Ingester{Pool: app, Parsers: adapters.Parsers}
	kinds := map[string][]string{"retired-adapter": {"../Old kind"}}
	for name := range adapters.Parsers {
		about := adapters.Originals[name]
		if about.Title == "" || about.Text == "" {
			t.Errorf("%s: a download does not explain it, add it to adapters.Originals", name)
		}
		kinds[name] = append(slices.Collect(maps.Keys(about.Kinds)), "kind-without-a-text")
	}
	want = map[string][]string{}
	ids := map[string]string{}
	for _, person := range []string{"anna", "ben"} {
		if err := identity.CreateTenant(t.Context(), admin, person, "UTC"); err != nil {
			t.Fatal(err)
		}
		id, err := identity.TenantID(t.Context(), admin, person)
		if err != nil {
			t.Fatal(err)
		}
		ids[person] = id
		for adapter, list := range kinds {
			for _, kind := range list {
				for _, body := range []string{
					fmt.Sprintf(`{"of": %q, "adapter": %q, "kind": %q}`, person, adapter, kind),
					person + " " + adapter + " " + kind + " \x00\xff",
				} {
					// Most cannot be read. They are data of the person all the same.
					_, _ = in.Receive(t.Context(), id, ingest.Message{Adapter: adapter, Kind: kind, Body: []byte(body)})
					if person == "anna" {
						want[folder(adapter, kind)] = append(want[folder(adapter, kind)], body)
					}
				}
			}
		}
	}
	return ids["anna"], ids["ben"], want
}

func archived(t *testing.T, d testdb.DB, tenant string) map[string]string {
	t.Helper()
	var out bytes.Buffer
	err := db.Snapshot(t.Context(), testdb.Pool(t, d.AppURL), tenant, func(tx pgx.Tx) error {
		return Archive(t.Context(), tx, tenant, "anna", time.UTC, &out)
	})
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name] = string(b)
	}
	return files
}

// A new adapter fails here until its originals are explained, and none can be left out.
//
// spec: web-app/Download your data
func TestArchiveHoldsEveryAdapterAndKind(t *testing.T) {
	d := testdb.New(t)
	anna, _, want := received(t, d)
	files := archived(t, d, anna)
	readme := files["README.txt"]
	got := map[string][]string{}
	for name, body := range files {
		if strings.Contains(body, "ben") {
			t.Errorf("%s holds something of ben", name)
		}
		if rest, ok := strings.CutPrefix(name, "originals/"); ok {
			p := strings.Split(rest, "/")
			if len(p) != 4 || strings.HasPrefix(p[0], ".") || strings.HasPrefix(p[1], ".") {
				t.Fatalf("odd name %q", name)
			}
			f := "originals/" + p[0] + "/" + p[1] + "/"
			got[f] = append(got[f], body)
			if id, _, _ := strings.Cut(p[3], "."); !strings.Contains(files["complete.jsonl"], id) {
				t.Errorf("complete.jsonl does not name %s", name)
			}
		}
	}
	for f, bodies := range want {
		slices.Sort(bodies)
		slices.Sort(got[f])
		if !slices.Equal(got[f], bodies) {
			t.Errorf("%s: got %q, want %q", f, got[f], bodies)
		}
		if !strings.Contains(readme, "  "+f+"\n") {
			t.Errorf("the text does not name %s", f)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d folders, want %d", len(got), len(want))
	}
	for name := range adapters.Parsers {
		about := adapters.Originals[name]
		for _, text := range append(slices.Collect(maps.Values(about.Kinds)), about.Title, about.Text) {
			if !strings.Contains(readme, text) {
				t.Errorf("%s: the text lacks %q", name, text)
			}
		}
	}
	if strings.Contains(files["complete.jsonl"], "body_base64") {
		t.Error("the originals are in the archive twice")
	}
	if !strings.Contains(readme, "keep everything") || strings.ContainsAny(readme, "{}") {
		t.Error("the text is not complete")
	}
}

// spec: web-app/Download your data
func TestArchiveSaysWhatRetentionDeleted(t *testing.T) {
	d := testdb.New(t)
	anna, ben, _ := received(t, d)
	owner := testdb.Pool(t, d.OwnerURL)
	for _, id := range []string{anna, ben} {
		days := "'2026-01-10', '2026-02-03'"
		if id == ben {
			days = "'2020-05-05'"
		}
		if _, err := owner.Exec(t.Context(), `WITH s AS (INSERT INTO source (tenant_id, provider, device, app) VALUES ('`+id+`', 'x', '', '') RETURNING id)
			INSERT INTO expired_day (tenant_id, source_id, metric_id, day) SELECT '`+id+`', s.id, m.id, day::date
			FROM s, metric m, unnest(ARRAY[`+days+`]) day WHERE m.name IN ('steps', 'weight')`); err != nil {
			t.Fatal(err)
		}
	}
	if err := retention.Set(t.Context(), testdb.Pool(t, d.AdminURL), "anna", retention.Policy{Originals: new(40), Readings: new(60)}); err != nil {
		t.Fatal(err)
	}
	files := archived(t, d, anna)
	cut := time.Now().AddDate(0, 0, -40).UTC().Format(time.DateOnly)
	for _, text := range []string{"originals after 40 days", "arrived before " + cut, "readings of 2 days between 2026-01-10 and 2026-02-03", "readings after 60 days"} {
		if !strings.Contains(files["README.txt"], text) {
			t.Errorf("the text lacks %q", text)
		}
	}
	if n := strings.Count(files["complete.jsonl"], `{"kind":"deleted-day"`); n != 4 {
		t.Errorf("%d deleted days, want 4", n)
	}
	if !strings.Contains(files["complete.jsonl"], `{"kind":"retention","data":{"original_days":40,"reading_days":60}}`) {
		t.Error("the setting is missing")
	}
}

// Each table with data of a person is in the export, or here with the reason why not.
//
// spec: tenancy/Tenant administration
func TestExportKnowsEveryTable(t *testing.T) {
	left := map[string]string{ //nolint:gosec // names of tables and reasons, no secrets
		"dirty_period": "work to do", "insight_part": "work to do", "kept_day": "work to do", "garmin_answer": "work to do",
		"expired_record": "ids only, against repeats", "deleted_record": "ids only, the originals and deleted_at say the same",
		"upload_answer": "our own answers", "garmin_run": "when Garmin was asked", "garmin_account": "state of the connection",
		"garmin_kind": "how far the history has been fetched", "changed_day": "work to do, for programs that read",
		"workout_heart_rate": "calculated from the curve of the session", "region_setting": "how pages look",
		"import_reminder": "when to ask for a new file", "alert_setting": "which messages are sent", "alert_state": "what was told already", "push_key": "access", "push_device": "access",
		"credential": "exported as device", "session_stage": "exported as stage",
		"pairing_code": "access", "garmin_key": "access", "web_login": "access", "web_session": "access",
	}
	d := testdb.New(t)
	rows, err := testdb.Pool(t, d.OwnerURL).Query(t.Context(), `SELECT c.relname FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid AND a.attname = 'tenant_id'
		WHERE c.relkind IN ('r', 'p') AND NOT c.relispartition AND c.relnamespace = 'public'::regnamespace`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(tables) < 10 {
		t.Fatal(tables, err)
	}
	sql := ""
	for _, p := range parts {
		sql += " " + p.sql
	}
	for _, table := range tables {
		if left[table] == "" && !strings.Contains(sql, " "+table+" ") {
			t.Errorf("%s is neither exported nor listed with a reason", table)
		}
	}
}

// spec: web-app/Download your data
func TestPiecesOfAMessage(t *testing.T) {
	fit := "\x0e\x10\x00\x00\x00\x00\x00\x00.FIT\x00\xff"
	for body, want := range map[string][]string{
		`{"a": 1}`:                    {".json"},
		`{"a": 1}` + "PK\x03\x04\x00": {".json", ".zip"},
		"{\"a\": 1}\n":                {".json"},
		`{"a": 1}` + fit:              {".json", ".fit"},
		"PK\x03\x04\x00":              {".zip"},
		fit:                           {".fit"},
		"{\"a\": 1}\n{\"a\": 2}\n":    {".txt"},
		"day,steps\n":                 {".txt"},
		"":                            {".txt"},
		`{"a": 1}` + "\x00\xff":       {".bin"},
	} {
		var endings []string
		all := ""
		for _, p := range pieces([]byte(body)) {
			endings = append(endings, p.ending)
			all += string(p.body)
		}
		if !slices.Equal(endings, want) || all != body {
			t.Errorf("%q: got %q", body, endings)
		}
	}
}

// The messages are larger together than what the process may use.
//
// spec: web-app/Download your data
func TestArchiveStreams(t *testing.T) {
	d := testdb.New(t)
	admin := testdb.Pool(t, d.AdminURL)
	if err := identity.CreateTenant(t.Context(), admin, "anna", "UTC"); err != nil {
		t.Fatal(err)
	}
	anna, err := identity.TenantID(t.Context(), admin, "anna")
	if err != nil {
		t.Fatal(err)
	}
	megabytes := 64
	if s := os.Getenv("VITALSINK_BENCH_MB"); s != "" {
		if megabytes, err = strconv.Atoi(s); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.EnsureMonths(t.Context(), testdb.Pool(t, d.AppURL), "raw_message", time.Now(), time.Now().Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := testdb.Pool(t, d.OwnerURL).Exec(t.Context(), `INSERT INTO raw_message (tenant_id, received_at, adapter, kind, body, sha256)
		SELECT $1, now() - n * interval '1 second', 'generic', 'upload', convert_to('"' || repeat(md5(n::text), 131072) || '"', 'UTF8'), sha256('x')
		FROM generate_series(1, $2::int / 4) n`, anna, megabytes); err != nil {
		t.Fatal(err)
	}
	out := &watched{}
	err = db.Snapshot(t.Context(), testdb.Pool(t, d.AppURL), anna, func(tx pgx.Tx) error {
		return Archive(t.Context(), tx, anna, "anna", time.UTC, out)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d MB of originals, %d MB sent, at most %d MB of memory in use", megabytes, out.sent>>20, out.peak>>20)
	if out.peak > 48<<20 {
		t.Error("the archive collects in memory")
	}
}

// watched counts what passes and looks at the memory now and then.
type watched struct {
	writes, sent int
	peak         uint64
}

func (w *watched) Write(b []byte) (int, error) {
	if w.writes++; w.writes%50 == 1 {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		w.peak = max(w.peak, m.HeapInuse)
	}
	w.sent += len(b)
	return len(b), nil
}
