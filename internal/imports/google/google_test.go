package google

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Everything here is invented. The names, columns and forms are those of docs/backfill.md.
const (
	health = "Takeout/Google Health/Physical Activity_GoogleData/"
	fitbit = "Takeout/Fitbit/"
	nights = "Takeout/Google Health/Health Fitness Data_GoogleData/"
	fit    = "Takeout/Fit/"
)

func tree(files map[string]string) fs.FS {
	m := fstest.MapFS{}
	for name, content := range files {
		m[name] = &fstest.MapFile{Data: []byte(content)}
	}
	return m
}

func messages(t *testing.T, fsys fs.FS) []ingest.Message {
	t.Helper()
	var all []ingest.Message
	if err := Read(t.Context(), fsys, func(m ingest.Message) error { all = append(all, m); return nil }); err != nil {
		t.Fatal(err)
	}
	return all
}

// read returns all that a file holds, in one batch.
func read(t *testing.T, files map[string]string) ingest.Batch {
	t.Helper()
	fsys := tree(files)
	if !Detect(fsys) {
		t.Fatal("not detected")
	}
	b := ingest.Batch{Unknown: map[string]int{}}
	for _, m := range messages(t, fsys) {
		one, err := Parser.Parse(m)
		if err != nil {
			t.Fatalf("%s: %v", m.Kind, err)
		}
		b.Readings, b.Sessions = append(b.Readings, one.Readings...), append(b.Sessions, one.Sessions...)
		for name, n := range one.Unknown {
			b.Unknown[name] += n
		}
	}
	return b
}

func line(r ingest.Reading) string {
	at := r.Start.UTC().Format("01-02T15:04")
	if r.End.After(r.Start) {
		at += "+" + r.End.Sub(r.Start).String()
	}
	if r.OffsetMinutes != nil {
		at += fmt.Sprintf(" offset %d", *r.OffsetMinutes)
	}
	return fmt.Sprintf("%s %s %g %s [%s/%s]", at, r.Metric, r.Value, r.Unit, r.Source.Device, r.Source.App)
}

func want(t *testing.T, b ingest.Batch, readings []string, unknown map[string]int) {
	t.Helper()
	var got []string
	for _, r := range b.Readings {
		got = append(got, line(r))
	}
	if !slices.Equal(got, readings) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(readings, "\n"))
	}
	if len(unknown) != len(b.Unknown) {
		t.Errorf("not read: %v", b.Unknown)
	}
	for name, n := range unknown {
		if b.Unknown[name] != n {
			t.Errorf("not read: %d %q in %v", b.Unknown[name], name, b.Unknown)
		}
	}
}

