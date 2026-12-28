package xiaomi

import (
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

const (
	start  = "20260310_1000000001_MiFitness_"
	noon   = 1773144000 // 2026-03-10 12:00 UTC
	theDay = noon - 12*3600
)

// line writes a row like Xiaomi, with the JSON in quotes.
func line(before, value string) string {
	return fmt.Sprintf("1000000001,7,%s,\"%s\",%d\n", before, strings.ReplaceAll(value, `"`, `""`), noon)
}

// export is invented. The second folder is what another region of Xiaomi has.
func export() fstest.MapFS {
	reading := func(key string, at int64, value string) string { return line(fmt.Sprintf("%s,%d", key, at), value) }
	fitness := "\ufeffUid,Sid,Key,Time,Value,UpdateTime\n" +
		reading("heart_rate", noon, `{"time":1773144000,"bpm":61,"type":0}`) +
		reading("heart_rate", noon+60, `{"time":1773144060,"bpm":0}`) +
		reading("steps", noon, `{"steps":42,"distance":30,"calories":1.5}`) +
		reading("steps", noon, `{"steps":88,"distance":63}`) +
		reading("steps", noon, `{"steps":40,"distance":29}`) +
		reading("spo2", noon, `{"spo2":97}`) + reading("single_stress", noon, `{"stress":28}`) +
		reading("weight", noon, `{"weight":70.5,"body_fat_rate":20.5,"bmi":22}`) +
		reading("resting_heart_rate", theDay, fmt.Sprintf(`{"date_time":%d,"bpm":53,"timezone":4}`, theDay)) +
		reading("sleep", noon, fmt.Sprintf(`{"bedtime":%d,"wake_up_time":%d,"timezone":-20,"items":[{"start_time":%[1]d,"end_time":%d,"state":3},{"start_time":%[3]d,"end_time":%[2]d,"state":9}]}`,
			noon-28800, noon-3600, noon-7200)) +
		reading("calories", noon, `{"calories":3}`) + reading("vo2_max", noon, `{"vo2_max":44}`) +
		reading("heart_rate", 978220800, `{"bpm":60}`) + reading("heart_rate", noon+120, `not json`) + "x,y\n"
	report := "Uid,Sid,Tag,Key,Time,Value,UpdateTime\n" +
		line(fmt.Sprintf("daily_report,sleep,%d", theDay), `{"sleep_score":81}`) +
		line(fmt.Sprintf("daily_report,steps,%d", theDay), `{"steps":9000}`)
	// Some copies have each line in quotes once more.
	sport := "\"Uid,Sid,Key,Time,Category,Value,UpdateTime\"\n\"" +
		strings.TrimSpace(line(fmt.Sprintf("outdoor_running,%d,running", noon), fmt.Sprintf(`{"start_time":%d,"end_time":%d,"timezone":4,"distance":5230,"calories":356,"avg_hrm":148,"max_hrm":171,"rise_height":12}`, noon, noon+2100))) + "\"\n"
	return fstest.MapFS{
		start + "hlth_center_fitness_data.csv":            {Data: []byte(fitness)},
		start + "hlth_center_aggregated_fitness_data.csv": {Data: []byte(report)},
		start + "hlth_center_sport_record.csv":            {Data: []byte(sport)},
		start + "hlth_center_data_source.csv":             {Data: []byte("sid,model,name,alias\n7,band.example,Band,Anna's band\n")},
		start + "user_member_profile.csv":                 {Data: []byte("uid,nickname,sex,birthday\n1,Anna,F,1990-01-01\n")},
		start + "user_health_plan_records.csv":            {Data: []byte("uid,plan\n1,walk more\n")},
		start + "hlthappUserFeedback.csv":                 {Data: []byte("uid,text\n1,Anna says hello\n")},
		"MiFitness_data_copy_guide.pdf":                   {Data: []byte("x")},
		"c3/" + start + "hlth_center_fitness_data.csv":    {Data: []byte("Uid,Sid,Key,Time,Value,UpdateTime\n")},
	}
}

func read(t *testing.T, fsys fs.FS) (ingest.Batch, string) {
	t.Helper()
	all, bodies := ingest.Batch{Unknown: map[string]int{}}, ""
	err := Read(t.Context(), fsys, func(m ingest.Message) error {
		bodies += string(m.Body)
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

// spec: history-import/Xiaomi Mi Fitness
// spec: history-import/Everything about health is kept
func TestExport(t *testing.T) {
	t.Parallel()
	if !Detect(export()) || Detect(fstest.MapFS{"hlth_center.csv": {}}) {
		t.Error("wrong kind of export")
	}
	b, bodies := read(t, export())
	// Of the three rows for one minute, the largest has the latest version and stays.
	best := map[string]ingest.Reading{}
	for _, r := range b.Readings {
		if old, ok := best[r.ID]; !ok || !r.Version.Before(old.Version) {
			best[r.ID] = r
		}
	}
	var got []string
	for _, r := range best {
		zone := "-"
		if r.OffsetMinutes != nil {
			zone = fmt.Sprint(*r.OffsetMinutes)
		}
		got = append(got, fmt.Sprintf("%s %g %s %s+%s %s %s", r.Metric, r.Value, r.Unit, r.Start.Format("0102T1504"), r.End.Sub(r.Start), zone, r.Source.Device))
	}
	slices.Sort(got)
	want := []string{
		"body_fat 20.5 % 0310T1200+0s - band.example",
		"distance 63 m 0310T1200+1m0s - band.example",
		"heart_rate 61 bpm 0310T1200+0s - band.example",
		"oxygen_saturation 97 % 0310T1200+0s - band.example",
		"resting_heart_rate 53 bpm 0310T0000+0s 0 band.example",
		"sleep_score 81 points 0310T0000+0s 0 band.example",
		"steps 88 count 0310T1200+1m0s - band.example",
		"stress 28 points 0310T1200+0s - band.example",
		"weight 70.5 kg 0310T1200+0s - band.example",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got:\n%s", strings.Join(got, "\n"))
	}
	if len(b.Sessions) != 2 {
		t.Fatalf("%+v", b.Sessions)
	}
	night, run := b.Sessions[0], b.Sessions[1]
	if night.Kind != ingest.Sleep || *night.OffsetMinutes != -300 || len(night.Stages) != 2 || night.Stages[0].Name != ingest.Light || night.Stages[1].Name != ingest.UnknownStage {
		t.Errorf("%+v", night)
	}
	if run.Activity != "running" || *run.OffsetMinutes != 60 || run.End.Sub(run.Start).Minutes() != 35 ||
		string(run.Details) != `{"totals":{"avg_hr":148,"distance_m":5230,"elevation_gain_m":12,"energy_kcal":356,"max_hr":171}}` {
		t.Errorf("%+v %s", run, run.Details)
	}
	unknown := map[string]int{
		"calories": 1, "vo2_max": 1, "sleep stage that is not known": 1, "heart_rate (time not clear)": 1, "heart_rate (value not clear)": 1,
		"steps of a day (from the values that are read)": 1, "user_health_plan_records": 1, "birth date, sex, height and weight of the profile": 1,
		keep.LeftOut + "hlth_center_fitness_data (broken row)": 1, keep.LeftOut + "hlthappuserfeedback": 1,
		keep.LeftOut + "user_member_profile (name and other details)": 1,
	}
	if !maps.Equal(b.Unknown, unknown) {
		t.Errorf("not shown: %v", b.Unknown)
	}
	for _, kept := range []string{"vo2_max", "bmi", "not json", "walk more", "1990-01-01"} {
		if !strings.Contains(bodies, kept) {
			t.Errorf("%s is lost", kept)
		}
	}
	if strings.Contains(bodies, "Anna") {
		t.Error("a name is stored")
	}
	if _, again := read(t, export()); again != bodies {
		t.Error("the messages differ")
	}
}

func FuzzParse(f *testing.F) {
	f.Add(string(export()[start+"hlth_center_fitness_data.csv"].Data))
	f.Add(string(export()[start+"hlth_center_sport_record.csv"].Data))
	f.Fuzz(func(t *testing.T, table string) {
		fsys := fstest.MapFS{}
		for _, name := range []string{readings, workouts, reports} {
			fsys[start+name+".csv"] = &fstest.MapFile{Data: []byte(table)}
		}
		read(t, fsys)
	})
}
