package cli_test

import (
	"strings"
	"testing"

	"github.com/thereisnotime/vitalsink/internal/testdb"
)

// spec: operations/Encrypted backups
func TestStatusWarnsAboutBackups(t *testing.T) {
	d := testdb.New(t)
	t.Setenv("VITALSINK_ADMIN_URL", d.AdminURL)
	owner := testdb.Pool(t, d.OwnerURL)
	const old, failed = "no backup succeeded in the last 48 hours", "the last backup or its copy failed"
	for _, c := range []struct {
		name, set string
		want      []string
	}{
		{"never", "size_bytes = NULL", []string{old}},
		{"fresh", "last_success_at = now() - interval '47 hours', last_copy_at = now(), size_bytes = 1500", nil},
		{"copy failed", "last_error_at = now()", []string{failed}},
		{"works again", "last_success_at = now()", nil},
		{"too old", "last_success_at = now() - interval '49 hours', last_error_at = NULL", []string{old}},
		{"too old and failing", "last_error_at = now()", []string{old, failed}},
	} {
		if _, err := owner.Exec(t.Context(), "UPDATE backup_state SET "+c.set); err != nil {
			t.Fatal(err)
		}
		out := ok(t, "", "status")
		if strings.Count(out, "WARNING") != len(c.want) {
			t.Errorf("%s: got %q", c.name, out)
		}
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: %q is missing in %q", c.name, w, out)
			}
		}
	}
	if out := ok(t, "", "status"); !strings.Contains(out, "1.5 kB") {
		t.Errorf("got %q", out)
	}
}
