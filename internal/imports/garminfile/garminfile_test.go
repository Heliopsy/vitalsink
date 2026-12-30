package garminfile

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/muktihari/fit/encoder"
	"github.com/muktihari/fit/profile"
	"github.com/muktihari/fit/profile/basetype"
	"github.com/muktihari/fit/profile/factory"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"
	"github.com/muktihari/fit/profile/untyped/fieldnum"
	"github.com/muktihari/fit/profile/untyped/mesgnum"
	"github.com/muktihari/fit/proto"

	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

var evening = time.Date(2026, 3, 8, 21, 58, 0, 0, time.UTC)

// fit writes an invented recording.
func fit(t testing.TB, kind typedef.File, messages ...proto.Message) []byte {
	t.Helper()
	id := mesgdef.NewFileId(nil).SetType(kind).SetTimeCreated(evening).SetManufacturer(typedef.ManufacturerGarmin)
	var b bytes.Buffer
	if err := encoder.New(&b).Encode(&proto.FIT{Messages: append([]proto.Message{id.ToMesg(nil)}, messages...)}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// pulse has only the lower half of the time, as most messages of a watch.
func pulse(at time.Time, bpm uint8) proto.Message {
	low := uint16(at.Sub(watchStart) / time.Second) //nolint:gosec // cut on purpose
	return proto.Message{Num: mesgnum.Monitoring, Fields: []proto.Field{
		factory.CreateField(mesgnum.Monitoring, fieldnum.MonitoringTimestamp16).WithValue(low),
		factory.CreateField(mesgnum.Monitoring, fieldnum.MonitoringHeartRate).WithValue(bpm)}}
}

func dayFile(t testing.TB) []byte {
	info := mesgdef.NewMonitoringInfo(nil).SetTimestamp(evening).SetLocalTimestamp(evening.Add(2 * time.Hour))
	return fit(t, typedef.FileMonitoringB, info.ToMesg(nil),
		pulse(evening.Add(time.Minute), 60), pulse(evening.Add(2*time.Minute), 0), pulse(evening.Add(17*time.Hour), 72),
		mesgdef.NewStressLevel(nil).SetStressLevelTime(evening).SetStressLevelValue(25).ToMesg(nil),
		mesgdef.NewStressLevel(nil).SetStressLevelTime(evening.Add(time.Minute)).SetStressLevelValue(-2).ToMesg(nil),
		mesgdef.NewRespirationRate(nil).SetTimestamp(evening).SetRespirationRate(1450).ToMesg(nil),
		mesgdef.NewRespirationRate(nil).SetTimestamp(evening.Add(time.Minute)).SetRespirationRate(-200).ToMesg(nil),
		charged(evening.Add(2*time.Minute), 64), charged(evening.Add(3*time.Minute), 127),
		mesgdef.NewSpo2Data(nil).SetTimestamp(evening).SetReadingSpo2(96).ToMesg(nil))
}

func packed(t testing.TB, files map[string][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// nightFile has two stages, whose times are their ends. Garmin writes the local time as data of the events.
func nightFile(t testing.TB) []byte {
	start, end := time.Date(2026, 3, 7, 22, 0, 0, 0, time.UTC), time.Date(2026, 3, 8, 6, 0, 0, 0, time.UTC)
	event := func(at time.Time, kind typedef.EventType) proto.Message {
		local := uint32(at.Add(2*time.Hour).Sub(watchStart) / time.Second) //nolint:gosec // long before the end of the clock
		return mesgdef.NewEvent(nil).SetTimestamp(at).SetEventType(kind).SetData(local).ToMesg(nil)
	}
	return fit(t, nightly, event(start, typedef.EventTypeStart),
		mesgdef.NewSleepLevel(nil).SetTimestamp(start.Add(time.Hour)).SetSleepLevel(typedef.SleepLevelLight).ToMesg(nil),
		mesgdef.NewSleepLevel(nil).SetTimestamp(end).SetSleepLevel(typedef.SleepLevelDeep).ToMesg(nil),
		mesgdef.NewSleepAssessment(nil).SetOverallSleepScore(81).ToMesg(nil), event(end, typedef.EventTypeStop))
}

// charged is a message about stress with the Body Battery, which the library has no name for.
func charged(at time.Time, v int8) proto.Message {
	m := mesgdef.NewStressLevel(nil).SetStressLevelTime(at).SetStressLevelValue(-1).ToMesg(nil)
	m.Fields = append(m.Fields, proto.Field{FieldBase: &proto.FieldBase{Name: "unknown", Num: bodyBatteryField, Type: profile.Sint8, BaseType: basetype.Sint8, Scale: 1}, Value: proto.Int8(v)})
	return m
}

const mail = "anna_b@example.org"

// invented is an export with the names and forms of a real one.
func invented(t testing.TB) fstest.MapFS {
	f := fstest.MapFS{}
	add := func(name, content string) { f[name] = &fstest.MapFile{Data: []byte(content)} }
	f["DI_CONNECT/DI-Connect-Uploaded-Files/UploadedFiles_0-_Part1.zip"] = &fstest.MapFile{Data: packed(t, map[string][]byte{
		mail + "_100000000001.fit": dayFile(t),
		mail + "_100000000002.fit": fit(t, hrvStatus, mesgdef.NewHrvValue(nil).SetTimestamp(evening).SetValueScaled(41.3).ToMesg(nil)),
		mail + "_100000000003.fit": fit(t, 44),
		mail + "_100000000004.fit": []byte("no recording"),
		mail + "_100000000005.fit": nightFile(t),
	})}
	add("DI_CONNECT/DI-Connect-Aggregator/UDSFile_2026-01-01_2026-04-11.json", `[
		{"calendarDate":"2026-03-08","wellnessStartTimeGmt":"2026-03-07T22:00:00.0","wellnessStartTimeLocal":"2026-03-08T00:00:00.0","wellnessEndTimeGmt":"2026-03-08T22:00:00.0",
			"includesWellnessData":true,"totalSteps":8000,"totalDistanceMeters":5600,"activeKilocalories":300.5,"restingHeartRate":55,"currentDayRestingHeartRate":52,"dailyStepGoal":7500},
		{"calendarDate":"2026-03-09","includesWellnessData":false,"totalSteps":0},
		{"calendarDate":"soon","wellnessStartTimeGmt":"2026-03-09T22:00:00.0","wellnessEndTimeGmt":"2026-03-10T22:00:00.0","totalSteps":5}, 7]`)
	add("DI_CONNECT/DI-Connect-Wellness/2026-01-01_2026-04-11_100000001_sleepData.json", `[{"retro":true},
		{"calendarDate":"2026-03-08","sleepStartTimestampGMT":"2026-03-07T22:00:00.0","sleepEndTimestampGMT":"2026-03-08T06:00:00.0","deepSleepSeconds":3600,"lightSleepSeconds":18000,
			"remSleepSeconds":6000,"awakeSleepSeconds":1200,"sleepScores":{"overallScore":81},"napList":[{"napTimeSec":1200,"napStartTimestampGMT":"2026-03-08T12:00:00.0","napEndTimestampGMT":"2026-03-08T12:25:00.0"}]}]`)
	add("DI_CONNECT/DI-Connect-Wellness/"+mail+"_heartRateZones.json", `[{"zone1Floor":100}]`)
	add("DI_CONNECT/DI-Connect-Metrics/TrainingReadinessDTO_20260101_20260411_100000001.json", `[
		{"calendarDate":"2026-03-08","timestamp":"2026-03-08T06:01:00.0","inputContext":"AFTER_WAKEUP_RESET","score":70,"recoveryTime":90},
		{"calendarDate":"2026-03-08","timestamp":"2026-03-08T18:01:00.0","inputContext":"UPDATE_REALTIME_VARIABLES","score":20}]`)
	add("DI_CONNECT/DI-Connect-Metrics/MetricsAcuteTrainingLoad_20260101_20260411_100000001.json", `[
		{"calendarDate":1772928000000,"timestamp":1772960000000,"dailyTrainingLoadAcute":0},{"calendarDate":1772928000001,"timestamp":1772960000000,"dailyTrainingLoadAcute":9}]`)
	add("DI_CONNECT/DI-Connect-Metrics/EnduranceScore_20260101_20260411_100000001.json", `[
		{"calendarDate":1772928000000,"timestamp":1772960000000,"overallScore":5000},{"calendarDate":1773014400000,"timestamp":1773040000000}]`)
	add("DI_CONNECT/DI-Connect-Metrics/HillScore_20260101_20260411_100000001.json", `[{"calendarDate":1772928000000}]`)
	add("DI_CONNECT/DI-Connect-Metrics/RunRacePredictions_20260101_20260411_100000001.json", `[
		{"calendarDate":"2026-03-08","timestamp":"2026-03-08T06:01:00.0","raceTime5K":1500,"raceTime10K":3150,"raceTimeHalf":7000,"raceTimeMarathon":0},{"raceTime5K":1}]`)
	add("DI_CONNECT/DI-Connect-Metrics/MetricsHeatAltitudeAcclimation_20260101_20260411_100000001.json", `[
		{"calendarDate":"2026-03-08","timestamp":"2026-03-08T06:01:00.0","heatAcclimationPercentage":0},{"calendarDate":5}]`)
	add("DI_CONNECT/DI-Connect-Fitness/"+mail+"_1_summarizedActivities.json", `[{"summarizedActivitiesExport":[]}]`)
	add("DI_CONNECT/DI-Connect-Fitness/"+mail+"_gear.json", `[{}]`)
	add("DI_CONNECT/DI-Connect-User/user_profile.json", `{"firstName":"Anna","emailAddress":"`+mail+`","gender":"FEMALE","birthDate":"1990-01-01"}`)
	add("DI_CONNECT/DI-Connect-Social/"+mail+"-likes.json", `["Bert"]`)
	add("IT_ORDERS/orders.json", `["Watch"]`)
	return f
}

func read(t testing.TB, fsys fs.FS) (ingest.Batch, string) {
	t.Helper()
	all, bodies := ingest.Batch{Unknown: map[string]int{}}, ""
	err := Read(t.Context(), fsys, func(m ingest.Message) error {
		bodies += m.Kind + string(m.Body)
		b, err := Parser.Parse(m)
		all.Readings, all.Sessions = append(all.Readings, b.Readings...), append(all.Sessions, b.Sessions...)
		all.Deletions = append(all.Deletions, b.Deletions...)
		for k, n := range b.Unknown {
			all.Unknown[k] += n
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return all, bodies
}

func parts(s ingest.Session) string {
	if len(s.Stages) == 0 {
		return string(s.Details)
	}
	var out []string
	for _, g := range s.Stages {
		out = append(out, g.Name, g.End.Sub(g.Start).String())
	}
	return strings.Join(out, " ")
}

func describe(b ingest.Batch) (out []string) {
	for _, r := range b.Readings {
		zone := "-"
		if r.OffsetMinutes != nil {
			zone = fmt.Sprint(*r.OffsetMinutes)
		}
		out = append(out, fmt.Sprintf("%s %g %s %s+%s %s", r.Metric, r.Value, r.Unit, r.Start.Format("0102T1504"), r.End.Sub(r.Start), zone))
	}
	for _, s := range b.Sessions {
		out = append(out, fmt.Sprintf("%s%s %s+%s %s", s.Kind, s.Activity, s.Start.Format("0102T1504"), s.End.Sub(s.Start), parts(s)))
	}
	slices.Sort(out)
	return out
}

// spec: history-import/Garmin
// spec: history-import/Everything about health is kept
// spec: history-import/Nothing silently wrong
func TestExport(t *testing.T) {
	t.Parallel()
	files := invented(t)
	if !Detect(files) || Detect(fstest.MapFS{"IT_ORDERS/x.json": {}, "DI_CONNECT/DI-Connect-Social/x.json": {}}) {
		t.Error("wrong kind of export")
	}
	b, bodies := read(t, files)
	want := []string{
		"active_energy 300.5 kcal 0307T2200+24h0m0s 120",
		"body_battery 64 points 0308T2200+0s 120",
		"distance 5600 m 0307T2200+24h0m0s 120",
		"endurance_score 5000 points 0308T1200+0s 0",
		"heart_rate 60 bpm 0308T2159+0s 120",
		"heart_rate 72 bpm 0309T1458+0s 120", // the lower half of the time has started again
		"heat_acclimation 0 % 0308T1200+0s 0",
		"hrv_rmssd 41 ms 0308T2158+0s -",
		"oxygen_saturation 96 % 0308T2158+0s 120",
		"race_time_10k 3150 s 0308T1200+0s 0",
		"race_time_5k 1500 s 0308T1200+0s 0",
		"race_time_half_marathon 7000 s 0308T1200+0s 0",
		"readiness_score 70 points 0308T1200+0s 0",
		"recovery_time 90 min 0308T1200+0s 0",
		"respiratory_rate 14.5 breaths/min 0308T2158+0s 120",
		"resting_heart_rate 52 bpm 0307T2200+0s 120",
		"sleep 0307T2200+8h0m0s light 1h0m0s deep 7h0m0s",
		`sleep 0307T2200+8h0m0s {"totals":{"asleep_s":27600,"awake_s":1200,"deep_s":3600,"light_s":18000,"rem_s":6000}}`,
		"sleep_score 81 points 0308T0600+0s -",
		"sleep_score 81 points 0308T0600+0s -",
		`sleepnap 0308T1200+25m0s {"totals":{"asleep_s":1200}}`,
		"step_goal 7500 count 0307T2200+24h0m0s 120",
		"steps 8000 count 0307T2200+24h0m0s 120",
		"stress 25 points 0308T2158+0s 120",
		"training_load 0 points 0308T1200+0s 0",
	}
	if got := describe(b); !slices.Equal(got, want) {
		t.Errorf("got:\n%s", strings.Join(got, "\n"))
	}
	unknown := map[string]int{
		"UDSFile (day not clear)": 1, "UDSFile (not as expected)": 1, "TrainingReadinessDTO (later on the day)": 1, "dailyTrainingLoadAcute (day not clear)": 1,
		"RunRacePredictions (day not clear)": 1, "MetricsHeatAltitudeAcclimation (day not clear)": 1,
		"HillScore": 1, "summarizedActivities": 1, "heartRateZones": 1, "birth date and sex of the profile": 1,
		"recordings of type 44, which Garmin does not describe": 1, "recordings that cannot be read": 1,
		keep.LeftOut + "friends, devices and other details of the account":       1,
		keep.LeftOut + "name and other details of the profile":                   1,
		keep.LeftOut + "other services of Garmin, such as shop, maps and flying": 1,
	}
	if !maps.Equal(b.Unknown, unknown) {
		t.Errorf("not shown: %v", b.Unknown)
	}
	if !strings.Contains(bodies, "1990-01-01") {
		t.Error("the birth date is lost")
	}
	for _, private := range []string{"Anna", "anna_b", "example.org", "Bert"} {
		if strings.Contains(bodies, private) {
			t.Errorf("%s is stored", private)
		}
	}
	if _, again := read(t, invented(t)); again != bodies {
		t.Error("the messages differ")
	}
}

// The list and the recording have to agree on the name and the version, or a night counts twice.
//
// spec: history-import/Undescribed data of Garmin
func TestOneNight(t *testing.T) {
	t.Parallel()
	b, _ := read(t, invented(t))
	var nights []ingest.Record
	for _, s := range b.Sessions {
		if s.Activity == "" {
			nights = append(nights, s.Record)
		}
	}
	if len(nights) != 2 || nights[0] != nights[1] || nights[0].ID != "night:2026-03-08T06:00:00Z" {
		t.Errorf("%+v", nights)
	}
	if want := []ingest.Deletion{{Provider: source.Provider, RecordID: "sleep:2026-03-08"}}; !slices.Equal(b.Deletions, want) {
		t.Errorf("the night of version 1 stays: %v", b.Deletions)
	}
}

// Somebody who unpacks the file and packs the folder again gets one more folder.
//
// spec: history-import/Garmin
func TestPackedAgain(t *testing.T) {
	t.Parallel()
	f, deeper := invented(t), fstest.MapFS{}
	for name, one := range f {
		deeper["my export/"+name] = one
	}
	a, _ := read(t, f)
	b, _ := read(t, deeper)
	if !Detect(deeper) || !slices.Equal(describe(a), describe(b)) {
		t.Error("not the same")
	}
}

// spec: history-import/Untrusted files
// spec: history-import/Nothing silently wrong
func TestBrokenParts(t *testing.T) {
	t.Parallel()
	const parts = "DI_CONNECT/DI-Connect-Uploaded-Files/"
	good := dayFile(t)
	for name, c := range map[string]struct {
		file string
		body []byte
		want int
		seen string
	}{
		"no archive":  {parts + "a.zip", []byte("PK"), 0, keep.LeftOut + "recordings of the watch (damaged)"},
		"bomb":        {parts + "a.zip", twice(t, bytes.Repeat([]byte{0}, 8<<20)), 0, keep.LeftOut + "recordings of the watch (too large)"},
		"cut":         {parts + "a.zip", packed(t, map[string][]byte{"1.fit": good[:len(good)/2]}), 0, ""},
		"no list":     {"DI_CONNECT/DI-Connect-Aggregator/UDSFile_1.json", []byte(`{"a":1}`), 0, keep.LeftOut + "UDSFile (the rest of a damaged file)"},
		"cut list":    {"DI_CONNECT/DI-Connect-Wellness/1_sleepData.json", []byte(`[{"retro":true},{"cal`), 0, keep.LeftOut + "sleepData (the rest of a damaged file)"},
		"strange one": {"DI_CONNECT/DI-Connect-Metrics/<b>x.json", []byte(`[1,2,3]`), 0, "other files"},
	} {
		all := ingest.Batch{Unknown: map[string]int{}}
		err := Read(t.Context(), fstest.MapFS{c.file: {Data: c.body}}, func(m ingest.Message) error {
			b, err := Parser.Parse(m)
			if name == "cut" && err == nil {
				t.Error("half a recording was read")
			}
			all.Readings = append(all.Readings, b.Readings...)
			maps.Copy(all.Unknown, b.Unknown)
			return nil
		})
		if err != nil || len(all.Readings) != c.want || c.seen != "" && all.Unknown[c.seen] == 0 {
			t.Errorf("%s: %d readings, %v, %v", name, len(all.Readings), all.Unknown, err)
		}
	}
	for _, m := range []ingest.Message{{Kind: "else"}, {Kind: left, Body: []byte("secret")}, {Kind: days, Body: []byte("secret")},
		{Kind: monitoring, Body: []byte("secret")}, {Kind: hrv}, {Kind: load, Body: []byte("secret")}} {
		if _, err := Parser.Parse(m); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v", m.Kind, err)
		}
	}
}

func twice(t testing.TB, body []byte) []byte {
	return packed(t, map[string][]byte{"1.fit": body, "2.fit": body})
}

// spec: history-import/Untrusted files
func TestStops(t *testing.T) {
	t.Parallel()
	limit := errors.New("limit")
	if err := Read(t.Context(), invented(t), func(ingest.Message) error { return limit }); !errors.Is(err, limit) {
		t.Errorf("error: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Read(ctx, invented(t), func(ingest.Message) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("error: %v", err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(dayFile(f), "[]")
	f.Add(nightFile(f), "[]")
	f.Add([]byte{}, `[{"calendarDate":"2026-03-08"}]`)
	f.Fuzz(func(_ *testing.T, recording []byte, list string) {
		_ = fileType(recording)
		_, _ = Parser.Parse(ingest.Message{Kind: monitoring, Body: recording})
		p := parser{ingest.Batch{Unknown: map[string]int{}}}
		_, _, _ = p.stages(recording), p.races([]byte(list)), p.heat([]byte(list))
		for _, kind := range []string{days, sleep, readiness, load, endurance, left} {
			_, _ = Parser.Parse(ingest.Message{Kind: kind, Body: []byte(list)})
		}
	})
}
