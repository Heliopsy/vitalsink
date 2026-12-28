package apple

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/summary"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

const (
	head = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE HealthData [
<!-- HealthKit Export Version: 14 -->
<!ELEMENT HealthData (ExportDate,Me,(Record|Workout)*)>
<!ATTLIST HealthData
  locale CDATA #REQUIRED
>
]>
<HealthData locale="en_GB">
 <ExportDate value="2026-06-03 12:00:00 +0200"/>
 <Me HKCharacteristicTypeIdentifierDateOfBirth="1990-01-01"/>
`
	tail = "</HealthData>\n"
)

// device has another memory address each time, like in real files.
func device(address int64, model string) string {
	kind, _, _ := strings.Cut(model, ",")
	return fmt.Sprintf(`&lt;&lt;HKDevice: 0x%x&gt;, name:Anna’s %s, manufacturer:Apple Inc., model:%s, hardware:%s, software:26.5&gt;`, address, kind, kind, model)
}

var address atomic.Int64

// rec is a record of the invented watch.
func rec(kind, unit, value, start, end, inside string) string {
	return record("Anna’s Apple Watch", "Watch7,8", kind, unit, value, start, end, inside)
}

func record(app, model, kind, unit, value, start, end, inside string) string {
	s := fmt.Sprintf(` <Record type="HK%s" sourceName="%s" sourceVersion="26.5" device="%s"`, kind, app, device(address.Add(0x40), model))
	if unit != "" {
		s += fmt.Sprintf(` unit="%s"`, unit)
	}
	s += fmt.Sprintf(` creationDate="%s" startDate="%s" endDate="%s" value="%s"`, end, start, end, value)
	if inside != "" {
		return s + ">\n  " + inside + "\n </Record>\n"
	}
	return s + "/>\n"
}

const (
	q      = "QuantityTypeIdentifier"
	berlin = `<MetadataEntry key="HKTimeZone" value="Europe/Berlin"/>`
)

func at(clock string) string { return "2026-06-01 " + clock + " +0200" }

func asleep(stage, from, to string) string {
	return rec("CategoryTypeIdentifierSleepAnalysis", "", "HKCategoryValueSleepAnalysis"+stage, from, to, berlin)
}

// The elements of two invented days.
func elements() []string {
	return []string{
		rec(q+"StepCount", "count", "500", at("08:00:00"), at("08:10:00"), ""),
		record("Anna’s iPhone", "iPhone17,1", q+"StepCount", "count", "450", at("08:01:00"), at("08:09:00"), ""),
		rec(q+"DistanceWalkingRunning", "km", "0.4", at("08:00:00"), at("08:10:00"), ""),
		rec(q+"FlightsClimbed", "count", "2", at("08:00:00"), at("08:10:00"), ""),
		rec(q+"ActiveEnergyBurned", "Cal", "30", at("08:00:00"), at("08:10:00"), ""),
		rec(q+"BasalEnergyBurned", "kJ", "41.84", at("08:00:00"), at("08:10:00"), ""),
		rec(q+"HeartRate", "count/min", "62", at("07:00:00"), at("07:00:00"), `<MetadataEntry key="HKMetadataKeyHeartRateMotionContext" value="1"/>`),
		rec(q+"HeartRate", "count/min", "130", at("18:00:01"), at("18:00:01"), ""),
		rec(q+"HeartRate", "count/min", "141.5", at("18:00:06"), at("18:00:06"), ""),
		record("Belt &amp; Co", "", q+"HeartRate", "count/min", "99", at("18:00:03"), at("18:00:03"), ""),
		rec(q+"RestingHeartRate", "count/min", "55", at("00:00:00"), at("20:00:00"), ""),
		rec(q+"HeartRateVariabilitySDNN", "ms", "45.5", at("03:00:00"), at("03:01:00"),
			`<HeartRateVariabilityMetadataList><InstantaneousBeatsPerMinute bpm="60" time="3:00:01,10 AM"/></HeartRateVariabilityMetadataList>`+berlin),
		rec(q+"OxygenSaturation", "%", "0.97", at("03:00:00"), at("03:00:00"), ""),
		rec(q+"RespiratoryRate", "count/min", "14.5", at("03:00:00"), at("03:00:00"), ""),
		rec(q+"VO2Max", "mL/min·kg", "42.1", at("19:00:00"), at("19:00:00"), ""),
		rec(q+"BodyMass", "lb", "150", at("07:05:00"), at("07:05:00"), ""),
		rec(q+"BloodGlucose", "mmol&lt;180.1558800000541&gt;/L", "5.5", at("07:05:00"), at("07:05:00"), ""),
		rec(q+"BodyTemperature", "degF", "98.6", at("07:05:00"), at("07:05:00"), ""),
		rec(q+"BloodPressureSystolic", "mmHg", "118", at("07:06:00"), at("07:06:00"), ""),
		rec(q+"BloodPressureDiastolic", "mmHg", "76", at("07:06:00"), at("07:06:00"), ""),
		rec(q+"AppleExerciseTime", "min", "1", at("18:01:00"), at("18:02:00"), ""),
		rec("CategoryTypeIdentifierMindfulSession", "", "HKCategoryValueNotApplicable", at("12:00:00"), at("12:05:00"), ""),
		// The end of the night comes first, and lying in bed covers the start.
		asleep("AsleepREM", at("03:00:00"), at("06:00:00")),
		asleep("InBed", "2026-05-31 23:00:00 +0200", at("00:30:00")),
		asleep("AsleepCore", "2026-05-31 23:30:00 +0200", at("02:00:00")),
		asleep("Awake", at("01:00:00"), at("01:10:00")),
		asleep("AsleepDeep", at("02:00:00"), at("03:00:00")),
		asleep("AsleepUnspecified", at("14:00:00"), at("14:20:00")),
		` <Correlation type="HKCorrelationTypeIdentifierBloodPressure" sourceName="x" startDate="` + at("07:06:00") + `" endDate="` + at("07:06:00") + `">` +
			rec(q+"BloodPressureSystolic", "mmHg", "118", at("07:06:00"), at("07:06:00"), "") + " </Correlation>\n",
		` <Workout workoutActivityType="HKWorkoutActivityTypeRunning" duration="29.5" durationUnit="min" sourceName="Anna’s Apple Watch" device="` + device(7, "Watch7,8") +
			`" creationDate="` + at("18:31:00") + `" startDate="` + at("18:00:00") + `" endDate="` + at("18:30:00") + `">
  <MetadataEntry key="HKTimeZone" value="Europe/Berlin"/>
  <MetadataEntry key="HKElevationAscended" value="4321 cm"/>
  <WorkoutActivity uuid="A" startDate="` + at("18:00:00") + `"><WorkoutStatistics type="HKQuantityTypeIdentifierActiveEnergyBurned" sum="9" unit="kcal"/></WorkoutActivity>
  <WorkoutStatistics type="HKQuantityTypeIdentifierHeartRate" average="140" minimum="100" maximum="160" unit="count/min"/>
  <WorkoutStatistics type="HKQuantityTypeIdentifierActiveEnergyBurned" sum="300" unit="Cal"/>
  <WorkoutStatistics type="HKQuantityTypeIdentifierDistanceWalkingRunning" sum="5" unit="km"/>
  <WorkoutRoute sourceName="x"><FileReference path="/workout-routes/route_2026-06-01_6.30pm.gpx"/></WorkoutRoute>
 </Workout>
`,
		` <Workout workoutActivityType="HKWorkoutActivityTypeCycling" duration="10" durationUnit="min" totalDistance="2" totalDistanceUnit="mi" totalEnergyBurned="41.84" totalEnergyBurnedUnit="kJ" sourceName="Old" startDate="` + at("10:00:00") + `" endDate="` + at("10:10:00") + `"/>
`,
		` <ActivitySummary dateComponents="2026-06-01" activeEnergyBurned="400" activeEnergyBurnedUnit="kcal"/>
 <ActivitySummary dateComponents="2026-06-02" activeEnergyBurned="0" activeEnergyBurnedUnit="kcal"/>
`,
	}
}

