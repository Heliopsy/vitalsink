package samsung

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"slices"
	"strings"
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
	root  = "Samsung Health/samsunghealth_anna_20260603120000/"
	stamp = ".20260603120000.csv"
	watch = "watch-uuid"
	phone = "phone-uuid"
	all   = "all-uuid"
)

// file writes a table like the app: a line with the name, the header, and rows that end
// with one comma too many.
func file(files fstest.MapFS, name, header string, rows ...string) {
	var b strings.Builder
	b.WriteString("\ufeff" + name + ",6310030,3\n" + header + "\n")
	for _, r := range rows {
		b.WriteString(r + ",\n")
	}
	files[root+name+stamp] = &fstest.MapFile{Data: []byte(b.String())}
}

func side(files fstest.MapFS, table, name, body string) {
	files[root+"jsons/"+table+"/"+name[:1]+"/"+name] = &fstest.MapFile{Data: []byte(body)}
}

func ms(s string) int64 {
	t, err := time.Parse(time.DateTime, s)
	if err != nil {
		panic(err)
	}
	return t.UnixMilli()
}

// export is two invented days of a phone and a watch.
func export() fstest.MapFS {
	f := fstest.MapFS{}
	file(f, deviceTable, "deviceuuid,name,model,device_group",
		watch+",Anna's watch,SM-R000,360003", phone+",Anna's phone,PHONE-1,360001", all+",Combined,Combined,0")
	day1, day2 := fmt.Sprint(ms("2026-06-01 00:00:00")), fmt.Sprint(ms("2026-06-02 00:00:00"))
	file(f, stepTrend, "update_time,source_type,count,distance,calorie,deviceuuid,pkg_name,datauuid,day_time",
		"2026-06-01 21:00:00.000,0,3000,2000.5,90,"+phone+",com.sec.android.app.shealth,s1,"+day1,
		"2026-06-01 21:00:00.000,106,5000,4000,190,"+watch+",com.sec.android.app.shealth,s2,"+day1,
		"2026-06-01 21:00:00.000,-2,6000,4500,220,"+all+",com.sec.android.app.shealth,s3,"+day1,
		"2026-06-02 10:00:00.000,-2,1000,700,20,"+all+",com.sec.android.app.shealth,s4,"+day2)
	file(f, stepSummary, "step_count,distance,deviceuuid,datauuid,day_time", "6000,4500,"+all+",p1,"+day1)
	c := "com.samsung.shealth.calories_burned."
	file(f, c+"details", "version,"+c+"rest_calorie,"+c+"update_time,"+c+"active_calorie,"+c+"deviceuuid,"+c+"datauuid,"+c+"day_time",
		"1,1500,2026-06-01 20:00:00.000,300,"+phone+",e1,"+day1, "1,1600,2026-06-01 21:00:00.000,400,"+phone+",e2,"+day1)
	h := "com.samsung.health.heart_rate."
	head := "tag_id," + h + "start_time," + h + "update_time," + h + "binning_data," + h + "heart_rate," + h + "time_offset," + h + "deviceuuid," + h + "pkg_name," + h + "end_time," + h + "datauuid"
	file(f, "com.samsung.shealth.tracker.heart_rate", head,
		"21313,2026-06-01 08:00:00.000,2026-06-01 09:00:00.000,h1.binning_data.json,70,UTC+0200,"+watch+",app,2026-06-01 08:59:59.000,h1",
		"21312,2026-06-01 10:00:00.000,2026-06-01 10:00:00.000,,81,UTC+0200,"+watch+",app,2026-06-01 10:00:00.000,h2",
		"21313,2026-06-01 11:00:00.000,2026-06-01 11:00:00.000,h3.binning_data.json,75,UTC+0200,"+watch+",app,2026-06-01 11:59:59.000,h3")
	at := ms("2026-06-01 08:00:00")
	side(f, "com.samsung.shealth.tracker.heart_rate", "h1.binning_data.json", fmt.Sprintf(
		`[{"heart_rate":71.0,"heart_rate_max":80,"start_time":%d,"end_time":%d},{"heart_rate":69.0,"start_time":%d,"end_time":%d}]`,
		at+60_000, at+119_999, at, at+59_999))
	file(f, "com.samsung.health.hrv", "start_time,binning_data,update_time,time_offset,deviceuuid,pkg_name,end_time,datauuid",
		"2026-06-01 01:00:00.000,v1.binning_data.json,2026-06-01 07:00:00.000,UTC+0200,"+watch+",app,2026-06-01 01:05:00.000,v1")
	side(f, "com.samsung.health.hrv", "v1.binning_data.json",
		fmt.Sprintf(`[{"start_time":%d,"end_time":%d,"sdnn":40.5,"rmssd":35.5}]`, ms("2026-06-01 01:00:00"), ms("2026-06-01 01:05:00")))
	s := "com.samsung.health.sleep."
	file(f, sleepTable, "sleep_score,"+s+"start_time,"+s+"update_time,"+s+"time_offset,"+s+"deviceuuid,"+s+"pkg_name,"+s+"end_time,"+s+"datauuid",
		"82,2026-05-31 22:00:00.000,2026-06-01 06:00:00.000,UTC+0200,"+watch+",app,2026-06-01 00:00:00.000,n1")
	file(f, stageTable, "start_time,sleep_id,stage,time_offset,deviceuuid,pkg_name,end_time,datauuid",
		"2026-05-31 22:00:00.000,n1,40002,UTC+0200,"+watch+",app,2026-05-31 23:00:00.000,g1",
		"2026-05-31 23:00:00.000,n1,40003,UTC+0200,"+watch+",app,2026-05-31 23:30:00.000,g2",
		"2026-05-31 23:30:00.000,n1,40004,UTC+0200,"+watch+",app,2026-05-31 23:50:00.000,g3",
		"2026-05-31 23:50:00.000,n1,40001,UTC+0200,"+watch+",app,2026-06-01 00:00:00.000,g4")
	file(f, "com.samsung.shealth.sleep_combined", "start_time,end_time,datauuid", "2026-05-31 22:00:00.000,2026-06-01 00:00:00.000,c1")
	e := "com.samsung.health.exercise."
	file(f, "com.samsung.shealth.exercise", "total_calorie,"+e+"duration,"+e+"start_time,"+e+"exercise_type,"+e+"mean_heart_rate,"+e+"max_heart_rate,"+
		e+"update_time,"+e+"distance,"+e+"calorie,"+e+"time_offset,"+e+"deviceuuid,"+e+"live_data,"+e+"location_data,"+e+"pkg_name,"+e+"end_time,"+e+"datauuid,"+e+"vo2_max",
		"300,1700000,2026-06-01 16:00:00.000,1002,140,160,2026-06-01 17:00:00.000,5000,250,UTC+0200,"+watch+",x1.live.json,x1.loc.json,app,2026-06-01 16:30:00.000,x1,45.5")
	at = ms("2026-06-01 16:00:00")
	side(f, "com.samsung.shealth.exercise", "x1.live.json", fmt.Sprintf(
		`[{"start_time":%d,"heart_rate":120.0},{"start_time":%d,"speed":2.5,"cadence":160.0},{"start_time":%d,"distance":3.1},{"start_time":%d,"heart_rate":99}]`,
		at, at, at+500, at-5000))
	side(f, "com.samsung.shealth.exercise", "x1.loc.json", fmt.Sprintf(
		`[{"start_time":%d,"latitude":1.5,"longitude":2.5,"altitude":30.0,"accuracy":4},{"start_time":%d,"latitude":95,"longitude":2.5}]`, at+1000, at+2000))
	file(f, "com.samsung.health.weight", "start_time,weight,height,body_fat,fat_free_mass,skeletal_muscle_mass,update_time,time_offset,deviceuuid,pkg_name,datauuid",
		"2026-06-01 05:00:00.000,70.5,175,20.5,56,30,2026-06-01 05:00:00.000,UTC+0200,"+phone+",app,w1")
	file(f, "com.samsung.shealth.food_info", "name,calorie,datauuid", "Soup,120,f1", "Bread,90,f2")
	file(f, "com.samsung.health.user_profile", "key,text_value,datauuid", "gender,F,u1", "birth_date,19900101,u2", "name,Anna,u3")
	side(f, "com.samsung.health.ecg", "e1.data.json", `{"samples":[1,2]}`)
	side(f, "com.samsung.shealth.social.feed", "s1.data.json", `{}`)
	file(f, "com.samsung.shealth.badge", "title,datauuid", "a,b1", "b,b2")
	return f
}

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

