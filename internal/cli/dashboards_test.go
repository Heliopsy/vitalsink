package cli_test

import (
	"strings"
	"testing"

	"github.com/thereisnotime/vitalsink/internal/testdb"
)

// The tenant is what matters. A Grafana that is down only delays the dashboards.
//
// spec: dashboards/Ready dashboards
func TestTenantCommandsWithoutGrafana(t *testing.T) {
	t.Setenv("VITALSINK_ADMIN_URL", testdb.New(t).AdminURL)
	t.Setenv("VITALSINK_GRAFANA_URL", "http://127.0.0.1:1")
	t.Setenv("VITALSINK_GRAFANA_PASSWORD", "hunter2")
	for _, args := range [][]string{{"tenant", "add", "anna"}, {"tenant", "delete", "--confirm", "anna", "anna"}} {
		out := ok(t, "", args...)
		if !strings.Contains(out, "cannot reach Grafana") || !strings.Contains(out, "run: dashboards sync") || strings.Contains(out, "hunter2") {
			t.Errorf("%v: got %q", args, out)
		}
	}
	fails(t, "cannot reach Grafana", "", "dashboards", "sync")
	fails(t, "cannot reach Grafana", "", "dashboards", "password", "anna")
	fails(t, "usage: vitalsink dashboards", "", "dashboards")
	fails(t, "unknown command", "", "dashboards", "x")
	t.Setenv("VITALSINK_GRAFANA_URL", "")
	fails(t, "VITALSINK_GRAFANA_URL is not set", "", "dashboards", "sync")
}