const gpx = `<?xml version="1.0" encoding="UTF-8"?>
<gpx version="1.1" xmlns="http://www.topografix.com/GPX/1/1"><trk><trkseg>
<trkpt lon="2.5" lat="1.5"><ele>30.5</ele><time>2026-06-01T16:00:01Z</time><extensions><speed>2.5</speed><hAcc>4</hAcc></extensions></trkpt>
<trkpt lon="2.6" lat="1.6"><ele>31</ele><time>2026-06-01T16:00:02Z</time><extensions><speed>-1</speed></extensions></trkpt>
<trkpt lon="2.6" lat="1.6"><time>2026-06-01T10:00:00Z</time></trkpt>
</trkseg></trk></gpx>
`

func files(xml string) fstest.MapFS {
	return fstest.MapFS{
		"apple_health_export/Export.xml":                                   {Data: []byte(xml)},
		"apple_health_export/export_cda.xml":                               {Data: []byte("<ClinicalDocument/>")},
		"apple_health_export/workout-routes/route_2026-06-01_6.30pm.gpx":   {Data: []byte(gpx)},
		"apple_health_export/electrocardiograms/ecg_2026-06-01.csv":        {Data: []byte("x")},
		"apple_health_export/clinical-records/Observation-0000000000.json": {Data: []byte("{}")},
	}
}

