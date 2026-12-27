package cli_test

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/thereisnotime/vitalsink/internal/db"
	"github.com/thereisnotime/vitalsink/internal/testdb"
)

// spec: summaries/Retention is opt-in
// spec: raw-archive/Originals kept by default
func TestRetentionCommands(t *testing.T) {
	d := testdb.New(t)
	t.Setenv("VITALSINK_ADMIN_URL", d.AdminURL)
	ok(t, "", "tenant", "add", "anna")
	owner, app := testdb.Pool(t, d.OwnerURL), testdb.Pool(t, d.AppURL)
	old := time.Date(2026, 3, 10, 8, 0, 0, 0, time.UTC)
	for _, table := range []string{"reading", "raw_message"} {
		if err := db.EnsureMonths(t.Context(), app, table, old, old.AddDate(0, 1, 0)); err != nil {
			t.Fatal(err)
		}
	}
	for _, sql := range []string{
		"INSERT INTO source (tenant_id, provider) SELECT id, 'test' FROM tenant",
		`INSERT INTO reading (tenant_id, source_id, metric_id, start_at, end_at, value, record_id, record_version)
			SELECT tenant_id, s.id, m.id, g, g, 7654321, 'r', g FROM source s, metric m, generate_series('2026-03-10 08:00Z', '2026-04-01 08:00Z', interval '1 day') g
			WHERE m.name IN ('steps', 'weight')`,
		`INSERT INTO raw_message (tenant_id, received_at, adapter, kind, body, sha256, status, rejected)
			SELECT id, '2026-04-02 08:00Z', 'test', 'x', '{}', sha256('{}'), s, 1 FROM tenant, unnest('{parsed,parsed,failed,stored}'::text[]) s`,
	} {
		if _, err := owner.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	ok(t, "", "summary", "set", "anna", "weight", "none")

	has := func(out string, lines ...string) {
		t.Helper()
		for _, line := range lines {
			if !regexp.MustCompile("(?m)^" + line + "$").MatchString(out) {
				t.Errorf("no line %q in:\n%s", line, out)
			}
		}
		if strings.Contains(out, "7654321") {
			t.Error("a value is shown")
		}
	}
	forever := []string{`originals +forever +0 +- +-`, `readings +forever +0 +- +-`}
	has(ok(t, "", "retention", "show", "anna"), forever...)

	set := []string{"retention", "set", "anna", "--readings", "60", "--originals", "90"}
	fails(t, "nothing was changed", "ben\n", set...)
	fails(t, "nothing was changed", "", set...)
	fails(t, "nothing was changed", "anna\n", append(set, "--confirm", "ben")...)
	has(ok(t, "", "retention", "show", "anna"), forever...)

	due := []string{
		`originals +90 days +2 +2026-04-02 +2026-04-02`, `readings +60 days +23 +2026-03-10 +2026-04-01`,
		`2 waiting or failed originals of that age stay.*`, `2 of the originals due contain items.*`, `23 readings of that age stay.*`,
	}
	out := ok(t, "anna\n", set...)
	has(out, due...)
	has(out, `Deleted originals can no longer be replayed.*`, `Type the tenant name to confirm: anna keeps originals 90 days and readings 60 days.`)
	has(ok(t, "", "retention", "show", "anna"), due...)

	// Longer or off needs no name, shorter does. What is not named stays.
	out = ok(t, "", "retention", "set", "anna", "--originals", "off")
	has(out, `anna keeps originals forever and readings 60 days\.`, `Data that was already deleted does not come back\.`)
	ok(t, "", "retention", "set", "anna", "--readings", "61")
	fails(t, "nothing was changed", "", "retention", "set", "anna", "--readings", "60")
	has(ok(t, "", "retention", "set", "anna", "--readings", "30", "--confirm", "anna"), `anna keeps originals forever and readings 30 days\.`)

	if _, err := owner.Exec(t.Context(), `INSERT INTO kept_day SELECT r.tenant_id, source_id, metric_id, start_at::date, 1, 'no summary enabled'
		FROM reading r JOIN metric m ON m.id = metric_id WHERE m.name = 'weight'`); err != nil {
		t.Fatal(err)
	}
	has(ok(t, "", "status"), `TENANT +OLD READINGS KEPT .*`, `anna +weight +\d+ +23 +23 +2026-03-10 +2026-04-01 +no summary enabled`)
	ok(t, "", "retention", "set", "anna", "--readings", "off")
	if out := ok(t, "", "status"); strings.Contains(out, "OLD READINGS KEPT") {
		t.Errorf("got %q", out)
	}

	for _, period := range []string{"29", "0", "-1", "36501", "3 months", "1e3"} {
		fails(t, "invalid period", "", "retention", "set", "anna", "--readings", period)
	}
	fails(t, "no tenant named", "", "retention", "show", "nobody")
	fails(t, "no tenant named", "", "retention", "set", "nobody", "--readings", "off")
	for _, args := range [][]string{{"retention"}, {"retention", "delete"}, {"retention", "show"}, {"retention", "set", "anna"}} {
		fails(t, "usage: vitalsink retention", "", args...)
	}
}