// spec: history-import/Google Takeout
func TestTablesOfGoogleHealth(t *testing.T) {
	b := read(t, map[string]string{
		health + "Steps/steps_2026-03-01.csv": "timestamp,steps,data source\n" +
			"2026-03-10T08:00:00Z,40,Google Health App\n2026-03-10T08:00:00Z,50,Example Watch\n2026-03-10T08:01:00.000000Z,0,Example Watch\n",
		health + "Steps/steps_readme.txt":                              "text",
		health + "Distance/distance_2026-03-01.csv":                    "timestamp,distance,data source\n2026-03-10T08:00:00Z,31.5,Example Watch\n",
		health + "Floors/floors_2026-03-10.csv":                        "timestamp,floors,data source\n2026-03-10T08:00:00Z,1,Example Watch\n",
		health + "Active Energy Burned/active_energy_burned_1.csv":     "timestamp,Kilocalories,data source\n2026-03-10T08:00:00Z,4.5,Example Watch\n",
		health + "Active Minutes/active_minutes_2026-03-10.csv":        "timestamp,light,moderate,very,data source\n2026-03-10T08:00:00Z,0,1,0,Example Watch\n2026-03-10T00:00:00Z,0,30,40,Example Watch\n",
		health + "Heart Rate/heart_rate_2026-03-10.csv":                "timestamp,beats per minute,data source\n2026-03-10T08:00:01Z,60,Example Watch\n2026-03-10T08:00:06Z,61,Example Watch\n2026-03-10T08:01:00Z,70,Example Watch\n",
		health + "Weight/weight.csv":                                   "timestamp,weight grams,data source\n2026-03-10T07:00:00.123456Z,71400,Google Health App\n",
		health + "Height/height.csv":                                   "timestamp,height millimeters,data source\n2026-03-10T07:00:00Z,1800,Google Health App\n",
		health + "Body Fat/body_fat_2026-03-10.csv":                    "timestamp,body fat percentage,data source\n2026-03-10T07:00:00Z,20.5,Example Scale\n",
		health + "Calories/calories_2026-03-10.csv":                    "timestamp,calories,data source\n2026-03-10T07:00:00Z,1.1,Google Health App\n",
		health + "Heart Rate Variability/heart_rate_variability_1.csv": "timestamp,x\n",
		health + "Moon/moon_phase_2026-03-10.csv":                      "timestamp,moon\n2026-03-10T07:00:00Z,1\n",
		health + "Body Temperature/body_temperature_2026-03-10.csv":    "timestamp,temperature celsius,data source\n2026-03-10 07:00:00+0000,36.6,Example\n",
	})
	want(t, b, []string{
		"03-10T08:00+1m0s active_energy 4.5 kcal [Example Watch/Google Health]",
		"03-10T08:00+1m0s moderate_activity 1 min [Example Watch/Google Health]",
		"03-10T07:00 body_fat 20.5 % [Example Scale/Google Health]",
		"03-10T07:00 body_temperature 36.6 degC [Example/Google Health]",
		"03-10T08:00+1m0s distance 31.5 m [Example Watch/Google Health]",
		"03-10T08:00+1m0s floors 1 count [Example Watch/Google Health]",
		"03-10T08:00 heart_rate 60.5 bpm [Example Watch/Google Health]",
		"03-10T08:01 heart_rate 70 bpm [Example Watch/Google Health]",
		"03-10T07:00 height 1800 mm [Google Health App/Google Health]",
		// The watch comes first, so its source is the older one.
		"03-10T08:00+1m0s steps 50 count [Example Watch/Google Health]",
		"03-10T08:00+1m0s steps 40 count [Google Health App/Google Health]",
		"03-10T07:00 weight 71400 g [Google Health App/Google Health]",
	}, map[string]int{
		"active_minutes (period not clear)":                          1,
		"calories (an estimate of Google, not measured)":             1,
		"heart_rate_variability (only the value of the day is read)": 1,
		"moon_phase (form not known)":                                1,
	})
}

