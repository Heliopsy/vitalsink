package cli_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/thereisnotime/vitalsink/internal/testdb"
)

// spec: source-priority/Changeable order
// spec: summaries/Configurable summaries
func TestSummaryCommands(t *testing.T) {
	d := testdb.New(t)
	t.Setenv("VITALSINK_ADMIN_URL", d.AdminURL)
	ok(t, "", "tenant", "add", "anna")
	owner := testdb.Pool(t, d.OwnerURL)
	if _, err := owner.Exec(t.Context(), `INSERT INTO source (tenant_id, id, provider, device) OVERRIDING SYSTEM VALUE
		SELECT id, n, 'test', d FROM tenant, (VALUES (1, 'phone'), (2, E'wat\x1bch')) v (n, d)`); err != nil {
		t.Fatal(err)
	}
	if out := ok(t, "", "summary", "show", "anna"); !regexp.MustCompile(`(?m)^weight +both$`).MatchString(out) {
		t.Errorf("got %q", out)
	}
	for _, s := range []string{"hourly", "daily", "none", "both"} {
		ok(t, "", "summary", "set", "anna", "weight", s)
		if out := ok(t, "", "summary", "show", "anna"); !regexp.MustCompile(`(?m)^weight +` + s + `$`).MatchString(out) {
			t.Errorf("%s: got %q", s, out)
		}
	}
	fails(t, "unknown setting", "", "summary", "set", "anna", "weight", "weekly")
	fails(t, "unknown metric", "", "summary", "set", "anna", "mood", "daily")
	fails(t, "no tenant named", "", "summary", "show", "nobody")

	order := func(args ...string) string {
		var ids []string
		for _, line := range strings.Split(strings.TrimSpace(ok(t, "", args...)), "\n")[1:] {
			ids = append(ids, strings.Join(strings.Fields(line), " "))
		}
		return strings.Join(ids, ", ")
	}
	for _, c := range []struct{ got, want string }{
		{order("priority", "show", "anna", "steps"), "1 default test phone, 2 default test wat?ch"},
		{order("priority", "set", "anna", "steps", "2"), "2 1 test wat?ch, 1 default test phone"},
		{order("priority", "set", "anna", "steps", "1,2"), "1 1 test phone, 2 2 test wat?ch"},
		{order("priority", "show", "anna", "weight"), "1 default test phone, 2 default test wat?ch"},
		{order("priority", "set", "anna", "steps", "default"), "1 default test phone, 2 default test wat?ch"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
	fails(t, "named twice", "", "priority", "set", "anna", "steps", "2,2")
	fails(t, "does not have all", "", "priority", "set", "anna", "steps", "2,77")
	fails(t, "source ids like", "", "priority", "set", "anna", "steps", "watch")
	for _, args := range [][]string{{"summary"}, {"summary", "set", "anna"}, {"priority", "list"}, {"priority", "show", "anna"}} {
		fails(t, "usage: vitalsink "+args[0], "", args...)
	}
}
