package samsung

import (
	"cmp"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Parser reads the messages of Read.
var Parser = ingest.Parser{Version: "1", Parse: parse}

const (
	provider = "samsung_health"

	deviceTable = "com.samsung.health.device_profile"
	stepTrend   = "com.samsung.shealth.step_daily_trend"
	stepSummary = "com.samsung.shealth.tracker.pedometer_day_summary"
	sleepTable  = "com.samsung.shealth.sleep"
	stageTable  = "com.samsung.health.sleep_stage"

	// SOURCE_TYPE_ALL of the SDK: the app has removed the overlap of the devices.
	allDevices = "-2"
)

// dailyTotals is a source of its own, because its days are not measured by one device.
var dailyTotals = ingest.Source{Provider: provider, Device: "all devices", App: "daily totals"}

// tables are the ones with known health data. The columns in files name JSON files.
var tables = map[string]struct {
	parse func(*parser, row)
	files []string
}{
	stepTrend:   {parse: steps},
	stepSummary: {parse: steps},
	"com.samsung.shealth.calories_burned.details":   {parse: energy},
	"com.samsung.health.floors_climbed":             {parse: single("floors", "count", "floor")},
	"com.samsung.shealth.tracker.heart_rate":        {parse: heartRate, files: []string{"binning_data"}},
	"com.samsung.health.hrv":                        {parse: variability, files: []string{"binning_data"}},
	"com.samsung.health.respiratory_rate":           {parse: single("respiratory_rate", "breaths/min", "average")},
	"com.samsung.shealth.tracker.oxygen_saturation": {parse: single("oxygen_saturation", "%", "spo2")},
	"com.samsung.health.skin_temperature":           {parse: skinTemperature},
	"com.samsung.shealth.stress":                    {parse: single("stress", "points", "score")},
	"com.samsung.shealth.vitality_score":            {parse: energyScore},
	"com.samsung.health.weight":                     {parse: weight},
	"com.samsung.health.height":                     {parse: single("height", "cm", "height")},
	"com.samsung.health.blood_pressure":             {parse: bloodPressure},
	"com.samsung.shealth.blood_pressure":            {parse: bloodPressure},
	"com.samsung.health.blood_glucose":              {parse: single("blood_glucose", "mmol/L", "glucose")},
	"com.samsung.shealth.blood_glucose":             {parse: single("blood_glucose", "mmol/L", "glucose")},
	"com.samsung.health.body_temperature":           {parse: single("body_temperature", "degC", "temperature")},
	"com.samsung.health.water_intake":               {parse: single("hydration", "mL", "amount")},
	sleepTable:                                      {parse: sleep},
	stageTable:                                      {parse: stage},
	"com.samsung.shealth.exercise":                  {parse: exercise, files: []string{"live_data", "location_data"}},
}

// order is the order of the messages after the steps. Sleep comes before its stages.
var order = []string{
	"com.samsung.shealth.calories_burned.details",
	"com.samsung.health.floors_climbed",
	"com.samsung.shealth.tracker.heart_rate",
	"com.samsung.health.hrv",
	"com.samsung.health.respiratory_rate",
	"com.samsung.shealth.tracker.oxygen_saturation",
	"com.samsung.health.skin_temperature",
	"com.samsung.shealth.stress",
	"com.samsung.shealth.vitality_score",
	"com.samsung.health.weight",
	"com.samsung.health.height",
	"com.samsung.health.blood_pressure",
	"com.samsung.shealth.blood_pressure",
	"com.samsung.health.blood_glucose",
	"com.samsung.shealth.blood_glucose",
	"com.samsung.health.body_temperature",
	"com.samsung.health.water_intake",
	sleepTable,
	stageTable,
	"com.samsung.shealth.exercise",
}

// again has tables that say what others say too. In a message their name says so, because
// reading both would count twice.
var again = []string{
	stepSummary,
	"com.samsung.shealth.activity.day_summary",         // steps, floors and energy of a day
	"com.samsung.shealth.tracker.pedometer_step_count", // the last weeks of the step trend by minute
	"com.samsung.shealth.tracker.floors_day_summary",
	"com.samsung.shealth.sleep_combined", // sleeps that the sleep table has one by one
}

type parser struct {
	ingest.Batch
	files   map[string]json.RawMessage
	devices map[string]device
	sleeps  map[string]int // index of the session by id
}

func parse(m ingest.Message) (ingest.Batch, error) {
	if m.Kind == keep.Kind {
		return keep.Parse(m.Body)
	}
	var body message
	if err := json.Unmarshal(m.Body, &body); err != nil {
		return ingest.Batch{}, errors.New("not a message of this reader") // the original error quotes the input
	}
	p := parser{files: body.Files, devices: body.Devices, sleeps: map[string]int{}}
	p.Unknown = map[string]int{}
	for name, n := range body.Unread {
		p.Unknown[keep.LeftOut+name] += n
	}
	for _, t := range body.Tables {
		f := tables[t.Name].parse
		if f == nil {
			p.Unknown[t.Name] += len(t.Rows)
			continue
		}
		r := view(t)
		for _, cells := range t.Rows {
			r.cells = cells
			f(&p, r)
		}
	}
	return p.Batch, nil
}

// row finds cells by the last part of the column name. Some columns have the full name of
// their type in front, and which ones differs between tables.
type row struct {
	table  string
	column map[string]int
	cells  []string
}

// view shows the first row of a table.
func view(t table) row {
	r := row{table: t.Name, column: make(map[string]int, len(t.Columns))}
	for i, name := range t.Columns {
		dot := strings.LastIndexByte(name, '.')
		// The full name is the measured one where a table has both.
		if _, ok := r.column[name[dot+1:]]; !ok || dot >= 0 {
			r.column[name[dot+1:]] = i
		}
	}
	if len(t.Rows) > 0 {
		r.cells = t.Rows[0]
	}
	return r
}

func (r row) get(column string) string {
	if i, ok := r.column[column]; ok && i < len(r.cells) {
		return strings.TrimSpace(r.cells[i])
	}
	return ""
}

// num is nil for an empty cell and for zero, which the app writes when it has no value.
func (r row) num(column string) *float64 {
	v, err := strconv.ParseFloat(r.get(column), 64)
	if err != nil || v == 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

// when reads the two forms of a time. Both are UTC, whatever time_offset says.
func (r row) when(column string) time.Time {
	s := r.get(column)
	if ms, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.UnixMilli(ms).UTC()
	}
	t, _ := time.Parse(time.DateTime, s) // also accepts fractions of a second
	return t
}

// span is false without a start. A value without an end was measured at a moment.
func (r row) span() (start, end time.Time, ok bool) {
	start, end = r.when("start_time"), r.when("end_time")
	if end.Before(start) {
		end = start
	}
	return start, end, !start.IsZero()
}

// day is the date of a total. The app writes it as midnight UTC, wherever the person was.
func (r row) day() (time.Time, bool) {
	t := r.when("day_time")
	return t.Truncate(24 * time.Hour), !t.IsZero()
}

// offset reads UTC+0200, and the milliseconds of the SDK.
func (r row) offset() *int {
	s := r.get("time_offset")
	if t, err := time.Parse("UTC-0700", s); err == nil {
		_, seconds := t.Zone()
		return new(seconds / 60)
	}
	if ms, err := strconv.Atoi(s); err == nil && ms%60_000 == 0 {
		return new(ms / 60_000)
	}
	return nil
}

func (p *parser) source(r row) ingest.Source {
	id := r.get("deviceuuid")
	return ingest.Source{Provider: provider, Device: cmp.Or(p.devices[id].Model, id), App: r.get("pkg_name")}
}

func (p *parser) record(r row, src ingest.Source, id string) ingest.Record {
	version := r.when("update_time")
	for _, column := range []string{"create_time", "start_time", "day_time"} {
		if version.IsZero() {
			version = r.when(column)
		}
	}
	return ingest.Record{Source: src, ID: id, Version: version}
}

// skip counts a row that cannot be used.
func (p *parser) skip(r row, why string) { p.Unknown[r.table+" ("+why+")"]++ }

func (p *parser) add(rec ingest.Record, metric, unit string, value *float64, start, end time.Time, offset *int) {
	if value != nil {
		p.Readings = append(p.Readings, ingest.Reading{Record: rec, Metric: metric, Unit: unit, Value: *value,
			Start: start, End: end, OffsetMinutes: offset})
	}
}

// addDay adds the total of a whole day.
func (p *parser) addDay(rec ingest.Record, metric, unit string, value *float64, day time.Time) {
	p.add(rec, metric, unit, value, day, day.AddDate(0, 0, 1), new(0))
}

// measured returns what most rows have in common.
func (p *parser) measured(r row) (rec ingest.Record, start, end time.Time, ok bool) {
	start, end, ok = r.span()
	id := r.get("datauuid")
	if !ok || id == "" {
		p.skip(r, "no time or id")
		return rec, start, end, false
	}
	return p.record(r, p.source(r), id), start, end, true
}

// single is for tables with one value in a row.
func single(metric, unit, column string) func(*parser, row) {
	return func(p *parser, r row) {
		if rec, start, end, ok := p.measured(r); ok {
			p.add(rec, metric, unit, r.num(column), start, end, r.offset())
		}
	}
}

// isMerged recognizes the steps of all devices together.
func isMerged(r row, d device) bool {
	if r.table == stepTrend {
		return r.get("source_type") == allDevices
	}
	return d.Group == "0" || strings.EqualFold(d.Model, "combined")
}

// steps gives each day an id that both step tables share, and that does not change when
// the app writes the day again.
func steps(p *parser, r row) {
	day, ok := r.day()
	if !ok {
		p.skip(r, "no time or id")
		return
	}
	src := p.source(r)
	if isMerged(r, p.devices[r.get("deviceuuid")]) {
		src = dailyTotals
	}
	count := "count"
	if r.table == stepSummary {
		count = "step_count"
	}
	rec := p.record(r, src, "steps:"+day.Format(time.DateOnly))
	p.addDay(rec, "steps", "count", r.num(count), day)
	p.addDay(rec, "distance", "m", r.num("distance"), day)
}

// energy has the phone as its device, but the values are those of the whole day. A day can
// have two rows, so its id is the date.
func energy(p *parser, r row) {
	day, ok := r.day()
	if !ok {
		p.skip(r, "no time or id")
		return
	}
	rec := p.record(r, dailyTotals, "energy:"+day.Format(time.DateOnly))
	p.addDay(rec, "active_energy", "kcal", r.num("active_calorie"), day)
	p.addDay(rec, "resting_energy", "kcal", r.num("rest_calorie"), day)
}

func energyScore(p *parser, r row) {
	day, ok := r.day()
	id := r.get("datauuid")
	if !ok || id == "" {
		p.skip(r, "no time or id")
		return
	}
	p.addDay(p.record(r, p.source(r), id), "readiness_score", "points", r.num("total_score"), day)
}

func bloodPressure(p *parser, r row) {
	rec, start, end, ok := p.measured(r)
	if !ok {
		return
	}
	p.add(rec, "blood_pressure_systolic", "mmHg", r.num("systolic"), start, end, r.offset())
	p.add(rec, "blood_pressure_diastolic", "mmHg", r.num("diastolic"), start, end, r.offset())
	p.add(rec, "heart_rate", "bpm", r.num("pulse"), start, end, r.offset())
}

func weight(p *parser, r row) {
	rec, start, end, ok := p.measured(r)
	if !ok {
		return
	}
	for _, m := range []struct{ metric, unit, column string }{
		{"weight", "kg", "weight"}, {"height", "cm", "height"}, {"body_fat", "%", "body_fat"}, {"lean_mass", "kg", "fat_free_mass"},
	} {
		p.add(rec, m.metric, m.unit, r.num(m.column), start, end, r.offset())
	}
	// muscle_mass is a share in the SDK, skeletal muscle is not all muscle, and water is in
	// litres. No metric means the same.
	for _, column := range []string{"muscle_mass", "skeletal_muscle", "skeletal_muscle_mass", "total_body_water", "body_fat_mass", "basal_metabolic_rate"} {
		if r.num(column) != nil {
			p.Unknown[r.table+"."+column]++
		}
	}
}

// skinTemperature is absolute in the export. Only the difference to the usual one fits.
func skinTemperature(p *parser, r row) {
	rec, start, end, ok := p.measured(r)
	if !ok {
		return
	}
	value, usual := r.num("temperature"), r.num("baseline")
	if value == nil || usual == nil {
		p.skip(r, "no baseline")
		return
	}
	p.add(rec, "skin_temperature_change", "degC", new(*value-*usual), start, end, r.offset())
}

// points decodes the JSON file that a column names. A point with a wrong type loses only
// that field.
func points[T any](p *parser, r row, column string) []T {
	var out []T
	body := p.files[r.get(column)]
	if len(body) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, &out); err != nil {
		p.Unknown[r.table+"."+column+" (wrong form)"]++
	}
	return out
}