// spec: history-import/Google Takeout
func TestValuesOfADay(t *testing.T) {
	b := read(t, map[string]string{
		health + "Daily Resting Heart Rate/daily_resting_heart_rate.csv":         "timestamp,beats per minute,data source\n2026-03-10T00:00:00Z,55,Example Watch\n2026-03-11T06:30:00Z,56,Example Watch\n",
		health + "Daily Heart Rate Variability/daily_heart_rate_variability.csv": "timestamp,average heart rate variability milliseconds,entropy,data source\n2026-03-10T00:00:00Z,41.5,2,Example Watch\n",
		health + "Daily Oxygen Saturation/daily_oxygen_saturation.csv":           "timestamp,average percentage,lower bound percentage,data source\n2026-03-10T00:00:00Z,96.1,90,Example Watch\n",
		health + "Daily Respiratory Rate/daily_respiratory_rate.csv":             "timestamp,breaths per minute,data source\n2026-03-10T00:00:00Z,14.2,Example Watch\n",
		health + "Daily Readiness/daily_readiness.csv":                           "timestamp,score,type,data source\n2026-03-10T00:00:00Z,80,HIGH,Example Watch\n",
		health + "Temperature/daily_sleep_temperature_derivations.csv": "timestamp,nightly temperature celsius,baseline temperature celsius,data source\n" +
			"2026-03-10T00:00:00Z,33.9,34.2,Example Watch\n2026-03-11T00:00:00Z,33.9,NaN,Example Watch\n",
		fitbit + "Heart Rate Variability/Daily Heart Rate Variability Summary - 2026-01-(1).csv": "timestamp,rmssd,nremhr,entropy\n2026-01-02T00:00:00,30.5,50,2\n",
		fitbit + "Heart Rate Variability/Daily Respiratory Rate Summary - 2026-01-02.csv":        "timestamp,daily_respiratory_rate\n2026-01-02T00:00:00,15\n",
		fitbit + "Heart Rate Variability/Heart Rate Variability Details - 2026-01-02.csv":        "timestamp,rmssd\n",
		fitbit + "Oxygen Saturation (SpO2)/Daily SpO2 - 2026-01-02-2026-01-20.csv":               "timestamp,average_value,lower_bound,upper_bound\n2026-01-02T00:00:00Z,95.5,90,99\n",
	})
	want(t, b, []string{
		"01-02T00:00 offset 0 hrv_rmssd 30.5 ms [/Google Health]",
		"01-02T00:00 offset 0 respiratory_rate 15 breaths/min [/Google Health]",
		"01-02T00:00 offset 0 oxygen_saturation 95.5 % [/Google Health]",
		"03-10T00:00 offset 0 hrv_rmssd 41.5 ms [Example Watch/Google Health]",
		"03-10T00:00 offset 0 oxygen_saturation 96.1 % [Example Watch/Google Health]",
		"03-10T00:00 offset 0 readiness_score 80 points [Example Watch/Google Health]",
		"03-10T00:00 offset 0 respiratory_rate 14.2 breaths/min [Example Watch/Google Health]",
		"03-10T00:00 offset 0 resting_heart_rate 55 bpm [Example Watch/Google Health]",
		"03-10T00:00 offset 0 skin_temperature_change -0.3 degC [Example Watch/Google Health]",
	}, map[string]int{
		"daily_resting_heart_rate (time not clear)":                  1,
		"Heart Rate Variability (only the value of the day is read)": 1,
	})
}

const (
	sleepHead = "user_id,sleep_id,sleep_type,minutes_asleep,start_utc_offset,sleep_start,end_utc_offset,sleep_end,data_source,sleep_last_updated\n"
	stageHead = "user_id,sleep_id,sleep_stage_id,sleep_stage_type,start_utc_offset,sleep_stage_start,end_utc_offset,sleep_stage_end\n"
)

// spec: history-import/Google Takeout
func TestNights(t *testing.T) {
	b := read(t, map[string]string{
		nights + "UserSleeps_2026-03-10.csv": sleepHead +
			"1,11,STAGES,400,+01:00,2026-03-09T22:00:00Z,+01:00,2026-03-10T05:00:00Z,DERIVED,2026-03-10T06:00:00Z\n" +
			"1,12,CLASSIC,60,+02:00,2026-04-01 12:00:00+0000,+02:00,2026-04-01 13:10:00+0000,DERIVED,\n" +
			"1,13,CLASSIC,60,+00:00,2026-03-12T12:00:00Z,+00:00,2026-03-12T13:10:00Z,MANUAL,\n" +
			"1,14,CLASSIC,60,+00:00,soon,+00:00,2026-03-12T13:10:00Z,MANUAL,\n",
		// The stages of a night can be in a file with another date.
		nights + "UserSleepStages_2026-01-01.csv": stageHead +
			"1,11,1,LIGHT,+01:00,2026-03-09T22:00:00Z,+01:00,2026-03-10T01:00:00Z\n" +
			"1,11,2,DEEP,+01:00,2026-03-10T01:00:00Z,+01:00,2026-03-10T02:00:00Z\n" +
			"1,11,3,AWAKE,+01:00,2026-03-10T02:00:00Z,+01:00,2026-03-10T02:10:00Z\n" +
			"1,11,4,REM,+01:00,2026-03-10T02:10:00Z,+01:00,2026-03-10T05:00:00Z\n" +
			"1,99,5,REM,+01:00,2026-03-10T02:10:00Z,+01:00,2026-03-10T05:00:00Z\n",
		nights + "UserSleepScores_2026-03-10.csv":     "user_id,sleep_id,score_utc_offset,score_time,overall_score,sleep_score_last_updated\n1,11,+01:00,2026-03-10T05:10:00Z,81,2026-03-10T06:00:00Z\n1,12,+01:00,2026-03-10T05:10:00Z,-1,\n",
		nights + "UserDemographicData_2026-03-10.csv": "user_id,name\n1,Nobody\n",
	})
	want(t, b, []string{"03-10T05:10 offset 60 sleep_score 81 points [/Google Health]"}, map[string]int{
		"sleep without stages (time zone not clear)":                           1,
		"usersleeps (row not clear)":                                           1,
		"usersleepstages (some of their nights are not in this file)":          1,
		keep.LeftOut + "userdemographicdata (name and other personal details)": 1,
	})
	if len(b.Sessions) != 2 {
		t.Fatalf("%d nights", len(b.Sessions))
	}
	n, nap := b.Sessions[0], b.Sessions[1]
	if n.ID != "sleep/11" || *n.OffsetMinutes != 60 || n.Version.Hour() != 6 || len(n.Stages) != 4 || n.Stages[1].Name != ingest.Deep || n.Details != nil {
		t.Errorf("night: %+v", n)
	}
	if *nap.OffsetMinutes != 120 || string(nap.Details) != `{"totals":{"asleep_s":3600}}` || nap.Version != unversioned {
		t.Errorf("nap: %+v", nap)
	}
}