// describe returns readings in one line each, sorted.
func describe(b ingest.Batch) []string {
	var out []string
	for _, r := range b.Readings {
		offset := "-"
		if r.OffsetMinutes != nil {
			offset = fmt.Sprint(*r.OffsetMinutes)
		}
		out = append(out, fmt.Sprintf("%s %v %s %s+%s %s %s", r.Metric, r.Value, r.Unit, r.Start.Format("0102T1504"), r.End.Sub(r.Start), offset, r.Source.Device))
	}
	slices.Sort(out)
	return out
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
	if !Detect(export()) || Detect(fstest.MapFS{"export.xml": {}, "notes/com.samsung.txt": {}}) {
		t.Error("wrong kind of export")
	}
	b := parsed(t, read(t, export()))
	compare(t, describe(b), []string{
		"active_energy 300 kcal 0601T0000+24h0m0s 0 all devices",
		"active_energy 400 kcal 0601T0000+24h0m0s 0 all devices",
		"body_fat 20.5 % 0601T0500+0s 120 PHONE-1",
		"distance 2000.5 m 0601T0000+24h0m0s 0 PHONE-1",
		"distance 4000 m 0601T0000+24h0m0s 0 SM-R000",
		"distance 4500 m 0601T0000+24h0m0s 0 all devices",
		"distance 700 m 0602T0000+24h0m0s 0 all devices",
		"heart_rate 69 bpm 0601T0800+59.999s 120 SM-R000",
		"heart_rate 71 bpm 0601T0801+59.999s 120 SM-R000",
		"heart_rate 75 bpm 0601T1100+59m59s 120 SM-R000", // its curve is missing
		"heart_rate 81 bpm 0601T1000+0s 120 SM-R000",
		"height 175 cm 0601T0500+0s 120 PHONE-1",
		"hrv_rmssd 35.5 ms 0601T0100+5m0s 120 SM-R000",
		"hrv_sdnn 40.5 ms 0601T0100+5m0s 120 SM-R000",
		"lean_mass 56 kg 0601T0500+0s 120 PHONE-1",
		"resting_energy 1500 kcal 0601T0000+24h0m0s 0 all devices",
		"resting_energy 1600 kcal 0601T0000+24h0m0s 0 all devices",
		"sleep_score 82 points 0601T0000+0s 120 SM-R000",
		"sleep_score 82 points 0601T0000+0s 120 SM-R000", // once more with the stages, as the same record
		"steps 1000 count 0602T0000+24h0m0s 0 all devices",
		"steps 3000 count 0601T0000+24h0m0s 0 PHONE-1",
		"steps 5000 count 0601T0000+24h0m0s 0 SM-R000",
		"steps 6000 count 0601T0000+24h0m0s 0 all devices",
		"vo2_max 45.5 mL/kg/min 0601T1630+0s 120 SM-R000",
		"weight 70.5 kg 0601T0500+0s 120 PHONE-1",
	})
	want := map[string]int{
		"com.samsung.health.weight.skeletal_muscle_mass": 1, "com.samsung.shealth.food_info": 2, "com.samsung.health.user_profile": 2,
		"com.samsung.health.ecg (files)": 1, "com.samsung.shealth.sleep_combined (the same values once more)": 1,
		stepSummary + " (the same values once more)": 1,
		keep.LeftOut + "com.samsung.shealth.badge":   2, keep.LeftOut + "com.samsung.health.user_profile": 1,
		keep.LeftOut + "com.samsung.shealth.social.feed (files)":                                   1,
		keep.LeftOut + "com.samsung.shealth.tracker.heart_rate.binning_data (its file is missing)": 1,
	}
	if !maps.Equal(b.Unknown, want) {
		t.Errorf("unknown: %v", b.Unknown)
	}

	var run, night ingest.Session
	for _, s := range b.Sessions {
		if s.Kind == ingest.Workout {
			run = s
		} else if len(s.Stages) > 0 {
			night = s
		}
	}
	if night.ID != "n1" || len(night.Stages) != 4 || night.Stages[0].Name != ingest.Light || night.Stages[1].Name != ingest.Deep ||
		night.Stages[2].Name != ingest.REM || night.Stages[3].Name != ingest.Awake {
		t.Errorf("night: %+v", night)
	}
	details := `{"totals":{"distance_m":5000,"energy_kcal":250,"avg_hr":140,"max_hr":160,"duration_s":1700},` +
		`"curve":[{"t":0,"hr":120,"speed":2.5,"cadence":160},{"t":1,"lat":1.5,"lon":2.5,"alt":30}]}`
	if run.Activity != "running" || string(run.Details) != details {
		t.Errorf("run: %s %s", run.Activity, run.Details)
	}
}

