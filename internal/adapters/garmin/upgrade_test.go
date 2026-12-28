package garmin

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/summary"
)

// newInTwo are the metrics that version 1 did not read from these answers.
var newInTwo = []string{"body_battery_highest", "body_battery_lowest", "body_battery_wake", "stress_rest", "stress_low", "stress_medium", "stress_high",
	"sedentary_time", "step_goal", "intensity_goal", "sleep_need", "hrv_week", "hrv_range_low", "hrv_range_high", "bmi"}

func dayBody(d string, steps int) string {
	return fmt.Sprintf(`{"calendarDate":%q,"wellnessStartTimeGmt":"%sT00:00:00.0","wellnessStartTimeLocal":"%sT00:00:00.0","wellnessEndTimeGmt":"%sT23:59:00.0",
		"includesWellnessData":true,"totalSteps":%d,"totalDistanceMeters":6400,"moderateIntensityMinutes":20,"averageStressLevel":31,
		"bodyBatteryHighestValue":88,"bodyBatteryLowestValue":21,"bodyBatteryAtWakeTime":85,
		"restStressDuration":28800,"lowStressDuration":14400,"mediumStressDuration":7200,"highStressDuration":0,"sedentarySeconds":36000,
		"dailyStepGoal":8000,"intensityMinutesGoal":150}`, d, d, d, d, steps)
}

func sleepBody(d, need string) string {
	return fmt.Sprintf(`{"calendarDate":%q,"sleepStartTimestampGMT":"%sT00:10:00.0","sleepEndTimestampGMT":"%sT07:10:00.0","sleepEndTimestampLocal":"%sT07:10:00.0",
		"sleepTimeSeconds":25200,"deepSleepSeconds":5400,"lightSleepSeconds":14400,"remSleepSeconds":5400,"awakeSleepSeconds":0,"sleepNeed":%s}`, d, d, d, d, need)
}

func hrvBody(d string) string {
	return fmt.Sprintf(`{"hrvSummary":{"calendarDate":%q,"weeklyAvg":52,"lastNightAvg":55,"status":"BALANCED","baseline":{"lowUpper":40,"balancedLow":44,"balancedUpper":61}},
		"sleepEndTimestampGMT":"%sT07:10:00.0","sleepEndTimestampLocal":"%sT07:10:00.0"}`, d, d, d)
}

func weightBody(d string) string {
	return fmt.Sprintf(`{"dailyWeightSummaries":[{"summaryDate":%q,"allWeightMetrics":[{"date":"%sT07:00:00","timestampGMT":"%sT07:00:00","weight":80000,"bmi":24.7}]}]}`, d, d, d)
}

func values(b ingest.Batch) string {
	var out []string
	for _, r := range b.Readings {
		out = append(out, fmt.Sprintf("%s=%g%s", r.Metric, r.Value, r.Unit))
	}
	for k := range b.Unknown {
		out = append(out, "?"+k)
	}
	return strings.Join(out, " ")
}

// spec: garmin-sync/Figures of the day
func TestFiguresOfTheDay(t *testing.T) {
	const d = "2026-03-10"
	for _, x := range []struct{ kind, body, want string }{
		{kindDay, dayBody(d, 9000), "steps=9000count distance=6400m moderate_activity=20min stress=31points body_battery_highest=88points body_battery_lowest=21points " +
			"body_battery_wake=85points sedentary_time=36000s step_goal=8000count intensity_goal=150min stress_rest=28800s stress_low=14400s stress_medium=7200s stress_high=0s"},
		// Nothing measured, and forms that nobody expects.
		{kindDay, `{"calendarDate":"2026-03-10","wellnessStartTimeGmt":"2026-03-10T00:00:00","wellnessEndTimeGmt":"2026-03-10T10:00:00","totalSteps":5,
			"restStressDuration":0,"highStressDuration":0,"bodyBatteryHighestValue":{"value":3},"dailyStepGoal":"many","sedentarySeconds":null}`, "steps=5count"},
		{kindSleep, sleepBody(d, `{"baseline":480,"actual":505}`), "sleep_need=505min"},
		{kindSleep, sleepBody(d, `{"actual":30300}`), "?sleep need out of range"},
		{kindSleep, sleepBody(d, `505`), ""},
		{kindSleep, sleepBody(d, `null`), ""},
		{kindHRV, hrvBody(d), "hrv_rmssd=55ms hrv_week=52ms hrv_range_low=44ms hrv_range_high=61ms"},
		{kindHRV, `{"hrvSummary":{"calendarDate":"2026-03-10","weeklyAvg":52,"lastNightAvg":55,"baseline":null}}`, "hrv_week=52ms"},
		{kindWeight, weightBody(d), "weight=80000g bmi=24.7kg/m2"},
	} {
		if got := values(parsed(t, x.kind, x.body)); got != x.want {
			t.Errorf("%s:\n got %s\nwant %s", x.kind, got, x.want)
		}
	}
}

