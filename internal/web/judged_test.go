package web

import (
	"strings"
	"testing"
	"time"

	"github.com/heliopsy/vitalsink/internal/config"
)

// spec: web-app/Scores, goals and ranges of the device
func TestWhatTheDeviceJudged(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", yearOfData)
	anna := s.as(t, "anna")
	day := func(ago int) string { return time.Now().In(berlin(t)).AddDate(0, 0, -ago).Format(time.DateOnly) }
	for address, texts := range map[string][]string{
		"/":                     {"Body Battery", "After waking up", "Goal 8,000"},
		"/heart":                {"HRV over 7 nights", "Garmin&#39;s range for you", "in the range", "Fitness age", "Garmin&#39;s own estimate"},
		"/sleep":                {"Sleep and sleep need", "Needed, according to Garmin", "needed on average"},
		"/activity":             {"Goal 8,000", "Step goal reached on", "of 27 days", "Garmin&#39;s weekly goal reached in", "Sitting time"},
		"/body":                 {"Body Battery", "Garmin&#39;s own score", "Stress over the day", "Medium", "of stress a day on average", "BMI"},
		"/body?days=365":        {"Body Battery", "Stress over the day"},
		"/activity?days=all":    {"Step goal reached on", "Sitting time"},
		"/" + "?day=" + day(20): {"Body Battery", "that day"},
	} {
		anna.shows(address, texts...)
	}
	// A shared picture takes the words before the comma, so there must be no day in them.
	anna.shows("/heart", "the latest value, in the range on ")
	// A period that is over counts its own days, all of them.
	page := anna.shows("/activity?from="+day(38)+"&to="+day(25), "Step goal reached on", "of 14 days")
	if !strings.Contains(page, "full week") {
		t.Error("two weeks hold at least one full one")
	}
}