type bin struct {
	Start int64    `json:"start_time"`
	End   int64    `json:"end_time"`
	HR    *float64 `json:"heart_rate"`
	SDNN  *float64 `json:"sdnn"`
	RMSSD *float64 `json:"rmssd"`
}

func (b bin) span() (start, end time.Time) {
	return time.UnixMilli(b.Start).UTC(), time.UnixMilli(max(b.Start, b.End)).UTC()
}

func positive(v *float64) *float64 {
	if v == nil || *v <= 0 {
		return nil
	}
	return v
}

// heartRate uses the minutes of a continuous measurement, and the row for a single one.
func heartRate(p *parser, r row) {
	rec, start, end, ok := p.measured(r)
	if !ok {
		return
	}
	before := len(p.Readings)
	for _, b := range points[bin](p, r, "binning_data") {
		if b.Start > 0 {
			from, to := b.span()
			p.add(rec, "heart_rate", "bpm", positive(b.HR), from, to, r.offset())
		}
	}
	if len(p.Readings) == before {
		p.add(rec, "heart_rate", "bpm", r.num("heart_rate"), start, end, r.offset())
	}
}

func variability(p *parser, r row) {
	rec, _, _, ok := p.measured(r)
	if !ok {
		return
	}
	for _, b := range points[bin](p, r, "binning_data") {
		if b.Start > 0 {
			from, to := b.span()
			p.add(rec, "hrv_rmssd", "ms", positive(b.RMSSD), from, to, r.offset())
			p.add(rec, "hrv_sdnn", "ms", positive(b.SDNN), from, to, r.offset())
		}
	}
}