func bodies(messages []ingest.Message) []string {
	var out []string
	for _, m := range messages {
		out = append(out, string(m.Body))
	}
	return out
}

// spec: history-import/Same file again
// spec: history-import/Everything about health is kept
func TestSameMessagesEveryTime(t *testing.T) {
	t.Parallel()
	first := bodies(read(t, export()))
	for range 5 {
		if !slices.Equal(bodies(read(t, export())), first) {
			t.Fatal("the messages differ")
		}
	}
	for _, kept := range []string{"Soup", "samples", "19900101"} {
		if !strings.Contains(strings.Join(first, ""), kept) {
			t.Errorf("%s is lost", kept)
		}
	}
	for _, name := range []string{"Anna", "watch\""} {
		if strings.Contains(strings.Join(first, ""), name) {
			t.Error("a message has the name of a device")
		}
	}
}

// An export without the newer step table has the same days under the same ids.
func TestOlderStepTable(t *testing.T) {
	t.Parallel()
	old := export()
	delete(old, root+stepTrend+stamp)
	ids := func(b ingest.Batch) []string {
		var out []string
		for _, r := range b.Readings {
			if r.Metric == "steps" && r.Source == dailyTotals {
				out = append(out, r.ID)
			}
		}
		return out
	}
	if a, b := ids(parsed(t, read(t, export()))), ids(parsed(t, read(t, old))); len(b) != 1 || !slices.Contains(a, b[0]) {
		t.Errorf("%v and %v", a, b)
	}
}

