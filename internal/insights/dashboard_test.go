package insights

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// Runs every query of the dashboard, with the macros and variables of Grafana filled in.
func TestDashboardQueries(t *testing.T) {
	p := setup(t)
	s := p.source("watch")
	for i, metric := range []string{"resting_heart_rate", "sleep_duration", "steps", "weight"} {
		v := noise(uint64(i+1), 120, 400, 5)
		for d := range v {
			v[d] += float64(d) * float64(i%2)
		}
		v[100] = 900
		p.daily(s, metric, yesterday, v)
	}
	p.daily(s, "stress", yesterday, noise(9, 5, 30, 3))
	for d := range 60 {
		p.session(s, "sleep", now.AddDate(0, 0, d-60).Add(-12*time.Hour), 8*time.Hour, nil)
		p.session(s, "workout", now.AddDate(0, 0, d-60), 20*time.Minute, curve(150, 170))
	}
	rate := 190
	if err := SetMaxHeartRate(t.Context(), p.admin, p.name, &rate); err != nil {
		t.Fatal(err)
	}
	p.run()

	body, err := os.ReadFile("../../deploy/grafana/dashboards/insights.json")
	if err != nil {
		t.Fatal(err)
	}
	var board struct {
		UID        string
		Templating struct {
			List []struct{ Type, Query string }
		}
		Panels []struct {
			Title      string
			Datasource struct{ UID string }
			Targets    []struct{ RawSQL string }
		}
	}
	if err := json.Unmarshal(body, &board); err != nil {
		t.Fatal(err)
	}
	count := func(title, sql string) {
		t.Helper()
		for strings.Contains(sql, "$__timeFilter(") {
			before, rest, _ := strings.Cut(sql, "$__timeFilter(")
			column, after, _ := strings.Cut(rest, ")")
			sql = before + column + " BETWEEN '2026-01-01T00:00:00Z' AND '2026-12-31T00:00:00Z'" + after
		}
		sql = strings.NewReplacer("${metric:sqlstring}", "'resting_heart_rate'", "$window", "90").Replace(sql)
		if n := len(p.query(sql)); n == 0 {
			t.Errorf("%s: no rows", title)
		}
	}
	queries := 0
	for _, v := range board.Templating.List {
		if v.Type == "query" {
			count("variable", v.Query)
		}
	}
	for _, panel := range board.Panels {
		for _, target := range panel.Targets {
			queries++
			count(panel.Title, target.RawSQL)
			if panel.Datasource.UID != "vitalsink" {
				t.Errorf("%s: data source %q", panel.Title, panel.Datasource.UID)
			}
		}
	}
	if board.UID != "insights" || queries != 10 {
		t.Errorf("uid %q with %d queries", board.UID, queries)
	}
}