func export() fstest.MapFS { return files(head + strings.Join(elements(), "") + tail) }

func read(t *testing.T, fsys fs.FS) []ingest.Message {
	t.Helper()
	var out []ingest.Message
	if err := Read(t.Context(), fsys, func(m ingest.Message) error { out = append(out, m); return nil }); err != nil {
		t.Fatal(err)
	}
	return out
}

func parsed(t *testing.T, messages []ingest.Message) ingest.Batch {
	t.Helper()
	all := ingest.Batch{Unknown: map[string]int{}}
	for _, m := range messages {
		b, err := Parser.Parse(m)
		if err != nil {
			t.Fatal(err)
		}
		all.Readings, all.Sessions = append(all.Readings, b.Readings...), append(all.Sessions, b.Sessions...)
		for k, n := range b.Unknown {
			all.Unknown[k] += n
		}
	}
	return all
}

func offset(o *int) string {
	if o == nil {
		return "-"
	}
	return fmt.Sprint(*o)
}

func lines(b ingest.Batch) (readings, sessions []string) {
	for _, r := range b.Readings {
		readings = append(readings, fmt.Sprintf("%s %v %s %s+%s %s %s", r.Metric, r.Value, r.Unit,
			r.Start.Format("0102T1504"), r.End.Sub(r.Start), offset(r.OffsetMinutes), r.Source.Device))
	}
	for _, s := range b.Sessions {
		line := fmt.Sprintf("%s %s %s+%s %s %s", s.Kind, s.Activity, s.Start.Format("0102T1504"), s.End.Sub(s.Start), offset(s.OffsetMinutes), s.Source.Device)
		for _, g := range s.Stages {
			line += fmt.Sprintf(" %s:%v", g.Name, g.End.Sub(g.Start).Minutes())
		}
		sessions = append(sessions, line+" "+string(s.Details))
	}
	slices.Sort(readings)
	slices.Sort(sessions)
	return readings, sessions
}