// The export goes through the database twice, and then a later one with more data.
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
	list := func(sql string) string {
		var out []string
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
		return strings.Join(out, "\n")
	}
	const rows = `SELECT metric_id || ' ' || record_id || ' ' || start_at || ' ' || value FROM reading WHERE deleted_at IS NULL
		UNION ALL SELECT s.id || ' ' || g.stage || g.start_at || g.end_at FROM session s JOIN session_stage g ON g.session_id = s.id AND g.deleted_at IS NULL WHERE s.deleted_at IS NULL
		UNION ALL SELECT id || record_id || start_at || end_at || coalesce(details::text, '') FROM session WHERE deleted_at IS NULL ORDER BY 1`
	load := func(f fs.FS) string {
		for _, m := range read(t, f) {
			res, err := in.Receive(t.Context(), tenant, m)
			if err != nil || len(res.Rejected)+len(res.Outdated) > 0 {
				t.Fatalf("%+v, %v", res, err)
			}
		}
		return list(rows)
	}
	first := load(export())
	if again := load(export()); again != first || first == "" {
		t.Errorf("the second import changed something:\n%s\n\n%s", first, again)
	}

	// Two days later the second day has all its steps, and the app has written it anew.
	later := export()
	f := later[root+stepTrend+stamp]
	f.Data = bytes.ReplaceAll(f.Data, []byte("2026-06-02 10:00:00.000,-2,1000,700,20,"+all+",com.sec.android.app.shealth,s4"),
		[]byte("2026-06-02 22:00:00.000,-2,9000,6500,320,"+all+",com.sec.android.app.shealth,s9"))
	load(later)
	if err := summary.Rebuild(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	const days = `SELECT metric || ' ' || day || ' ' || round(sum::numeric) || ' ' || device FROM combined_day
		WHERE metric IN ('steps', 'active_energy', 'sleep_duration') ORDER BY 1`
	want := "active_energy 2026-06-01 400 all devices\nsleep_duration 2026-06-01 110 SM-R000\n" +
		"steps 2026-06-01 6000 all devices\nsteps 2026-06-02 9000 all devices"
	if got := list(days); got != want {
		t.Errorf("days:\n%s\nwant:\n%s", got, want)
	}
}

