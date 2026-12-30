package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/heliopsy/vitalsink/internal/config"
)

func slotsOf(s string) (out []goalSlot) {
	for _, c := range s {
		slot := goalSlot{class: map[rune]string{'y': "yes", 'n': "no", '-': "off", 'o': "open"}[c]}
		slot.some = c == 'y' || c == 'n'
		out = append(out, slot)
	}
	return out
}

// spec: personal-goals/Streaks
func TestRowsOfGoals(t *testing.T) {
	t.Parallel()
	for _, x := range []struct {
		slots          string // today first
		now, most, end int
	}{
		{"yyyn", 3, 3, -1},
		{"oyyn", 2, 2, -1},
		{"nyyyy", 0, 4, -1},
		{"oy-yyy", 1, 3, 2},
		{"o-yyn", 0, 2, 1},
		{"o--yy", 0, 2, -1},
		{"yyy", 3, 3, -1},
		{"o---", 0, 0, -1},
		{"", 0, 0, -1},
	} {
		if now, most, end := rows(slotsOf(x.slots)); now != x.now || most != x.most || end != x.end {
			t.Errorf("%s: %d %d %d", x.slots, now, most, end)
		}
	}
}

func setAGoal(b *browser, kind, value string) answer {
	return b.post("/goals", url.Values{"kind": {kind}, "value": {value}})
}

// spec: personal-goals/Own goals
// spec: personal-goals/No pressure
func TestOwnGoals(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", `INSERT INTO source (tenant_id, provider, device) VALUES ($person, 'test', 'Watch A');
		INSERT INTO summary (tenant_id, source_id, metric_id, day, count, sum, min, max)
		SELECT $person, o.id, m.id, (now() AT TIME ZONE 'Europe/Berlin')::date - n, 1, v, v, v FROM source o, metric m, generate_series(0, 40) n,
			LATERAL (SELECT CASE m.name WHEN 'steps' THEN CASE WHEN n = 0 THEN 2000 WHEN n = 4 THEN 3000 ELSE 9000 END WHEN 'step_goal' THEN 7777 WHEN 'weight' THEN 90 - (40 - n) * 0.1 END v) x
		WHERE m.name IN ('steps', 'step_goal', 'weight') AND o.tenant_id = $person;
		INSERT INTO session (tenant_id, source_id, kind, activity, start_at, end_at, record_id, record_version)
		SELECT $person, id, 'workout', 'running', x.at + n * interval '1 minute', x.at + n * interval '1 minute' + interval '20 seconds', 'w' || n, now() FROM source, generate_series(1, 2) n, (SELECT date_trunc('day', now(), 'Europe/Berlin') AS at) x WHERE tenant_id = $person`)
	anna, ben := s.as(t, "anna"), s.as(t, "ben")

	contains(t, anna.get("/goals").Body, "Set your first goal", "Steps each day", "Weight to reach, in kg")
	if strings.Contains(anna.get("/").Body, "Your goals") {
		t.Error("a goal that nobody set")
	}
	contains(t, anna.get("/").Body, "7,777")

	for kind, value := range map[string]string{"steps": "8000", "workouts": "3", "weight": "80,5", "active": "150", "sleep": "7.5"} {
		if r := setAGoal(anna, kind, value); r.Header.Get("Location") != "/goals?done=saved#"+kind {
			t.Fatalf("%s: %d %s", kind, r.Status, r.Header.Get("Location"))
		}
	}
	for _, page := range []string{"/", "/goals"} {
		anna.shows(page, "2,000 steps", "Goal: 8,000 steps a day", "2 workouts this week", "Goal: 3 workouts a week", "Goal: 150 min a week", "No data in the last 11 weeks.", "Goal: 80.5 kg")
	}
	// Day 4 missed it, and today still goes on.
	anna.shows("/goals", "Reached in 26 of the last 27 days with data.", "In a row now: 3. Longest in a year: 36 days.")
	contains(t, anna.get("/activity").Body, "Your goal", "Step goal of the watch")
	contains(t, anna.get("/goals").Body, `value="80.5"`, `value="7.5"`)
	s.want(t, "450", "SELECT sleep_target_minutes FROM insight_setting")

	// Somebody else has none of it.
	contains(t, ben.get("/goals").Body, "Set your first goal")

	// Pounds are for typing and reading only.
	anna.post("/settings/region", chosen("units=us"))
	contains(t, anna.get("/goals").Body, "Weight to reach, in lb")
	setAGoal(anna, "weight", "176")
	s.want(t, "79.8", "SELECT round(value::numeric, 1) FROM goal WHERE kind = 'weight'")

	for _, x := range [][2]string{{"steps", "1"}, {"steps", "8000.5"}, {"steps", "NaN"}, {"steps", ""}, {"sleep", "20"}, {"weight", "1e9"}, {"active", "-5"}, {"mood", "5"}, {"workouts", "<b>"}} {
		r := setAGoal(anna, x[0], x[1])
		if r.Status != http.StatusUnprocessableEntity || strings.Contains(r.Body, `value="<b>`) {
			t.Errorf("%v: %d", x, r.Status)
		}
	}
	for _, kind := range []string{"steps", "workouts", "weight", "active", "sleep"} {
		anna.post("/goals/off", url.Values{"kind": {kind}})
	}
	contains(t, anna.get("/goals").Body, "Set your first goal")
	s.want(t, "0", "SELECT count(*) FROM insight_setting WHERE sleep_target_minutes IS NOT NULL")
}

