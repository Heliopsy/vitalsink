package cli_test

import (
	"regexp"
	"testing"

	"github.com/thereisnotime/vitalsink/internal/testdb"
)

// spec: insights/Selectable insights
func TestInsightCommands(t *testing.T) {
	d := testdb.New(t)
	t.Setenv("VITALSINK_ADMIN_URL", d.AdminURL)
	ok(t, "", "tenant", "add", "anna")
	owner := testdb.Pool(t, d.OwnerURL)
	if _, err := owner.Exec(t.Context(), `INSERT INTO insight (tenant_id, name, subject, day, formula_version, result)
		SELECT id, n, 'x', '2026-06-01', 1, '{}' FROM tenant, unnest(ARRAY['links', 'trend']) n`); err != nil {
		t.Fatal(err)
	}
	shows := func(patterns ...string) {
		t.Helper()
		out := ok(t, "", "insights", "show", "anna")
		for _, p := range patterns {
			if !regexp.MustCompile(`(?m)^` + p + `$`).MatchString(out) {
				t.Errorf("no %q in %q", p, out)
			}
		}
	}
	shows(`links +on +1 +2026-06-01`, `normal_range +on +0 +-`, `sleep-target: 7 hours`, `max-heart-rate: not set.*`)
	ok(t, "", "insights", "set", "anna", "links", "off")
	ok(t, "", "insights", "set", "anna", "links", "off")
	ok(t, "", "insights", "set", "anna", "sleep-target", "7.75")
	ok(t, "", "insights", "set", "anna", "max-heart-rate", "185")
	shows(`links +off +0 +-`, `trend +on +1 +2026-06-01`, `sleep-target: 7.75 hours`, `max-heart-rate: 185 bpm`)
	ok(t, "", "insights", "set", "anna", "links", "on")
	ok(t, "", "insights", "set", "anna", "sleep-target", "default")
	ok(t, "", "insights", "set", "anna", "max-heart-rate", "unset")
	shows(`links +on +0 +-`, `sleep-target: 7 hours`, `max-heart-rate: not set.*`)

	fails(t, "unknown insight", "", "insights", "set", "anna", "mood", "on")
	fails(t, "use on or off", "", "insights", "set", "anna", "links", "maybe")
	for _, v := range []string{"2", "15", "NaN", "long"} {
		fails(t, "invalid sleep target", "", "insights", "set", "anna", "sleep-target", v)
	}
	for _, v := range []string{"99", "241", "high"} {
		fails(t, "invalid heart rate", "", "insights", "set", "anna", "max-heart-rate", v)
	}
	fails(t, "no tenant named", "", "insights", "show", "nobody")
	fails(t, "usage: vitalsink insights", "", "insights")
	fails(t, "usage: vitalsink insights set", "", "insights", "set", "anna", "links")
}