func sleep(p *parser, r row) {
	rec, start, end, ok := p.measured(r)
	if !ok {
		return
	}
	p.sleeps[rec.ID] = len(p.Sessions)
	p.Sessions = append(p.Sessions, ingest.Session{Record: rec, Kind: ingest.Sleep, Start: start, End: end, OffsetMinutes: r.offset()})
	p.add(rec, "sleep_score", "points", r.num("sleep_score"), end, end, r.offset())
}

var stageNames = map[string]string{"40001": ingest.Awake, "40002": ingest.Light, "40003": ingest.Deep, "40004": ingest.REM}

// stage adds to a sleep that is in the same message. Several messages can have parts of
// the same sleep, ingest joins them.
func stage(p *parser, r row) {
	i, ok := p.sleeps[r.get("sleep_id")]
	if !ok {
		p.skip(r, "no sleep")
		return
	}
	start, end, ok := r.span()
	if !ok {
		p.skip(r, "no time or id")
		return
	}
	name, ok := stageNames[r.get("stage")]
	if !ok {
		p.skip(r, "unknown stage")
		name = ingest.UnknownStage
	}
	p.Sessions[i].Stages = append(p.Sessions[i].Stages, ingest.Stage{Name: name, Start: start, End: end})
}

type (
	totals struct {
		Distance  *float64 `json:"distance_m,omitempty"`
		Energy    *float64 `json:"energy_kcal,omitempty"`
		AvgHR     *float64 `json:"avg_hr,omitempty"`
		MaxHR     *float64 `json:"max_hr,omitempty"`
		MinHR     *float64 `json:"heartRateMin,omitempty"`
		Elevation *float64 `json:"elevation_gain_m,omitempty"`
		Duration  *float64 `json:"duration_s,omitempty"` // without pauses
	}
	point struct {
		T       float64  `json:"t"`
		HR      *float64 `json:"hr,omitempty"`
		Speed   *float64 `json:"speed,omitempty"`
		Power   *float64 `json:"power,omitempty"`
		Cadence *float64 `json:"cadence,omitempty"`
		Lat     *float64 `json:"lat,omitempty"`
		Lon     *float64 `json:"lon,omitempty"`
		Alt     *float64 `json:"alt,omitempty"`
	}
	live struct {
		Start   int64    `json:"start_time"`
		HR      *float64 `json:"heart_rate"`
		Speed   *float64 `json:"speed"`
		Power   *float64 `json:"power"`
		Cadence *float64 `json:"cadence"`
		Lat     *float64 `json:"latitude"`
		Lon     *float64 `json:"longitude"`
		Alt     *float64 `json:"altitude"`
	}
)