// spec: web-app/Scores, goals and ranges of the device
func TestNothingJudgedNothingShown(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", yearOfData+`DELETE FROM summary WHERE tenant_id = $person AND metric_id IN (SELECT id FROM metric
		WHERE name ~ '^(body_battery|stress_|hrv_week|hrv_range|sleep_need|step_goal|intensity_goal|sedentary|fitness_age|bmi)');
		DELETE FROM insight_setting WHERE tenant_id = $person;`)
	anna := s.as(t, "anna")
	for _, address := range []string{"/", "/heart", "/sleep", "/activity", "/body"} {
		// The menu and the style of the page Goals are always there.
		page := strings.NewReplacer(">Goals<", "><", `"/goals"`, "", "goals.css", "").Replace(anna.shows(address))
		for _, text := range []string{"Garmin&#39;s", "according to Garmin", "Body Battery", "goal", "Goal", "Sitting", "Fitness age", "BMI", "NaN"} {
			if strings.Contains(page, text) {
				t.Errorf("%s has %q without data", address, text)
			}
		}
	}
}

// Real days have gaps: a value without its range, a goal that moves, a high without a low.
//
// spec: web-app/Scores, goals and ranges of the device
func TestPartsOfWhatTheDeviceJudged(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", `SELECT set_config('app.tenant_id', $person::text, false);
		INSERT INTO source (tenant_id, provider) VALUES ($person, 'garmin');
		INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count)
		SELECT $person, s.id, m.id, (now() AT TIME ZONE 'Europe/Berlin')::date - n, v, v, v, 1 FROM source s, (VALUES
			('hrv_week', 1, 40), ('hrv_range_low', 2, 44), ('hrv_range_high', 2, 60), ('hrv_week', 2, 39),
			('steps', 1, 9000), ('step_goal', 1, 8500), ('steps', 2, 5000), ('step_goal', 2, 8400), ('steps', 0, 10), ('step_goal', 0, 8600),
			('body_battery_highest', 1, 80), ('body_battery_wake', 1, 78), ('stress_high', 1, 0), ('sleep_need', 1, 480)) x (name, n, v)
		JOIN metric m USING (name) WHERE s.tenant_id = $person;`)
	anna := s.as(t, "anna")
	anna.shows("/heart", "has not set a range for you yet")
	if page := anna.shows("/activity", "Step goal reached on 1 of 2 days."); strings.Contains(page, "Goal 8") {
		t.Error("a goal that moves has no single line")
	}
	if page := anna.shows("/body"); strings.Contains(page, "NaN") || strings.Contains(page, "Lowest to highest") {
		t.Error("a highest value without a lowest one is no range")
	}
	if page := anna.shows("/sleep"); strings.Contains(page, "sleep need") {
		t.Error("compares with a night that is not there")
	}
}

// spec: web-app/VO2 max on the heart page
func TestAverageOnlyWithoutHoles(t *testing.T) {
	for _, x := range []struct {
		every, first, series int
	}{
		{1, 0, 2}, {2, 0, 2}, {2, 15, 2}, // daily, every other day, and a scale that is new
		{4, 0, 1}, {5, 0, 1}, {6, 0, 1}, // loose dashes
	} {
		l := loaded{daily: map[string]days{"vo2_max": {}}}
		l.daily["vo2_max"][-31], l.daily["vo2_max"][-33] = figure{Value: 45}, figure{Value: 45} // before the period
		for i := range 30 {
			l.from = append(l.from, i-29)
			if i >= x.first && (i-x.first)%x.every == 0 {
				l.daily["vo2_max"][i-29] = figure{Value: 45}
			}
		}
		if got := len(l.smoothed("vo2_max")); got != x.series {
			t.Errorf("a value every %d days: %d series", x.every, got)
		}
	}
}

// What only the file of Garmin has: small cards, and the stages of a night of which the key gave the sums.
//
// spec: history-import/Undescribed data of Garmin
// spec: web-app/Scores, goals and ranges of the device
func TestFromTheFileOfGarmin(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", `SELECT set_config('app.tenant_id', $person::text, false);
		INSERT INTO source (tenant_id, provider) VALUES ($person, 'garmin'), ($person, 'garmin_export'), ($person, 'health-connect');
		INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count)
		SELECT $person, s.id, m.id, (now() AT TIME ZONE 'Europe/Berlin')::date - n, v, v, v, 1 FROM source s, (VALUES
			('race_time_5k', 1, 24.5), ('race_time_marathon', 1, 230.25), ('recovery_time', 1, 90), ('resting_energy', 1, 1700), ('bone_mass', 1, 3.1), ('height', 1, 1.75)) x (name, n, v)
		JOIN metric m USING (name) WHERE s.tenant_id = $person AND s.provider = 'garmin_export';
		INSERT INTO session (tenant_id, source_id, kind, start_at, end_at, record_id, record_version, details)
		SELECT $person, s.id, 'sleep', d + interval '1 hour' + late, d + interval '7 hours', 'n', now(), '{"totals":{"asleep_s":21600,"deep_s":7200,"light_s":14400}}'
		FROM source s JOIN (VALUES ('garmin', interval '0'), ('garmin_export', interval '0'), ('health-connect', interval '20 minutes')) x (provider, late) USING (provider),
			(SELECT date_trunc('day', now(), 'Europe/Berlin') AS d) y WHERE s.tenant_id = $person;
		INSERT INTO session_stage (tenant_id, session_id, start_at, end_at, stage, record_version)
		SELECT $person, e.id, e.start_at + a * interval '1 hour', e.start_at + b * interval '1 hour', stage, now()
		FROM session e JOIN source s ON s.id = e.source_id, (VALUES (0, 2, 'deep'), (2, 6, 'light')) x (a, b, stage)
		WHERE e.tenant_id = $person AND s.provider = 'garmin_export';
		INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
		SELECT $person, s.id, m.id, (now() AT TIME ZONE 'Europe/Berlin')::date, 360, 1 FROM source s, metric m WHERE m.name = 'sleep_duration' AND s.tenant_id = $person;`)
	anna := s.as(t, "anna")
	anna.shows("/activity", "Also measured", "5 km forecast", "24:30", "3:50:15", "Recovery time", "1 h 30 min", "Energy at rest")
	anna.shows("/body", "Bone mass", "Height", "1.75")
	// The deep sleep is a third of the night, from its start. Without times there would be no hours.
	if page := anna.shows("/sleep"); !strings.Contains(page, `<rect class="deep" x="0%" width="33.33%"`) {
		t.Error("the night does not say when the stages were")
	}
}
