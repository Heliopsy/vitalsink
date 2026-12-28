package cli_test

import (
	"archive/zip"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/heliopsy/vitalsink/internal/adapters"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

// spec: raw-archive/Replay
// spec: raw-archive/Originals stored first
// spec: health-data/Unknown data is kept
func TestReplayAndMessageStatus(t *testing.T) {
	d := testdb.New(t)
	t.Setenv("VITALSINK_ADMIN_URL", d.AdminURL)
	t.Setenv("VITALSINK_DATABASE_URL", d.AppURL)
	ok(t, "", "tenant", "add", "anna")
	if out := ok(t, "", "status"); !strings.Contains(out, "LAST MESSAGE") || strings.Contains(out, "UNKNOWN TYPE") {
		t.Fatalf("got %q", out)
	}

	var tenant string
	if err := testdb.Pool(t, d.AdminURL).QueryRow(t.Context(), "SELECT id::text FROM tenant").Scan(&tenant); err != nil {
		t.Fatal(err)
	}
	works := false
	adapters.Parsers["test"] = ingest.Parser{Version: "1", Parse: func(ingest.Message) (ingest.Batch, error) {
		if !works {
			return ingest.Batch{}, errors.New("not yet")
		}
		at := time.Date(2026, 3, 10, 8, 0, 0, 0, time.UTC)
		record := ingest.Record{Source: ingest.Source{Provider: "test"}, ID: "a", Version: at}
		return ingest.Batch{
			Readings: []ingest.Reading{
				{Record: record, Metric: "weight", Unit: "g", Value: 72500, Start: at, End: at},
				{Record: record, Metric: "weight", Unit: "g", Value: 72500, Start: at, End: at.Add(-time.Second)},
			},
			Unknown: map[string]int{"Mood": 2},
		}, nil
	}}
	t.Cleanup(func() { delete(adapters.Parsers, "test") })
	in := ingest.Ingester{Pool: testdb.Pool(t, d.AppURL), Parsers: adapters.Parsers}
	if _, err := in.Receive(t.Context(), tenant, ingest.Message{Adapter: "test", Kind: "x", Body: []byte("synthetic")}); !errors.Is(err, ingest.ErrUnparseable) {
		t.Fatal(err)
	}
	if out := ok(t, "", "status"); !regexp.MustCompile(`anna +test +2\d{3}-\S+Z +1 +0 +1 +0 +0 +\d+ B\n`).MatchString(out) {
		t.Fatalf("got %q", out)
	}

	works = true
	if out := ok(t, "", "replay", "anna", "--status", "parsed"); !strings.HasPrefix(out, "0 parsed") {
		t.Fatalf("got %q", out)
	}
	if out := ok(t, "", "replay", "anna", "--adapter", "test", "--status", "failed", "--from", "2026-01-31"); out != "1 parsed, 0 failed, 0 skipped without a parser\n" {
		t.Fatalf("got %q", out)
	}
	out := ok(t, "", "status")
	if !regexp.MustCompile(`anna +test +2\d{3}-\S+Z +1 +0 +0 +1 +0 +\d+ B\n`).MatchString(out) || !regexp.MustCompile(`anna +test +Mood +2\n`).MatchString(out) {
		t.Fatalf("got %q", out)
	}
	if strings.Contains(out, "72") {
		t.Fatal("status shows a value")
	}
}

func TestReplayErrors(t *testing.T) {
	d := testdb.New(t)
	t.Setenv("VITALSINK_ADMIN_URL", d.AdminURL)
	t.Setenv("VITALSINK_DATABASE_URL", "")
	ok(t, "", "tenant", "add", "anna")
	fails(t, "usage: vitalsink replay", "", "replay")
	fails(t, "unknown status", "", "replay", "anna", "--status", "lost")
	fails(t, "invalid time", "", "replay", "anna", "--from", "yesterday")
	fails(t, "no tenant named", "", "replay", "nobody")
	fails(t, "VITALSINK_DATABASE_URL is not set", "", "replay", "anna")
}

// spec: history-import/Import by command
func TestImportFile(t *testing.T) {
	d := testdb.New(t)
	t.Setenv("VITALSINK_ADMIN_URL", d.AdminURL)
	t.Setenv("VITALSINK_DATABASE_URL", d.AppURL)
	t.Setenv("VITALSINK_IMPORT_DIR", t.TempDir())
	ok(t, "", "tenant", "add", "anna")
	ok(t, "", "tenant", "add", "ben")
	var b strings.Builder
	z := zip.NewWriter(&b)
	w, err := z.Create("Takeout/Google Health/Physical Activity_GoogleData/Weight/weight.csv")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("timestamp,weight grams,data source\n2026-03-10T07:00:00Z,71400,App\nsoon,71400,App\n")); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "takeout.zip")
	if err := os.WriteFile(file, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	out := ok(t, "", "import", "anna", file)
	for _, want := range []string{"Google Takeout, ", "values found: 1\nnew: 1\n", "weight (time not clear)  1\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in %s", want, out)
		}
	}
	// The container gets the file as standard input.
	if out := ok(t, b.String(), "import", "anna", "-"); !strings.Contains(out, "values found: 1\nnew: 0\n") {
		t.Errorf("again: %s", out)
	}
	if left, _ := os.ReadDir(os.Getenv("VITALSINK_IMPORT_DIR")); len(left) != 0 {
		t.Errorf("%d files are left", len(left))
	}
	fails(t, "usage: vitalsink import", "", "import", "anna")
	fails(t, "no tenant named", "", "import", "nobody", file)
	fails(t, "not a complete ZIP file", "hello", "import", "anna", "-")
}