func exercise(p *parser, r row) {
	rec, start, end, ok := p.measured(r)
	if !ok {
		return
	}
	activity, ok := activities[r.get("exercise_type")]
	if !ok {
		activity = "other"
		p.skip(r, "unknown activity")
	}
	details := struct {
		Totals totals  `json:"totals"`
		Curve  []point `json:"curve,omitempty"`
	}{
		Totals: totals{r.num("distance"), r.num("calorie"), r.num("mean_heart_rate"), r.num("max_heart_rate"),
			r.num("min_heart_rate"), r.num("altitude_gain"), r.num("duration")},
		Curve: curve(start, end, append(points[live](p, r, "live_data"), points[live](p, r, "location_data")...)),
	}
	if d := details.Totals.Duration; d != nil {
		*d /= 1000
	}
	body, err := json.Marshal(details)
	if err != nil {
		p.skip(r, "impossible curve")
		body = nil
	}
	p.Sessions = append(p.Sessions, ingest.Session{Record: rec, Kind: ingest.Workout, Activity: activity,
		Start: start, End: end, OffsetMinutes: r.offset(), Details: body})
	p.add(rec, "vo2_max", "mL/kg/min", r.num("vo2_max"), end, end, r.offset())
}

// curve joins heart rate, speed and places, which the app writes as points of their own.
func curve(start, end time.Time, all []live) []point {
	slices.SortStableFunc(all, func(a, b live) int { return cmp.Compare(a.Start, b.Start) })
	var out []point
	last := int64(-1)
	for _, l := range all {
		t := l.Start - start.UnixMilli()
		if t < 0 || l.Start > end.UnixMilli() {
			continue
		}
		if t != last || len(out) == 0 {
			out, last = append(out, point{T: float64(t) / 1000}), t
		}
		o := &out[len(out)-1]
		o.HR, o.Speed = cmp.Or(positive(l.HR), o.HR), cmp.Or(l.Speed, o.Speed)
		o.Power, o.Cadence = cmp.Or(l.Power, o.Power), cmp.Or(l.Cadence, o.Cadence)
		if l.Lat != nil && l.Lon != nil && math.Abs(*l.Lat) <= 90 && math.Abs(*l.Lon) <= 180 {
			o.Lat, o.Lon, o.Alt = l.Lat, l.Lon, cmp.Or(l.Alt, o.Alt)
		}
	}
	return slices.DeleteFunc(out, func(o point) bool { return o == point{T: o.T} })
}