// spec: history-import/Google Takeout
func TestExercises(t *testing.T) {
	b := read(t, map[string]string{nights + "UserExercises_2026-03-10.csv": "exercise_id,exercise_start,exercise_end,utc_offset,exercise_last_updated,activity_name,tracker_total_calories,tracker_total_distance_mm,tracker_total_altitude_mm,tracker_avg_heart_rate,tracker_peak_heart_rate,manually_logged_total_distance_mm,exercise_events,deletion_reason\n" +
		`1,2026-03-10T17:00:00Z,2026-03-10T17:30:00Z,+01:00,2026-03-10T18:00:00Z,Outdoor Bike,210,9500000,51000,120,150,0,"[{""type"": ""START""},` + "\n" + `{""type"": ""STOP""}]",DELETION_REASON_UNSPECIFIED` + "\n" +
		"2,2026-03-11T17:00:00Z,2026-03-11T17:30:00Z,+01:00,,Walk,0,0,0,0,0,2000000,,\n" +
		"3,2026-03-12T17:00:00Z,2026-03-12T17:30:00Z,+01:00,,Walk,0,0,0,0,0,0,,USER\n"})
	want(t, b, nil, map[string]int{"workouts that were deleted at Google": 1})
	if len(b.Sessions) != 2 {
		t.Fatalf("%d workouts", len(b.Sessions))
	}
	ride := b.Sessions[0]
	if ride.Activity != "outdoor_bike" || *ride.OffsetMinutes != 60 || string(ride.Details) != `{"totals":{"distance_m":9500,"energy_kcal":210,"avg_hr":120,"max_hr":150,"elevation_gain_m":51}}` {
		t.Errorf("ride: %+v %s", ride, ride.Details)
	}
	if d := string(b.Sessions[1].Details); d != `{"totals":{"distance_m":2000}}` {
		t.Errorf("typed in: %s", d)
	}
}