// old stores messages as version 1 did, for a number of days.
func (w *world) old(t *testing.T, days int) {
	t.Helper()
	before := ingest.Parser{Version: "1", Parse: func(m ingest.Message) (ingest.Batch, error) {
		b, err := parse(m)
		b.Readings = slices.DeleteFunc(b.Readings, func(r ingest.Reading) bool { return slices.Contains(newInTwo, r.Metric) })
		return b, err
	}}
	in := &ingest.Ingester{Pool: w.app, Parsers: map[string]ingest.Parser{Name: before}}
	var id string
	if err := w.admin.QueryRow(t.Context(), "SELECT id::text FROM tenant WHERE name = 'anna'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	for ago := range days {
		d := day(ago + 1)
		for _, m := range []struct{ kind, body string }{
			{kindDay, dayBody(d, 4000)}, {kindDay, dayBody(d, 9000)}, // the day went on
			{kindSleep, sleepBody(d, `{"actual":505}`)}, {kindHRV, hrvBody(d)}, {kindWeight, weightBody(d)}, {kindHeartRate, heartRateBody(ago+1, 60)},
		} {
			if _, err := in.Receive(t.Context(), id, ingest.Message{Adapter: Name, Kind: m.kind, Body: []byte(m.body)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := summary.Rebuild(t.Context(), w.app); err != nil {
		t.Fatal(err)
	}
}

// spec: garmin-sync/New values from stored originals
func TestAnUpdateReadsOldAnswersAgain(t *testing.T) {
	w := setup(t)
	w.connect(t, "anna", keyA)
	w.old(t, 3)
	const (
		oldRows = "SELECT string_agg(concat_ws(' ', name, start_at, value, record_version), ',' ORDER BY name, start_at) FROM reading JOIN metric m ON m.id = metric_id WHERE deleted_at IS NULL AND NOT name = ANY($1)"
		oldDays = "SELECT string_agg(concat_ws(' ', name, day, sum, count, min, max), ',' ORDER BY name, day, hour_at) FROM summary JOIN metric m ON m.id = metric_id WHERE NOT name = ANY($1)"
		added   = "SELECT count(*) FROM reading JOIN metric m ON m.id = metric_id WHERE deleted_at IS NULL AND name = ANY($1)"
	)
	read := func(sql string) (s string) {
		t.Helper()
		if err := w.admin.QueryRow(t.Context(), sql, newInTwo).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	rows, days, sessions := read(oldRows), read(oldDays), read("SELECT count(*)::text FROM session WHERE $1::text[] IS NOT NULL")
	w.want(t, "0", added, newInTwo)

	in := &ingest.Ingester{Pool: w.app, Parsers: map[string]ingest.Parser{Name: Parser}}
	for range 2 { // the second time finds nothing
		if err := in.ReadOldAgain(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := summary.Rebuild(t.Context(), w.app); err != nil {
			t.Fatal(err)
		}
		w.want(t, strconv.Itoa(3*len(newInTwo)), added, newInTwo)
	}
	if read(oldRows) != rows || read(oldDays) != days {
		t.Error("what was there before has changed")
	}
	w.want(t, sessions, "SELECT count(*) FROM session")
	w.want(t, "480", "SELECT DISTINCT sum FROM summary JOIN metric m ON m.id = metric_id WHERE name = 'stress_rest' AND hour_at IS NULL")
	w.want(t, "0", "SELECT count(*) FROM raw_message WHERE parser_version = '1' AND kind <> 'heart-rate'")
	w.want(t, "3", "SELECT count(*) FROM raw_message WHERE parser_version = '1' AND kind = 'heart-rate'")
}

// Not a test of behaviour: VITALSINK_MEASURE=1095 says how long the update takes for 3 years.
func TestMeasureUpdate(t *testing.T) {
	days, err := strconv.Atoi(os.Getenv("VITALSINK_MEASURE"))
	if err != nil {
		t.Skip("only on demand")
	}
	w := setup(t)
	w.connect(t, "anna", keyA)
	w.old(t, days)
	in := &ingest.Ingester{Pool: w.app, Parsers: map[string]ingest.Parser{Name: Parser}}
	start := time.Now()
	if err := in.ReadOldAgain(t.Context()); err != nil {
		t.Fatal(err)
	}
	read := time.Since(start)
	start = time.Now()
	if err := summary.Rebuild(t.Context(), w.app); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d days: read again in %s, summaries in %s", days, read.Round(time.Millisecond), time.Since(start).Round(time.Millisecond))
}
