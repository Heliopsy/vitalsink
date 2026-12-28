package zepp

import (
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

	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

const stamp = "_1773144000000.csv"

func file(f fstest.MapFS, table, content string) {
	f["1000000001_1773144000000/"+table+"/"+table+stamp] = &fstest.MapFile{Data: []byte("\ufeff" + content)}
}

// minutes writes a night as the table with its minutes does, in local time.
func minutes(from string, n int) string {
	at, err := time.Parse("2006-01-02 15:04", from)
	if err != nil {
		panic(err)
	}
	var b strings.Builder
	for range n {
		b.WriteString(at.Format("2006-01-02,15:04") + ",LIGHT,55,\n")
		at = at.Add(time.Minute)
	}
	return b.String()
}

const minuteHead = "date,time,stage,hr,respiratory_rate\n"

// export is invented, with the columns that others describe.
func export() fstest.MapFS {
	f := fstest.MapFS{}
	file(f, "ACTIVITY", "date,steps,distance,runDistance,calories\n2026-03-08,8000,5600,120,210\n2026-03-09,0,0,0,0\n2026-03-10,900,640,0,30\nsoon,5,5,0,0\n")
	file(f, "ACTIVITY_MINUTE", "date,time,steps\n2026-03-08,08:00,90\n")
	file(f, "ACTIVITY_STAGE", "date,start,stop,distance,calories,steps\n2026-03-08,08:00,08:10,600,30,900\n")
	file(f, "BODY", "time,weight,height,bmi,fatRate,bodyWaterRate,boneMass,metabolism,muscleRate,visceralFat\n"+
		"2026-03-08 06:30:00+0000,70.5,175.0,23.0,20.5,55.1,2.9,1600.0,40.0,7.0\n2026-03-09 06:30:00+0000,70.1,null,null,null,null,null,null,null,null\n2026-03-09 06:30:00,70.1,,,,,,,,\n")
	file(f, "HEARTRATE", "time,heartRate\n2026-03-08 07:00:00+0000,61\n")
	file(f, "HEARTRATE_AUTO", "date,time,heartRate\n2026-03-08,08:00,77\n")
	file(f, "HEALTH_DATA", "date,time,arm,calf,chest,hip,thigh,waist\n")
	file(f, "SLEEP", "date,deepSleepTime,shallowSleepTime,wakeTime,start,stop,REMTime,naps\n"+
		`2026-03-08,60,300,20,2026-03-07 22:00:00+0000,2026-03-08 06:00:00+0000,100,"[{\"start\":\"2026-03-08 12:00:00+0000\",\"end\":\"2026-03-08 12:20:00+0000\"}]"`+"\n"+
		"2026-03-09,0,0,0,2026-03-08 23:00:00+0000,2026-03-08 23:00:00+0000,0,[]\n"+
		"2026-03-10,400,400,0,2026-03-09 22:00:00+0000,2026-03-10 04:00:00+0000,0,\n")
	file(f, "SLEEP_MINUTE", minuteHead+minutes("2026-03-07 23:00", 480))
	file(f, "SPORT", "type,startTime,sportTime(s),maxPace(/meter),minPace(/meter),distance(m),avgPace(/meter),calories(kcal)\n"+
		"1,2026-03-08 16:00:00+0000,1800,0.3,0.5,5000.0,0.36,300.0\n52,2026-03-09 16:00:00+0000,600,0,0,0.0,0,50.0\n1,2026-03-09 17:00:00+0000,0,0,0,0,0,0\n")
	file(f, "USER", "userId,gender,height,weight,nickName,avatar,birthday\n1000000001,1,175,70,Anna,https://example.org/anna.png,1990-01\n")
	f["__MACOSX/1000000001_1773144000000/SLEEP/._SLEEP"+stamp] = &fstest.MapFile{Data: []byte{0, 5, 22, 7}}
	return f
}

func read(t *testing.T, fsys fs.FS) (ingest.Batch, string) {
	t.Helper()
	all, bodies := ingest.Batch{Unknown: map[string]int{}}, ""
	err := Read(t.Context(), fsys, func(m ingest.Message) error {
		bodies += m.Kind + string(m.Body)
		b, err := Parser.Parse(m)
		all.Readings, all.Sessions = append(all.Readings, b.Readings...), append(all.Sessions, b.Sessions...)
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

func describe(b ingest.Batch) (out []string) {
	for _, r := range b.Readings {
		zone := "-"
		if r.OffsetMinutes != nil {
			zone = fmt.Sprint(*r.OffsetMinutes)
		}
		out = append(out, fmt.Sprintf("%s %g %s %s+%s %s", r.Metric, r.Value, r.Unit, r.Start.Format("0102T1504"), r.End.Sub(r.Start), zone))
	}
	for _, s := range b.Sessions {
		out = append(out, fmt.Sprintf("%s%s %s+%s %s", s.Kind, s.Activity, s.Start.Format("0102T1504"), s.End.Sub(s.Start), s.Details))
	}
	slices.Sort(out)
	return out
}

// spec: history-import/Zepp Life
// spec: history-import/Everything about health is kept
// spec: history-import/Nothing silently wrong
func TestExport(t *testing.T) {
	t.Parallel()
	if !Detect(export()) || Detect(fstest.MapFS{"ACTIVITY/ACTIVITY.csv": {}, "USER/USER" + stamp: {}, "sleep_2026.csv": {}}) {
		t.Error("wrong kind of export")
	}
	b, bodies := read(t, export())
	want := []string{
		"body_fat 20.5 % 0308T0630+0s -",
		"body_water 55.1 % 0308T0630+0s -",
		"bone_mass 2.9 kg 0308T0630+0s -",
		"distance 5600 m 0308T0000+24h0m0s 0",
		"distance 640 m 0310T0000+24h0m0s 0",
		"heart_rate 61 bpm 0308T0700+0s -",
		`sleep 0307T2200+8h0m0s {"totals":{"asleep_s":27600,"awake_s":1200,"deep_s":3600,"light_s":18000,"rem_s":6000}}`,
		"sleep 0309T2200+6h0m0s null",
		"steps 8000 count 0308T0000+24h0m0s 0",
		"steps 900 count 0310T0000+24h0m0s 0",
		"weight 70.1 kg 0309T0630+0s -",
		"weight 70.5 kg 0308T0630+0s -",
		`workoutrunning 0308T1600+30m0s {"totals":{"distance_m":5000,"energy_kcal":300}}`,
		`workoutworkout_type_52 0309T1600+10m0s {"totals":{"energy_kcal":50}}`,
	}
	if got := describe(b); !slices.Equal(got, want) {
		t.Errorf("got:\n%s", strings.Join(got, "\n"))
	}
	unknown := map[string]int{
		"activity (day not clear)": 1, "activity (calories and running distance)": 2, "body (time not clear)": 1,
		"body (height, BMI, muscle, metabolism and visceral fat)": 1, "sleep (naps, meaning not clear)": 1, "sleep (stages longer than the night)": 1,
		"sport (pace)": 1, "sport (time not clear)": 1, "name of the workout type 52": 1,
		"activity_minute (the steps of activity once more)": 1, "activity_stage (the steps of activity once more)": 1,
		"heartrate_auto (local times, but the file names no time zone)": 1, "sleep_minute (local times, but the file names no time zone)": 1,
		"birth date, sex, height and weight of the profile": 1, keep.LeftOut + "user (name and other details)": 1,
	}
	if !maps.Equal(b.Unknown, unknown) {
		t.Errorf("not shown: %v", b.Unknown)
	}
	for _, kept := range []string{"08:00,77", "08:00,90", "08:10,600", "1990-01", "visceralFat", "12:20:00"} {
		if !strings.Contains(bodies, kept) {
			t.Errorf("%s is lost", kept)
		}
	}
	if strings.Contains(bodies, "Anna") || strings.Contains(bodies, "anna.png") || strings.Contains(bodies, "1000000001") {
		t.Error("details of a person are stored")
	}
	if _, again := read(t, export()); again != bodies {
		t.Error("the messages differ")
	}
}

// Files of some years ago have other columns, and seconds as times.
//
// spec: history-import/Zepp Life
func TestOlderFiles(t *testing.T) {
	t.Parallel()
	f := fstest.MapFS{}
	file(f, "ACTIVITY", "date,lastSyncTime,steps,distance,runDistance,calories\r\n2018-05-01,1525200000,5000,3500,0,0\r\n")
	file(f, "SLEEP", "date,lastSyncTime,deepSleepTime,shallowSleepTime,wakeTime,start,stop\n2018-05-02,1525248000,90,330,0,1525212000,1525237200\n")
	file(f, "SPORT", "type,startTime,sportTime,distance,maxPace,minPace,avgPace,calories\n6,1525260000,1200,1500,0,0,0,80\n")
	file(f, "BODY", "timestamp,weight,height,bmi,fatRate\n1525240800,71,175,23,null\n")
	b, _ := read(t, f)
	want := []string{
		"distance 3500 m 0501T0000+24h0m0s 0",
		`sleep 0501T2200+7h0m0s {"totals":{"asleep_s":25200,"deep_s":5400,"light_s":19800}}`,
		"steps 5000 count 0501T0000+24h0m0s 0",
		"weight 71 kg 0502T0600+0s -",
		`workoutwalking 0502T1120+20m0s {"totals":{"distance_m":1500,"energy_kcal":80}}`,
	}
	if got := describe(b); !slices.Equal(got, want) {
		t.Errorf("got:\n%s", strings.Join(got, "\n"))
	}
}

// Some exports have the nights on another day than their minutes. Which is right is not known.
//
// spec: history-import/Zepp Life
func TestNightsOnTheWrongDay(t *testing.T) {
	t.Parallel()
	nights := "date,deepSleepTime,shallowSleepTime,wakeTime,start,stop,REMTime,naps\n" +
		"2026-03-08,60,400,0,2026-03-07 22:00:00+0000,2026-03-08 06:00:00+0000,0,\n" +
		"2026-03-09,60,300,0,2026-03-08 23:00:00+0000,2026-03-09 06:00:00+0000,0,\n"
	for name, c := range map[string]struct {
		minutes string
		nights  int
	}{
		"same day in the west": {minutes("2026-03-07 14:00", 480) + minutes("2026-03-08 15:00", 420), 2},
		"same day in the east": {minutes("2026-03-08 09:00", 480) + minutes("2026-03-09 10:00", 420), 2},
		"a day later":          {minutes("2026-03-08 23:00", 480) + minutes("2026-03-10 00:00", 420), 0},
		// 02:00 is 4 hours ahead of UTC, and here a day too early.
		"a day earlier":         {minutes("2026-03-07 02:00", 480) + minutes("2026-03-08 03:00", 420), 0},
		"nothing to compare to": {minutes("2026-03-07 23:00", 30), 2},
		"no minutes":            {"", 2},
	} {
		f := fstest.MapFS{}
		file(f, "SLEEP", nights)
		file(f, "SLEEP_MINUTE", minuteHead+c.minutes)
		b, bodies := read(t, f)
		if len(b.Sessions) != c.nights || (b.Unknown["sleep (on other days than in sleep_minute)"] == 1) != (c.nights == 0) || !strings.Contains(bodies, "2026-03-09,60,300") {
			t.Errorf("%s: %d nights, %v", name, len(b.Sessions), b.Unknown)
		}
	}
}

// spec: history-import/Untrusted files
// spec: history-import/Nothing silently wrong
func TestBrokenTables(t *testing.T) {
	t.Parallel()
	const head, good = "date,steps,distance\n", "2026-03-08,10,0\n"
	for name, c := range map[string]struct {
		body string
		want int
		seen string
	}{
		"other columns":   {"date,steps,distance(km)\n" + good, 0, "activity (columns not as expected)"},
		"decimal comma":   {head + "2026-03-08,10,5,3\n" + good, 1, "activity (broken row)"},
		"open quote":      {head + "2026-03-08,\"10,0\n" + good + good, 2, "activity (broken row)"},
		"impossible":      {head + "2026-03-08,NaN,Inf\n2026-03-08,-5,1e999\n1999-01-01,5,5\n", 0, "activity (day not clear)"},
		"endless line":    {head + good + strings.Repeat("x", 2<<20), 1, keep.LeftOut + "activity (the rest of a damaged file)"},
		"other encoding":  {"\xff\xfed\x00a\x00\n\x00\x01\n", 0, "activity (columns not as expected)"},
		"only the header": {head, 0, ""},
		"nothing":         {"", 0, ""},
	} {
		b, _ := read(t, fstest.MapFS{"ACTIVITY" + stamp: {Data: []byte(c.body)}})
		if len(b.Readings) != c.want || (c.seen == "") != (len(b.Unknown) == 0) || c.seen != "" && b.Unknown[c.seen] == 0 {
			t.Errorf("%s: %d readings, %v", name, len(b.Readings), b.Unknown)
		}
	}
	for _, m := range []ingest.Message{{Kind: "else"}, {Kind: left, Body: []byte(`secret`)}, {Kind: keep.Kind, Body: []byte(`secret`)}} {
		if _, err := Parser.Parse(m); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v", m.Kind, err)
		}
	}
}

// spec: history-import/Untrusted files
func TestStops(t *testing.T) {
	t.Parallel()
	limit := errors.New("limit")
	if err := Read(t.Context(), export(), func(ingest.Message) error { return limit }); !errors.Is(err, limit) {
		t.Errorf("error: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Read(ctx, export(), func(ingest.Message) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("error: %v", err)
	}
	// A table that is made to need a comparison of everything with everything.
	f := fstest.MapFS{}
	file(f, "SLEEP", "start,stop,deepSleepTime,shallowSleepTime\n"+strings.Repeat("2026-03-07 22:00:00+0000,2026-03-08 06:00:00+0000,1,1\n", 50_000))
	file(f, "SLEEP_MINUTE", minuteHead+strings.Repeat("2026-03-07,23:00,DEEP,,\n2026-03-07,22:00,DEEP,,\n", 60_000))
	began := time.Now()
	read(t, f)
	if took := time.Since(began); took > 30*time.Second {
		t.Errorf("took %s", took)
	}
}

func FuzzRead(f *testing.F) {
	for _, one := range export() {
		f.Add(string(one.Data))
	}
	f.Fuzz(func(t *testing.T, table string) {
		fsys := fstest.MapFS{}
		for _, name := range append([]string{sleepMinute, heartRateAuto, user}, shown...) {
			fsys[name+stamp] = &fstest.MapFile{Data: []byte(table)}
		}
		_, bodies := read(t, fsys)
		if _, again := read(t, fsys); again != bodies {
			t.Error("the messages differ")
		}
	})
}