// spec: history-import/Untrusted files
func TestBrokenRows(t *testing.T) {
	t.Parallel()
	const table = "com.samsung.health.water_intake"
	head := "start_time,amount,datauuid,comment"
	good := func(n int) string { return fmt.Sprintf("2026-06-01 0%d:00:00.000,%d,id%d,,", n, n*100, n) }
	for name, c := range map[string]struct {
		body string
		want int
		seen string
	}{
		"line ends":     {"\ufeff" + table + ",1,1\r" + head + "\r" + good(1) + "\r\n" + good(2) + "\n\n" + good(3), 3, ""},
		"no name line":  {head + "\n" + good(1) + "\n", 1, ""},
		"quoted note":   {table + ",1,1\n" + head + "\n" + `2026-06-01 01:00:00.000,5,a,"one, ""two""` + "\n" + `three",` + "\n" + good(2), 2, ""},
		"open quote":    {table + ",1,1\n" + head + "\n" + `2026-06-01 01:00:00.000,5,a,"never` + ",\n" + strings.Repeat(good(2)+"\n", 3), 4, ""},
		"short row":     {table + ",1,1\n" + head + "\n2026\n" + good(1) + "\n", 1, " (broken row)"},
		"huge row":      {table + ",1,1\n" + head + "\n" + strings.Repeat("x", 3*maxLine) + "\n" + good(1) + "\n", 1, " (row too long)"},
		"wrong values":  {table + ",1,1\n" + head + "\nyesterday,5,a,,\n2026-06-01 01:00:00.000,NaN,b,,\n2026-06-01 01:00:00.000,1e999,c,,\n" + good(1), 1, " (no time or id)"},
		"odd encoding":  {table + ",1,1\n" + head + "\n2026-06-01 01:00:00.000,5,a,\xff\xfe\x00,\n" + good(1), 2, ""},
		"no header":     {"\xff\xfec\x00o\x00m\x00\n1\n2\n3", 0, " (no header)"},
		"empty":         {"", 0, " (no header)"},
		"only the name": {table + ",1,1", 0, " (no header)"},
	} {
		b := parsed(t, read(t, fstest.MapFS{table + ".20260603.csv": {Data: []byte(c.body)}}))
		if len(b.Readings) != c.want || (c.seen != "") != (len(b.Unknown) == 1) || c.seen != "" && b.Unknown[table+c.seen]+b.Unknown[keep.LeftOut+table+c.seen] != 1 {
			t.Errorf("%s: %d readings, unknown %v", name, len(b.Readings), b.Unknown)
		}
	}
}

// spec: history-import/Untrusted files
func TestBrokenCurves(t *testing.T) {
	t.Parallel()
	const table = "com.samsung.shealth.tracker.heart_rate"
	for name, c := range map[string]struct {
		file, body string
		want       int
	}{
		"not JSON":     {"h1.json", `[{"heart_rate":`, 1},
		"not a list":   {"h1.json", `{"heart_rate":5}`, 1},
		"a wrong type": {"h1.json", `[{"start_time":1780300800000,"heart_rate":"x"},{"start_time":1780300800000,"heart_rate":60}]`, 1},
		"other folder": {"../../../h1.json", `[]`, 1},
		"too long":     {"h1.json", "[" + strings.Repeat(" ", maxFile) + "]", 1},
	} {
		f := fstest.MapFS{}
		file(f, table, "start_time,heart_rate,binning_data,datauuid", "2026-06-01 08:00:00.000,70,"+c.file+",a")
		side(f, table, "h1.json", c.body)
		b := parsed(t, read(t, f))
		if len(b.Readings) != c.want || len(b.Unknown) == 0 {
			t.Errorf("%s: %d readings, unknown %v", name, len(b.Readings), b.Unknown)
		}
	}
	for _, body := range []string{"", "{", `[]`, `{"tables":[{"name":"com.samsung.shealth.exercise","columns":[],"rows":[[],["a"]]}]}`} {
		if b, err := Parser.Parse(ingest.Message{Body: []byte(body)}); len(b.Readings)+len(b.Sessions) > 0 || err != nil && strings.Contains(err.Error(), "{") {
			t.Errorf("%q: %+v, %v", body, b, err)
		}
	}
}