// spec: personal-goals/Suggested goals
func TestSuggestedGoals(t *testing.T) {
	t.Parallel()
	for _, x := range []struct {
		kind        string
		usual, want float64
	}{
		{"sleep", 380, 420}, {"sleep", 420, 420}, {"sleep", 463, 465}, {"sleep", 700, 540},
		{"steps", 0, 1000}, {"steps", 7300, 8000}, {"steps", 12100, 12000},
		{"active", 0, 30}, {"active", 62, 90}, {"active", 140, 150}, {"active", 313, 310},
		{"workouts", 0, 1}, {"workouts", 2.5, 3}, {"workouts", 5, 5},
	} {
		if got, why := suggested(x.kind, x.usual); got != x.want || why == "" {
			t.Errorf("%s %g: %g", x.kind, x.usual, got)
		}
	}

	s := newSite(t, config.Config{})
	const some = `INSERT INTO source (tenant_id, provider, device) VALUES ($person, 'test', 'Watch A');
		INSERT INTO summary (tenant_id, source_id, metric_id, day, count, sum, min, max)
		SELECT $person, o.id, m.id, (now() AT TIME ZONE 'Europe/Berlin')::date - n, 1, 7300, 7300, 7300 FROM source o, metric m, generate_series(1, %d) n WHERE m.name = 'steps' AND o.tenant_id = $person`
	s.run(t, "anna", fmt.Sprintf(some, 14))
	s.run(t, "ben", fmt.Sprintf(some, 13))
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	if strings.Contains(ben.get("/goals").Body, "Suggested:") {
		t.Error("a suggestion from 13 days")
	}
	page := anna.shows("/goals", "Suggested: 8,000 steps a day", "You usually have 7,300 steps a day. This is a little more.")
	if n := strings.Count(page, "Suggested:"); n != 1 {
		t.Errorf("%d suggestions", n)
	}
	s.want(t, "0", "SELECT count(*) FROM goal")
	setAGoal(anna, "steps", "8000")
	if strings.Contains(anna.shows("/goals", "Goal: 8,000 steps a day"), "Suggested:") {
		t.Error("the goal that is set is suggested")
	}
	setAGoal(anna, "steps", "9000")
	anna.shows("/goals", "Suggested: 8,000 steps a day")
}

// spec: personal-goals/Goals change from a day on
func TestGoalsKeepThePast(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", `INSERT INTO source (tenant_id, provider, device) VALUES ($person, 'test', 'Watch A');
		INSERT INTO summary (tenant_id, source_id, metric_id, day, count, sum, min, max)
		SELECT $person, o.id, m.id, (now() AT TIME ZONE 'Europe/Berlin')::date - n, 1, 6000, 6000, 6000 FROM source o, metric m, generate_series(1, 20) n WHERE m.name = 'steps' AND n <> 6 AND o.tenant_id = $person;
		INSERT INTO goal VALUES ($person, 'steps', (now() AT TIME ZONE 'Europe/Berlin')::date - 10, 5000)`)
	anna := s.as(t, "anna")
	anna.shows("/goals", "Goal: 5,000 steps a day", "Reached in 19 of the last 19 days with data.", "In a row now: 5. Longest in a year: 14 days.", "because there was no data on ")
	setAGoal(anna, "steps", "9000")
	anna.shows("/goals", "None yet today", "Goal: 9,000 steps a day", "Reached in 19 of the last 19 days with data.", "In a row now: 5.")
	setAGoal(anna, "steps", "9500")
	s.want(t, "2", "SELECT count(*) FROM goal")

	// A sleep target from before the goals counts for the nights before.
	s.run(t, "anna", "INSERT INTO insight_setting (tenant_id, sleep_target_minutes) VALUES ($person, 420)")
	anna.shows("/goals", "Goal: 7 h a night")
	setAGoal(anna, "sleep", "8")
	s.want(t, "420 480", "SELECT string_agg(value::text, ' ' ORDER BY first_day) FROM goal WHERE kind = 'sleep'")
	anna.post("/goals/off", url.Values{"kind": {"sleep"}})
	contains(t, anna.get("/goals").Body, "Hours each night")
	if strings.Contains(anna.get("/").Body, "a night</p>") {
		t.Error("a goal that is off is on Today")
	}
}