func compare(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// spec: history-import/Samsung Health and Apple Health
func TestExport(t *testing.T) {
	t.Parallel()
	b := parsed(t, read(t, export()))
	readings, sessions := lines(b)
	compare(t, readings, []string{
		"active_energy 30 kcal 0601T0600+10m0s - Watch7,8",
		"active_energy 400 kcal 0601T0000+24h0m0s 0 all devices",
		"blood_glucose 5.5 mmol/L 0601T0505+0s - Watch7,8",
		"blood_pressure_diastolic 76 mmHg 0601T0506+0s - Watch7,8",
		"blood_pressure_systolic 118 mmHg 0601T0506+0s - Watch7,8",
		"body_temperature 98.6 degF 0601T0505+0s - Watch7,8",
		"distance 0.4 km 0601T0600+10m0s - Watch7,8",
		"floors 2 count 0601T0600+10m0s - Watch7,8",
		"heart_rate 130 bpm 0601T1600+0s - Watch7,8",
		"heart_rate 141.5 bpm 0601T1600+0s - Watch7,8",
		"heart_rate 62 bpm 0601T0500+0s - Watch7,8",
		"heart_rate 99 bpm 0601T1600+0s - ",
		"hrv_sdnn 45.5 ms 0601T0100+1m0s 120 Watch7,8",
		"oxygen_saturation 0.97 fraction 0601T0100+0s - Watch7,8",
		"respiratory_rate 14.5 breaths/min 0601T0100+0s - Watch7,8",
		"resting_energy 41.84 kJ 0601T0600+10m0s - Watch7,8",
		"resting_heart_rate 55 bpm 0531T2200+20h0m0s - Watch7,8",
		"steps 450 count 0601T0601+8m0s - iPhone17,1",
		"steps 500 count 0601T0600+10m0s - Watch7,8",
		"vo2_max 42.1 mL/kg/min 0601T1700+0s - Watch7,8",
		"weight 150 lb 0601T0505+0s - Watch7,8",
	})
	compare(t, sessions, []string{
		"sleep  0531T2100+7h0m0s 120 Watch7,8 in_bed:30 light:90 awake:10 light:50 deep:60 rem:180 ",
		"sleep  0601T1200+20m0s 120 Watch7,8 sleeping:20 ",
		`workout biking 0601T0800+10m0s -  {"totals":{"distance_m":3218.688,"energy_kcal":10,"duration_s":600}}`,
		`workout running 0601T1600+30m0s 120 Watch7,8 {"totals":{"distance_m":5000,"energy_kcal":300,"avg_hr":140,"max_hr":160,"heartRateMin":100,"elevation_gain_m":43.21,"duration_s":1770},` +
			`"curve":[{"t":1,"hr":130,"speed":2.5,"lat":1.5,"lon":2.5,"alt":30.5},{"t":2,"lat":1.6,"lon":2.6,"alt":31},{"t":6,"hr":141.5}]}`,
	})
	want := map[string]int{
		"HKQuantityTypeIdentifierAppleExerciseTime": 1, "HKCategoryTypeIdentifierMindfulSession": 1, "HKCorrelationTypeIdentifierBloodPressure": 1,
		"birth date, sex and other facts of the profile": 1, "electrocardiograms": 1, "documents of doctors": 1, "export_cda.xml, a second form of some values": 1,
	}
	if !maps.Equal(b.Unknown, want) {
		t.Errorf("unknown: %v", b.Unknown)
	}
	for _, r := range b.Readings {
		if r.Start.Equal(time.Date(2026, 6, 1, 16, 0, 3, 0, time.UTC)) && r.Source.App != "Belt & Co" {
			t.Errorf("app %q", r.Source.App)
		}
	}
}

// spec: history-import/Samsung Health and Apple Health
func TestDetect(t *testing.T) {
	t.Parallel()
	xml := &fstest.MapFile{Data: []byte(head + tail)}
	for name, c := range map[string]struct {
		files fstest.MapFS
		want  bool
	}{
		"English":        {fstest.MapFS{"apple_health_export/export.xml": xml}, true},
		"Norwegian":      {fstest.MapFS{"eksport.xml": xml}, true},
		"Chinese":        {fstest.MapFS{"apple_health_export/导出.xml": xml}, true},
		"only documents": {fstest.MapFS{"export_cda.xml": xml}, false},
		"other XML":      {fstest.MapFS{"export.xml": {Data: []byte("<Export/>")}}, false},
		"nothing":        {fstest.MapFS{}, false},
	} {
		if Detect(c.files) != c.want {
			t.Error(name)
		}
	}
	if err := Read(t.Context(), fstest.MapFS{}, nil); err == nil {
		t.Error("read an empty folder")
	}
}

func records(b ingest.Batch) map[string]string {
	out := map[string]string{}
	for _, r := range b.Readings {
		out[r.Metric+" "+r.ID+" "+r.Source.Device+r.Source.App] = fmt.Sprint(r.Value, r.Version.Unix())
	}
	for _, s := range b.Sessions {
		out[s.Kind+" "+s.ID+" "+s.Source.Device] = fmt.Sprint(s.End.Unix(), s.Version.Unix(), len(s.Stages))
	}
	return out
}

// The same file gives the same messages. A later one, written in another time zone and
// with new memory addresses, gives the same records.
//
// spec: history-import/Same file again
// spec: history-import/Everything about health is kept
func TestSameRecordsEveryTime(t *testing.T) {
	t.Parallel()
	one := export()
	first, second := read(t, one), read(t, one)
	if !slices.EqualFunc(first, second, func(a, b ingest.Message) bool { return bytes.Equal(a.Body, b.Body) }) {
		t.Error("the messages differ")
	}
	all := ""
	for _, m := range first {
		all += string(m.Body)
	}
	for _, kept := range []string{"1990-01-01", "MindfulSession", "HKCorrelationTypeIdentifierBloodPressure", "Observation-0000000000.json", "ecg_2026-06-01.csv"} {
		if !strings.Contains(all, kept) {
			t.Errorf("%s is lost", kept)
		}
	}
	dates := regexp.MustCompile(`2026-0\d-\d\d \d\d:\d\d:\d\d \+0200`)
	winter := dates.ReplaceAllStringFunc(strings.Join(elements(), ""), func(s string) string {
		moment, err := time.Parse(timeForm, s)
		if err != nil {
			t.Error(err)
		}
		return moment.In(time.FixedZone("", 3600)).Format(timeForm)
	})
	winter += rec(q+"StepCount", "count", "10", "2026-07-01 08:00:00 +0100", "2026-07-01 08:01:00 +0100", "")
	a, b := records(parsed(t, first)), records(parsed(t, read(t, files(head+winter+tail))))
	if len(b) != len(a)+1 {
		t.Errorf("%d records, then %d", len(a), len(b))
	}
	for k, v := range a {
		if b[k] != v {
			t.Errorf("%s: %q, then %q", k, v, b[k])
		}
	}
}

// spec: history-import/Untrusted files
func TestBrokenElements(t *testing.T) {
	t.Parallel()
	good := func(minute int) string {
		clock := at(fmt.Sprintf("08:%02d:00", minute))
		return rec(q+"StepCount", "count", "5", clock, clock, "")
	}
	open := strings.TrimSuffix(good(1), "/>\n") + ">\n"
	for name, c := range map[string]struct {
		xml  string
		want int
		seen string
	}{
		"start twice":   {head + strings.Replace(good(1), "endDate", "startDate", 1) + tail, 1, ""},
		"no end tag":    {head + open + good(2) + good(3) + tail, 2, keep.LeftOut + "broken element"},
		"open quote":    {head + strings.Replace(good(1), `count"`, `count`, 1) + good(2) + good(3) + tail, 2, keep.LeftOut + "broken element"},
		"broken inside": {head + open + `<MetadataEntry key="a" value="</Record>` + "\n" + good(2) + tail, 1, keep.LeftOut + "broken element"},
		"cut off":       {head + good(1) + good(2)[:80], 1, keep.LeftOut + "file ends too early"},
		"no document":   {`<HealthData>` + good(1) + tail, 1, ""},
		"broken DTD":    {strings.Replace(head, "locale CDATA #REQUIRED\n>", `locale "CDATA`, 1) + good(1) + tail, 1, ""},
		"byte order":    {"\ufeff" + head + good(1) + tail, 1, ""},
		"entities": {`<!DOCTYPE HealthData [<!ENTITY a "aaaaaaaaaa"><!ENTITY b "&a;&a;&a;"><!ENTITY f SYSTEM "file:///etc/passwd">]><HealthData>` +
			strings.Replace(good(1), "Anna", "&b;&f;", 1) + tail, 1, ""},
		"comment":        {head + "<!-- " + good(1) + " -->" + good(2) + tail, 1, ""},
		"huge value":     {head + strings.Replace(good(1), `"count"`, `"`+strings.Repeat("x", 2*maxElement)+`"`, 1) + good(2) + tail, 1, keep.LeftOut + "element too long"},
		"huge element":   {head + open + strings.Repeat("<MetadataEntry/>", maxElement/10) + "</Record>" + good(2) + tail, 1, keep.LeftOut + "element too long"},
		"wrong value":    {head + strings.Replace(good(1), `value="5"`, `value="NaN"`, 1) + good(2) + tail, 1, "HKQuantityTypeIdentifierStepCount (no usable time or value)"},
		"wrong time":     {head + strings.Replace(good(1), `startDate="2026`, `startDate="soon`, 1) + good(2) + tail, 1, "HKQuantityTypeIdentifierStepCount (no usable time or value)"},
		"wrong encoding": {head + strings.Replace(good(1), "Anna", "\xff\x00", 1) + tail, 1, ""},
		"97 percent":     {head + rec(q+"OxygenSaturation", "%", "97", at("01:00:00"), at("01:00:00"), "") + tail, 0, "HKQuantityTypeIdentifierOxygenSaturation (over 100 %)"},
		"new element":    {head + "<Novelty a='1'><b/></Novelty>" + good(1) + tail, 1, "Novelty"},
	} {
		b := parsed(t, read(t, fstest.MapFS{"export.xml": {Data: []byte(c.xml)}}))
		delete(b.Unknown, "birth date, sex and other facts of the profile")
		if len(b.Readings) != c.want || (c.seen != "") != (len(b.Unknown) == 1) || c.seen != "" && b.Unknown[c.seen] != 1 {
			t.Errorf("%s: %d readings, unknown %v", name, len(b.Readings), b.Unknown)
		}
		for _, r := range b.Readings {
			if strings.Contains(r.Source.App, "aaaa") || strings.Contains(r.Source.App, "root:") {
				t.Errorf("%s: expanded an entity", name)
			}
		}
	}
}

// spec: history-import/Untrusted files
func TestBrokenRoutes(t *testing.T) {
	t.Parallel()
	const route = "apple_health_export/workout-routes/route_2026-06-01_6.30pm.gpx"
	for name, c := range map[string]struct {
		body   string
		places int
		seen   string
	}{
		"missing":     {"", 0, keep.LeftOut + "WorkoutRoute (no readable file)"},
		"not GPX":     {"hello", 0, keep.LeftOut + "WorkoutRoute (no readable file)"},
		"broken":      {strings.Replace(gpx, `lat="1.6"`, `lat=1.6`, 1), 1, "WorkoutRoute (broken file)"},
		"entity":      {strings.Replace(strings.Replace(gpx, "<gpx", `<!DOCTYPE gpx [<!ENTITY e "31">]><gpx`, 1), "<ele>31<", "<ele>&e;<", 1), 1, "WorkoutRoute (broken file)"},
		"wrong place": {strings.Replace(gpx, `lat="1.6"`, `lat="190"`, 1), 1, ""},
	} {
		f := export()
		delete(f, route)
		if c.body != "" {
			f[route] = &fstest.MapFile{Data: []byte(c.body)}
		}
		b := parsed(t, read(t, f))
		places := 0
		for _, s := range b.Sessions {
			places += strings.Count(string(s.Details), `"lat"`)
		}
		if places != c.places || len(b.Sessions) != 4 || c.seen != "" && b.Unknown[c.seen] != 1 {
			t.Errorf("%s: %d places, unknown %v", name, places, b.Unknown)
		}
	}
	out := export()
	out["secret.gpx"] = &fstest.MapFile{Data: []byte(gpx)}
	x := out["apple_health_export/Export.xml"]
	x.Data = bytes.Replace(x.Data, []byte("/workout-routes/route_2026-06-01_6.30pm.gpx"), []byte("../secret.gpx"), 1)
	if b := parsed(t, read(t, out)); b.Unknown[keep.LeftOut+"WorkoutRoute (no readable file)"] != 1 {
		t.Error("a route left the folder of the export")
	}
	for _, body := range []string{"", "x", "<HealthData>", "<HealthData><Session/><Night/><Session><Workout/></Session></HealthData>"} {
		if b, _ := Parser.Parse(ingest.Message{Body: []byte(body)}); len(b.Readings)+len(b.Sessions) > 0 {
			t.Errorf("%q: %+v", body, b)
		}
	}
}

// generated is an export of any size that is never in memory.
type generated struct {
	fstest.MapFS
	records int
}

func (g generated) Open(name string) (fs.File, error) {
	f, err := g.MapFS.Open(name)
	if err != nil || !strings.HasSuffix(name, "Export.xml") {
		return f, err
	}
	pr, pw := io.Pipe()
	go func() {
		_, err := io.WriteString(pw, head)
		day := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		one := rec(q+"HeartRate", "count/min", "62", "START", "START", berlin)
		for i := 0; i < g.records && err == nil; i++ {
			_, err = io.WriteString(pw, strings.ReplaceAll(one, "START", day.Add(time.Duration(i)*time.Second).Format(timeForm)))
		}
		_, _ = io.WriteString(pw, tail)
		_ = pw.CloseWithError(err)
	}()
	return pipeFile{f, pr}, nil
}

type pipeFile struct {
	fs.File
	r *io.PipeReader
}

func (p pipeFile) Read(b []byte) (int, error) { return p.r.Read(b) }
func (p pipeFile) Close() error               { return errors.Join(p.r.Close(), p.File.Close()) }

// spec: history-import/Untrusted files
func TestMemoryDoesNotGrow(t *testing.T) { //nolint:paralleltest // it measures the memory of the process
	const n = 60_000
	var peak, total uint64
	messages, count := 0, 0
	err := Read(t.Context(), generated{export(), n}, func(m ingest.Message) error {
		if len(m.Body) > maxMessage+1000 {
			t.Errorf("a message has %d bytes", len(m.Body))
		}
		messages++
		total += uint64(len(m.Body))
		count += bytes.Count(m.Body, []byte("<Record "))
		if messages%5 == 0 {
			runtime.GC()
			var s runtime.MemStats
			runtime.ReadMemStats(&s)
			peak = max(peak, s.HeapAlloc)
		}
		return nil
	})
	if err != nil || count != n || total < 25<<20 || peak > 10<<20 || peak == 0 {
		t.Errorf("%d records and %d MB in %d messages, with %d MB of memory, %v", count, total>>20, messages, peak>>20, err)
	}
}

// Nights stay whole although their parts are far from each other in the file.
func TestLongNight(t *testing.T) {
	t.Parallel()
	var xml strings.Builder
	start := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	for i := range maxNight + 500 {
		at := start.Add(time.Duration(i*7%(maxNight+500)) * time.Second)
		xml.WriteString(asleep("AsleepDeep", at.Format(timeForm), at.Add(time.Second).Format(timeForm)))
	}
	b := parsed(t, read(t, files(head+xml.String()+tail)))
	_, sessions := lines(b)
	compare(t, sessions, []string{
		"sleep  0601T0000+33m20s 120 Watch7,8 deep:33.333333333333336 ",
		"sleep  0601T0033+8m20s 120 Watch7,8 deep:8.333333333333334 ",
	})
}

// spec: history-import/Untrusted files
func TestStops(t *testing.T) {
	t.Parallel()
	limit := errors.New("limit")
	calls := 0
	if err := Read(t.Context(), export(), func(ingest.Message) error { calls++; return limit }); !errors.Is(err, limit) || calls != 1 {
		t.Errorf("error after %d calls: %v", calls, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Read(ctx, export(), func(ingest.Message) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("error: %v", err)
	}
}

// Both imports of the same file, and one of a later file, through the database.
//
// spec: history-import/Samsung Health and Apple Health
func TestStored(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	pool, admin := testdb.Pool(t, d.AppURL), testdb.Pool(t, d.AdminURL)
	var tenant string
	if err := admin.QueryRow(t.Context(), "INSERT INTO tenant (name, time_zone) VALUES ('anna', 'Europe/Berlin') RETURNING id::text").Scan(&tenant); err != nil {
		t.Fatal(err)
	}
	in := ingest.Ingester{Pool: pool, Parsers: map[string]ingest.Parser{Name: Parser}}
	list := func(sql string) (out []string) {
		err := db.InTenant(t.Context(), pool, tenant, func(tx pgx.Tx) error {
			rows, err := tx.Query(t.Context(), sql)
			if err != nil {
				return err
			}
			out, err = pgx.CollectRows(rows, pgx.RowTo[string])
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	load := func(f fs.FS) []string {
		for _, m := range read(t, f) {
			res, err := in.Receive(t.Context(), tenant, m)
			if err != nil || len(res.Rejected)+len(res.Outdated) > 0 {
				t.Fatalf("%+v, %v", res, err)
			}
		}
		return list(`SELECT metric_id || ' ' || record_id || ' ' || start_at || ' ' || value FROM reading WHERE deleted_at IS NULL
			UNION ALL SELECT s.id || ' ' || g.stage || g.start_at || g.end_at FROM session s JOIN session_stage g ON g.session_id = s.id AND g.deleted_at IS NULL WHERE s.deleted_at IS NULL
			UNION ALL SELECT id || record_id || start_at || end_at || coalesce(details::text, '') FROM session WHERE deleted_at IS NULL ORDER BY 1`)
	}
	first := load(export())
	compare(t, load(export()), first)
	if len(first) != 21+4+7 {
		t.Errorf("%d rows", len(first))
	}

	// The export was made during a nap, and the later one has all of it. The ring grows too.
	later := strings.Join(elements(), "") + asleep("AsleepCore", at("14:20:00"), at("15:00:00"))
	later = strings.Replace(later, `activeEnergyBurned="400"`, `activeEnergyBurned="500"`, 1)
	load(files(strings.Replace(head, "2026-06-03", "2026-06-04", 1) + later + tail))
	if err := summary.Rebuild(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	// Steps are those of one device, never the sum of both. Six hours and 20 minutes at
	// night, and the hour of the nap.
	compare(t, list(`SELECT metric || ' ' || day || ' ' || round(sum::numeric) FROM combined_day
		WHERE metric IN ('steps', 'active_energy', 'sleep_duration') ORDER BY 1`),
		[]string{"active_energy 2026-06-01 500", "sleep_duration 2026-06-01 440", "steps 2026-06-01 500"})
}

func FuzzElements(f *testing.F) {
	f.Add(head + strings.Join(elements(), "") + tail)
	f.Fuzz(func(t *testing.T, xml string) {
		if err := Read(t.Context(), files(xml), func(m ingest.Message) error {
			_, err := Parser.Parse(m)
			return err
		}); err != nil && !strings.HasPrefix(err.Error(), "no export.xml") {
			t.Fatal(err)
		}
	})
}