// spec: history-import/Google Takeout
func TestOlderJSON(t *testing.T) {
	files := map[string]string{
		fitbit + "Global Export Data/steps-2026-01-01.json":              `[{"dateTime":"01/02/26 08:00:00","value":"12"},{"dateTime":"01/02/26 08:01:00","value":"0"},{"dateTime":"01/02/26 08:02:00","value":5}]`,
		fitbit + "Global Export Data/heart_rate-2026-01-02.json":         `[{"dateTime":"01/02/26 08:00:05","value":{"bpm":60,"confidence":3}},{"dateTime":"01/02/26 08:00:10","value":{"bpm":62,"confidence":2}},{"dateTime":"01/02/26 08:00:15","value":{"bpm":70,"confidence":0}}]`,
		fitbit + "Global Export Data/resting_heart_rate-2026-01-01.json": `[{"dateTime":"01/02/26 00:00:00","value":{"date":"01/02/26","value":55.4,"error":6}},{"dateTime":"01/03/26 00:00:00","value":{"date":null,"value":0.0,"error":0.0}}]`,
		fitbit + "Global Export Data/weight-2026-01-01.json":             `[{"logId":1,"weight":157.4}]`,
		fitbit + "Global Export Data/exercise-0.json":                    `[]`,
		fitbit + "Global Export Data/sleep-2026-01-01.json": `[
			{"logId":7,"startTime":"2026-01-01T23:00:00.000","endTime":"2026-01-02T06:00:00.000","minutesAsleep":400,"levels":{"data":[
				{"dateTime":"2026-01-01T23:00:00.000","level":"light","seconds":3600},{"dateTime":"2026-01-02T00:00:00.000","level":"wake","seconds":600}]}},
			{"logId":8,"startTime":"2026-03-29T01:00:00.000","endTime":"2026-03-29T07:00:00.000","minutesAsleep":290,"levels":{"data":[
				{"dateTime":"2026-03-29T01:00:00.000","level":"asleep","seconds":3600}]}},
			{"logId":9,"startTime":"2026-10-25T02:30:00.000","endTime":"2026-10-25T07:00:00.000","levels":{"data":[]}}]`,
	}
	readings := []string{
		"01-02T08:00 heart_rate 61 bpm [/Fitbit]",
		"01-02T00:00 offset 0 resting_heart_rate 55.4 bpm [/Fitbit]",
		"01-02T08:00+1m0s steps 12 count [/Fitbit]",
	}
	noZone := map[string]int{
		"json/steps (value not clear)":                         1,
		"weight (the file does not name the unit)":             1,
		"exercise (the file does not name the time zone)":      1,
		"sleep (local times, but the file names no time zone)": 1,
	}
	want(t, read(t, files), readings, noZone)

	files[fitbit+"Your Profile/Profile.csv"] = "id,full_name,timezone\n1,Nobody,Europe/Berlin\n"
	b := read(t, files)
	delete(noZone, "sleep (local times, but the file names no time zone)")
	noZone[keep.LeftOut+"profile (name and other personal details)"] = 1
	noZone["json/sleep (time not clear)"] = 1 // half past two happened twice
	noZone["json/sleep (stages in the night of a clock change)"] = 1
	want(t, b, readings, noZone)
	if len(b.Sessions) != 2 {
		t.Fatalf("%d nights", len(b.Sessions))
	}
	if n := b.Sessions[0]; n.Start.Hour() != 22 || *n.OffsetMinutes != 60 || len(n.Stages) != 2 || n.Stages[1].Start.Hour() != 23 || n.Stages[1].Name != ingest.Awake {
		t.Errorf("winter: %+v", n)
	}
	if n := b.Sessions[1]; n.End.Sub(n.Start) != 5*time.Hour || len(n.Stages) != 0 || n.Details == nil {
		t.Errorf("clock change: %+v", n)
	}
	for _, m := range messages(t, tree(files)) {
		if strings.Contains(string(m.Body), "Nobody") {
			t.Error("the profile is stored")
		}
	}
}

