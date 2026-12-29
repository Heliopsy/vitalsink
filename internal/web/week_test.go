package web

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/db"
)

// nineWeeks ends with the week from 3 March 2025. That one has more of everything, a ride in the
// distance of its last day, and a workout that two devices recorded.
const nineWeeks = `
INSERT INTO source (tenant_id, provider, device, app) VALUES ($person, 'garmin', '', ''), ($person, 'samsung_health', 'SM-R965F', '');
INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count)
SELECT $person, (SELECT id FROM source WHERE tenant_id = $person AND provider = 'garmin'), m.id, day::date,
	CASE WHEN m.name = 'resting_heart_rate' THEN value END, CASE WHEN m.name = 'resting_heart_rate' THEN value END, value, 1
FROM generate_series('2025-01-06'::timestamp, '2025-03-09', '1 day') day CROSS JOIN LATERAL (SELECT day >= '2025-03-03' AS this) w
CROSS JOIN LATERAL (VALUES ('steps', CASE WHEN day = '2025-03-06' THEN 14000 WHEN this THEN 7000 ELSE 5000 END),
	('distance', CASE WHEN day = '2025-03-09' THEN 100000 WHEN this THEN 6000 ELSE 4000 END),
	('sleep_duration', CASE WHEN this THEN 450 ELSE 420 END), ('resting_heart_rate', CASE WHEN this THEN 58 ELSE 60 END),
	('moderate_activity', 20), ('vigorous_activity', CASE WHEN this THEN 15 ELSE 0 END)) v (name, value)
JOIN metric m USING (name);
INSERT INTO session (tenant_id, source_id, kind, activity, start_at, end_at, offset_minutes, record_id, record_version, details)
SELECT $person, (SELECT id FROM source WHERE tenant_id = $person AND provider = v.provider), 'workout', v.activity, v.at::timestamptz, v.at::timestamptz + v.long::interval, 60, v.at || v.provider, now(),
	jsonb_build_object('totals', jsonb_build_object('distance_m', v.meters))
FROM (VALUES ('garmin', 'walking', '2025-03-04 10:00+01', '30 min', 3000), ('garmin', 'cycling', '2025-03-08 10:00+01', '90 min', 20000),
	('samsung_health', 'cycling', '2025-03-08 10:01+01', '88 min', 19000),
	-- Sunday night in Berlin is already Monday there, so this belongs to the next week.
	('garmin', 'running', '2025-03-09 23:30Z', '30 min', 5000)) v (provider, activity, at, long, meters);`

// spec: web-app/Summary of a week
func TestSummaryOfAWeek(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", nineWeeks)
	s.run(t, "anna", "INSERT INTO day_note (tenant_id, first_day, last_day, text) VALUES ($person, '2025-03-08', '2025-03-11', 'Trip to the sea'), ($person, '2025-03-10', '2025-03-10', 'Next week')")
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	body := anna.shows("/week?week=2025-03-03", "3 March to 9 March 2025",
		"You slept 30 min a night more than usual and took about 3,000 more steps a day than usual.",
		"Sleep 30 min more a night This week 7 h 30 min a night 7 of 7 days Usual 7 h a night from 8 weeks",
		"Steps 3,000 more a day This week 8,000 a day 7 of 7 days Usual 5,000 a day from 8 weeks",
		"On foot 2.0 km more a day This week 6.0 km a day 6 of 7 days",
		"Active minutes 15 min more a day", "Resting pulse 2 bpm lower This week 58 bpm",
		"Workouts 2 more This week 2 7 of 7 days Usual 0", "Training time 2 h more", "Workout distance 23.0 km more",
		"Most steps 14,000 steps Thursday, 6 March", "Longest workout 1 h 30 min Cycling, Saturday",
		"All-time records of this week Most steps in a day 14,000", "Farthest workout", "Trip to the sea")
	if strings.Contains(body, "Next week") {
		t.Error("shows a note of the next week")
	}
	if strings.Contains(text(body), "Running") {
		t.Error("shows a workout of the next week")
	}
	for _, link := range []string{`rel="prev" href="/week?week=2025-02-24"`, `rel="next" href="/week?week=2025-03-10"`, `href="/share?day=2025-03-10&amp;of=week"`} {
		if !strings.Contains(body, link) {
			t.Errorf("no link %s", link)
		}
	}
	if n := strings.Count(body, `data-slots="7"`); n != 2 {
		t.Errorf("%d charts with a bar for each day", n)
	}
	// Any day leads to its week.
	if anna.shows("/week?week=2025-03-09") != body {
		t.Error("Sunday belongs to another week")
	}
	anna.shows("/share?of=week&day=2025-03-10", "Share My week")

	// Too few weeks before.
	early := anna.shows("/week?week=2025-01-20", "You slept 7 h a night and took 5,000 steps a day.", "Not compared", "only 2 weeks with enough data",
		"too little data to compare", "needs 4 days with data, and 3 such weeks")
	if strings.Contains(text(early), "All-time records") {
		t.Error("a record of another week")
	}
	if body := anna.shows("/week?week=2025-01-06", "no week with enough data"); strings.Contains(body, `rel="prev"`) {
		t.Error("leads to a week before the first data")
	}
	anna.shows("/week?week=2024-01-01", "Nothing was recorded in this week")
	ben.shows("/week?week=2025-03-03", "No data here yet")
}

// spec: web-app/Summary of a week
func TestLastFullWeek(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.run(t, "anna", nineWeeks)
	anna := s.as(t, "anna")
	today := dayIn(t, "Europe/Berlin", 0)
	monday := today.AddDate(0, 0, -sinceMonday(today)-7)
	s.run(t, "anna", "UPDATE summary SET day = day + ('"+monday.Format(time.DateOnly)+"'::date - '2025-03-03'::date) WHERE tenant_id = $person")
	last := region{}.span(monday, monday.AddDate(0, 0, 6))
	body := anna.shows("/week", last, "Usual 7 h a night from 8 weeks")
	if strings.Contains(body, `rel="next"`) {
		t.Error("leads to a week that is not over")
	}
	for _, day := range []string{today.Format(time.DateOnly), today.AddDate(0, 0, 9).Format(time.DateOnly), "9999-12-31", "0001-01-01", "2026-02-30", "x", "%00"} {
		anna.shows("/week?week="+day, last)
	}

	const say = "You slept 30 min a night more than usual"
	if got := strings.Contains(text(anna.shows("/")), say); got != (sinceMonday(today) < recapDays) {
		t.Errorf("on a %s, Today speaks of the last week: %v", today.Weekday(), got)
	}
	var tenant string
	if err := s.Admin.QueryRow(t.Context(), "SELECT id::text FROM tenant WHERE name = 'anna'").Scan(&tenant); err != nil {
		t.Fatal(err)
	}
	err := db.InTenant(t.Context(), s.App, tenant, func(tx pgx.Tx) error {
		q := newQuery(t.Context(), tx, visitor{TimeZone: "Europe/Berlin"})
		start := q.date(-sinceMonday(q.today))
		for day := range 7 {
			q.today = start.AddDate(0, 0, day)
			r, err := q.recap()
			if err != nil {
				return err
			}
			if (r != nil) != (day < recapDays) || r != nil && !strings.HasPrefix(text(r.Say), say) {
				t.Errorf("%s: %v", q.today.Weekday(), r)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