// A file that is damaged inside the archive costs only its own rest. An error of the file
// system, such as a limit, stops the import.
//
// spec: history-import/Untrusted files
func TestDamagedArchive(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, f := range map[string]*fstest.MapFile{
		"com.samsung.health.height.1.csv": {Data: []byte("start_time,height,datauuid\n2026-06-01 08:00:00.000,170,unharmed\n")},
		"com.samsung.health.weight.1.csv": {Data: []byte("start_time,weight,datauuid\n2026-06-01 08:00:00.000,70,harmed\n")},
	} {
		e, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err == nil {
			_, err = e.Write(f.Data)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	raw := bytes.Replace(buf.Bytes(), []byte("70,harmed"), []byte("71,harmed"), 1)
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	b := parsed(t, read(t, z))
	if len(b.Readings) != 2 || b.Unknown[keep.LeftOut+"com.samsung.health.weight (damaged file)"] != 1 {
		t.Errorf("%v, unknown %v", describe(b), b.Unknown)
	}

	limit := errors.New("limit")
	if err := Read(t.Context(), failing{export(), limit}, func(ingest.Message) error { return nil }); !errors.Is(err, limit) {
		t.Errorf("error: %v", err)
	}
	if err := Read(t.Context(), export(), func(ingest.Message) error { return limit }); !errors.Is(err, limit) {
		t.Errorf("error: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Read(ctx, export(), func(ingest.Message) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("error: %v", err)
	}
}

// failing opens folders, but reading a file fails.
type failing struct {
	fs.FS
	err error
}

func (f failing) Open(name string) (fs.File, error) {
	file, err := f.FS.Open(name)
	if err == nil && strings.HasSuffix(name, ".csv") {
		return failingFile{file, f.err}, nil
	}
	return file, err
}

type failingFile struct {
	fs.File
	err error
}

func (f failingFile) Read([]byte) (int, error) { return 0, f.err }

// Many rows become many messages of a limited size, and the parts of a sleep that end up
// in different ones have the same record.
//
// spec: history-import/Untrusted files
func TestBoundedMessages(t *testing.T) {
	t.Parallel()
	f := fstest.MapFS{}
	file(f, sleepTable, "start_time,update_time,end_time,datauuid", "2026-06-01 00:00:00.000,2026-06-01 09:00:00.000,2026-06-01 08:00:00.000,n1")
	var rows []string
	for i := range 3 * maxRows {
		at := time.Date(2026, 6, 1, 0, 0, i, 0, time.UTC).Format(time.DateTime)
		rows = append(rows, fmt.Sprintf("%s,%s,n1,40002,g%d", at, at, i))
	}
	file(f, stageTable, "start_time,end_time,sleep_id,stage,datauuid", rows...)
	messages, stages := read(t, f), 0
	for _, m := range messages {
		if len(m.Body) > maxMessage+maxMessage/4 || !json.Valid(m.Body) {
			t.Errorf("a message has %d bytes", len(m.Body))
		}
	}
	b := parsed(t, messages)
	for _, s := range b.Sessions {
		stages += len(s.Stages)
		if s.Record != b.Sessions[0].Record {
			t.Errorf("record %+v", s.Record)
		}
	}
	if len(messages) != 4 || stages != 3*maxRows || len(b.Unknown) > 0 {
		t.Errorf("%d messages, %d stages, %v", len(messages), stages, b.Unknown)
	}
}

func FuzzRows(f *testing.F) {
	f.Add("a,b\r\n\"x\"\"\",\"y\nz\",\n")
	f.Fuzz(func(t *testing.T, s string) {
		l := newLines(strings.NewReader(s))
		for n := 0; ; n++ {
			if _, err := l.row(); errors.Is(err, io.EOF) {
				return
			} else if err != nil || n > len(s) {
				t.Fatalf("row %d: %v", n, err)
			}
		}
	})
}