// spec: history-import/Google Takeout
func TestGoogleFit(t *testing.T) {
	point := func(kind, value string) string {
		return `{"fitValue":[{"value":{` + value + `}}],"originDataSourceId":"x","startTimeNanos":1773129600000000000,"endTimeNanos":1773130200000000000,"dataTypeName":"` + kind + `","rawTimestampNanos":0}`
	}
	data := func(origin, points string) string {
		return `{"Data Source":"` + origin + `","Data Points":[` + points + `]}`
	}
	steps := point("com.google.step_count.delta", `"intVal":300`)
	files := map[string]string{
		fit + "All Data/derived_com.google.step_count.delta_com.google(1).json": data("derived:com.google.step_count.delta:com.google.android.gms:merge_step_deltas", steps),
		fit + "All Data/derived_com.google.step_count.delta_com.google.json":    data("derived:com.google.step_count.delta:com.google.android.gms:estimated_steps", steps),
		fit + "All Data/raw_com.google.step_count.delta_com.example.json":       data("raw:com.google.step_count.delta:com.example.band:", steps),
		fit + "All Data/raw_com.google.weight_com.example.json":                 data("raw:com.google.weight:com.example.scale:", point("com.google.weight", `"fpVal":71.4`)+`,{"x":1}`),
		fit + "All Data/raw_com.google.heart_rate.bpm_com.example.json":         data("raw:com.google.heart_rate.bpm:com.example.band:", point("com.google.heart_rate.bpm", `"fpVal":60.0`)),
		fit + "All Data/derived_com.google.calories.expended.json":              data("derived:com.google.calories.expended:com.google.android.gms:merge_calories_expended", point("com.google.calories.expended", `"fpVal":1.0`)),
		fit + "All Data/odd.json":                                               `{"x":1}`,
		fit + "All Data/cut.json":                                               `{"Data Source":`,
		fit + "All Sessions/2026-03-10_WALKING.json":                            `{"fitnessActivity":"walking","startTime":"2026-03-10T08:00:00Z","endTime":"2026-03-10T08:30:00.500Z","duration":"1800.5s","aggregate":[{"metricName":"com.google.distance.delta","floatValue":2100.5},{"metricName":"com.google.step_count.delta","intValue":3000}],"application":{"packageName":"com.example.band"}}`,
		fit + "All sessions/2026-03-10_SLEEP.json":                              `{"fitnessActivity":"sleep","startTime":"2026-03-09T22:00:00Z","endTime":"2026-03-10T05:00:00Z"}`,
		fit + "Daily activity metrics/2026-03-10.csv":                           "Start time,End time\n",
		"Takeout/archive_browser.html":                                          "",
		"Takeout/Mail/All mail.mbox":                                            "secret",
	}
	b := read(t, files)
	readings := []string{
		"03-10T08:00+10m0s steps 300 count [/Google Fit]",
		"03-10T08:00 heart_rate 60 bpm [com.example.band/Google Fit]",
		"03-10T08:00 weight 71.4 kg [com.example.scale/Google Fit]",
	}
	want(t, b, readings, map[string]int{
		"step_count.delta (the same values once more)":            2,
		"weight (point not clear)":                                1,
		"calories.expended (an estimate of Google, not measured)": 1,
		"Google Fit data (form not known)":                        2,
		"Daily activity metrics (the same values once more)":      1,
		keep.LeftOut + "other Google products (not health data)":  1,
	})
	if len(b.Sessions) != 2 || b.Sessions[0].Kind != ingest.Workout || string(b.Sessions[0].Details) != `{"totals":{"distance_m":2100.5}}` || b.Sessions[1].Kind != ingest.Sleep {
		t.Errorf("sessions: %+v", b.Sessions)
	}
	// Without the merged stream, each app is a source of its own.
	delete(files, fit+"All Data/derived_com.google.step_count.delta_com.google(1).json")
	if b := read(t, files); line(b.Readings[0]) != "03-10T08:00 heart_rate 60 bpm [com.example.band/Google Fit]" || line(b.Readings[1]) != "03-10T08:00+10m0s steps 300 count [com.example.band/Google Fit]" {
		t.Errorf("raw: %v", b.Readings)
	}
}

// spec: history-import/Nothing silently wrong
func TestWhatIsNotUnderstood(t *testing.T) {
	b := read(t, map[string]string{
		health + "Weight/weight.csv":                                          "timestamp,weight pounds,data source\n2026-03-10T07:00:00Z,157,App\n2026-03-11T07:00:00Z,157,App\n",
		health + "Steps/steps_2026-03-10.csv":                                 "timestamp,steps,data source\n2026-03-10 07:00:00,5,App\n03/10/26 07:00:00,5,App\n2026-03-10T07:00:00Z,many,App\n2026-03-10T07:00:00Z,,App\n",
		health + "Floors/floors_2026-03-10.csv":                               "timestamp,floors\n" + strings.Repeat("x", 2<<20),
		"Takeout/Google Health/Social/friends.csv":                            "name\nNobody\n",
		"Takeout/Google Health/Commerce_GoogleData/orders.csv":                "name\nNobody\n",
		"Takeout/Google Health/" + strings.Repeat("<b>\u00e9", 40) + "/a.csv": "x\n",
	})
	want(t, b, nil, map[string]int{
		"weight (columns have changed)":                                            2,
		"steps (time not clear)":                                                   2,
		"steps (value not clear)":                                                  1,
		keep.LeftOut + "floors (the rest of a damaged file)":                       1,
		keep.LeftOut + "Social (personal, not health data)":                        1,
		keep.LeftOut + "Commerce_GoogleData (personal, not health data)":           1,
		string([]rune(strings.Repeat("b \u00e9 ", 20))[:60]) + " (form not known)": 1,
	})
}

// spec: history-import/Originals of an import
func TestMessagesAreSmallAndAlwaysTheSame(t *testing.T) {
	var rows strings.Builder
	rows.WriteString("timestamp,beats per minute,data source\n")
	at := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	for i := range 60_000 {
		fmt.Fprintf(&rows, "%s,%d,Example Watch\n", at.Add(time.Duration(i)*7*time.Second).Format(time.RFC3339), 50+i%50)
	}
	fsys := tree(map[string]string{health + "Heart Rate/heart_rate_2026-03-01.csv": rows.String()})
	first, second := messages(t, fsys), messages(t, fsys)
	if len(first) < 4 || len(first) != len(second) {
		t.Fatalf("%d and %d messages", len(first), len(second))
	}
	seen := map[string]bool{}
	total := 0
	for i, m := range first {
		if string(m.Body) != string(second[i].Body) || len(m.Body) > 1<<20 {
			t.Errorf("message %d differs or has %d bytes", i, len(m.Body))
		}
		b, err := Parser.Parse(m)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range b.Readings {
			if seen[r.ID] {
				t.Errorf("%s is in two messages", r.ID)
			}
			seen[r.ID] = true
			total++
		}
	}
	if total != 7000 {
		t.Errorf("%d minutes", total)
	}
}

func TestReadStops(t *testing.T) {
	fsys := tree(map[string]string{health + "Weight/weight.csv": "timestamp,weight grams\n2026-03-10T07:00:00Z,1\n", fit + "All Data/a.json": `{"Data Source":"raw:com.google.weight:a:","Data Points":[{}]}`})
	stop := errors.New("stop")
	if err := Read(t.Context(), fsys, func(ingest.Message) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("got %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Read(ctx, fsys, func(ingest.Message) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	if Detect(tree(map[string]string{"Takeout/Mail/fit.txt": "", "a/b/c/d/Fit/x": ""})) {
		t.Error("detects anything")
	}
}

// The parser gets only what Read made, but a replay must survive everything.
func FuzzParse(f *testing.F) {
	for _, kind := range []string{kindLeft, kindSleep, kindOldSleep, kindPoints, kindSession, kindExercises, kindScores, "steps", kindSkin, "json/steps", "json/heart_rate", "x"} {
		f.Add(kind, `{"zone":"Europe/Berlin","nights":[{}],"sleeps":[["sleep_id"],["1"]],"stages":[[],[]],"origin":"raw:com.google.weight:a:","points":[{}]}`)
		f.Add(kind, "timestamp,steps\n2026-03-10T07:00:00Z,1")
	}
	f.Fuzz(func(_ *testing.T, kind, body string) {
		b, err := Parser.Parse(ingest.Message{Kind: kind, Body: []byte(body)})
		if err == nil {
			_, _ = json.Marshal(b)
		}
	})
}
