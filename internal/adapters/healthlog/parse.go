package healthlog

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/heliopsy/vitalsink/internal/ingest"
)

// provider covers everything from Health Connect. Record ids are unique within it, also
// after the phone was paired again.
const provider = "health-connect"

// Parser reads the bodies of the batch endpoint.
var Parser = ingest.Parser{Version: "1", Parse: func(m ingest.Message) (ingest.Batch, error) {
	u, err := read(m)
	return u.batch, err
}}

type field struct{ name, metric, unit string }

// spots are records with one moment and named values.
var spots = map[string][]field{
	"WeightRecord":                    {{"weight", "weight", "g"}},
	"BodyFatRecord":                   {{"percentage", "body_fat", "%"}},
	"LeanBodyMassRecord":              {{"mass", "lean_mass", "g"}},
	"BoneMassRecord":                  {{"mass", "bone_mass", "g"}},
	"HeightRecord":                    {{"height", "height", "m"}},
	"BloodPressureRecord":             {{"systolic", "blood_pressure_systolic", "mmHg"}, {"diastolic", "blood_pressure_diastolic", "mmHg"}},
	"RestingHeartRateRecord":          {{"beats_per_minute", "resting_heart_rate", "bpm"}},
	"HeartRateVariabilityRmssdRecord": {{"heart_rate_variability_millis", "hrv_rmssd", "ms"}},
	"OxygenSaturationRecord":          {{"percentage", "oxygen_saturation", "%"}},
	"RespiratoryRateRecord":           {{"rate", "respiratory_rate", "breaths/min"}},
	"BloodGlucoseRecord":              {{"level", "blood_glucose", "mmol/L"}},
	"BodyTemperatureRecord":           {{"temperature", "body_temperature", "degC"}},
	"Vo2MaxRecord":                    {{"vo2_milliliters_per_minute_kilogram", "vo2_max", "mL/kg/min"}},
}

// Records with a shape of their own.
const (
	heartRate       = "HeartRateRecord"
	skinTemperature = "SkinTemperatureRecord"
	sleep           = "SleepSessionRecord"
	exercise        = "ExerciseSessionRecord"
)

var others = []string{heartRate, skinTemperature, sleep, exercise}

// totals are figures for a whole day. Energy comes in small calories, so it is divided.
var totals = map[string]struct {
	metric, unit string
	divisor      float64
}{
	"STEPS_COUNT_TOTAL":      {"steps", "count", 1},
	"DISTANCE_TOTAL":         {"distance", "m", 1},
	"FLOORS_CLIMBED_TOTAL":   {"floors", "count", 1},
	"ACTIVE_CALORIES_TOTAL":  {"active_energy", "kcal", 1000},
	"BASAL_CALORIES_TOTAL":   {"resting_energy", "kcal", 1000},
	"HYDRATION_VOLUME_TOTAL": {"hydration", "L", 1},
}

// kept are types without a metric. The app sends them only if we ask, and the originals shall
// hold everything. Once one gets a metric, a replay brings out its values. Days of phone use
// (SCREEN_TIME_DAY) are missing on purpose: they are no health data, and quite private.
var (
	kept = []string{
		"BasalBodyTemperatureRecord", "BodyWaterMassRecord", "CervicalMucusRecord", "IntermenstrualBleedingRecord",
		"MenstruationFlowRecord", "MenstruationPeriodRecord", "MindfulnessSessionRecord", "NutritionRecord",
		"OvulationTestRecord", "SexualActivityRecord",
	}
	keptTotals = []string{"WHEELCHAIR_PUSHES_COUNT_TOTAL"}
)

// known says whether a record of this type has a parser.
func known(kind string) bool {
	_, spot := spots[kind]
	return spot || slices.Contains(others, kind)
}

// stages are the codes of Health Connect.
var stages = map[int]string{
	0: ingest.UnknownStage, 1: ingest.Awake, 2: ingest.Sleeping, 3: ingest.OutOfBed,
	4: ingest.Light, 5: ingest.Deep, 6: ingest.REM, 7: ingest.AwakeInBed,
}

// activities are the codes of Health Connect.
var activities = map[int]string{
	2: "badminton", 4: "baseball", 5: "basketball", 8: "biking", 9: "biking_stationary", 10: "boot_camp",
	11: "boxing", 13: "calisthenics", 14: "cricket", 16: "dancing", 25: "elliptical", 26: "exercise_class",
	27: "fencing", 28: "football_american", 29: "football_australian", 31: "frisbee_disc", 32: "golf",
	33: "guided_breathing", 34: "gymnastics", 35: "handball", 36: "high_intensity_interval_training",
	37: "hiking", 38: "ice_hockey", 39: "ice_skating", 44: "martial_arts", 46: "paddling", 47: "paragliding",
	48: "pilates", 50: "racquetball", 51: "rock_climbing", 52: "roller_hockey", 53: "rowing",
	54: "rowing_machine", 55: "rugby", 56: "running", 57: "running_treadmill", 58: "sailing",
	59: "scuba_diving", 60: "skating", 61: "skiing", 62: "snowboarding", 63: "snowshoeing", 64: "soccer",
	65: "softball", 66: "squash", 68: "stair_climbing", 69: "stair_climbing_machine", 70: "strength_training",
	71: "stretching", 72: "surfing", 73: "swimming_open_water", 74: "swimming_pool", 75: "table_tennis",
	76: "tennis", 78: "volleyball", 79: "walking", 80: "water_polo", 81: "weightlifting", 82: "wheelchair", 83: "yoga",
}

type record struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Package string `json:"package"`
	Device  struct {
		Manufacturer string `json:"manufacturer"`
		Model        string `json:"model"`
	} `json:"device"`
	LastModified *time.Time `json:"lastModified"`

	Time   time.Time `json:"time"`
	Offset *int      `json:"zoneOffsetSeconds"`

	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	StartOffset *int      `json:"startZoneOffsetSeconds"`
	EndOffset   *int      `json:"endZoneOffsetSeconds"`

	Fields  map[string]any `json:"fields"`
	Height  *float64       `json:"height"`
	Samples []sample       `json:"samples"`
	Deltas  []struct {
		Time  time.Time `json:"time"`
		Delta *float64  `json:"delta"`
	} `json:"deltas"`
	Stages []struct {
		Start time.Time `json:"start"`
		End   time.Time `json:"end"`
		Stage *int      `json:"stage"`
	} `json:"stages"`

	ExerciseType *int   `json:"exerciseType"`
	Title        string `json:"title"`
	Notes        string `json:"notes"`
	Totals       *struct {
		EnergyKcal   *float64 `json:"energyKcal"`
		DistanceM    *float64 `json:"distanceM"`
		Steps        *float64 `json:"steps"`
		ElevationM   *float64 `json:"elevationM"`
		HeartRateMin *float64 `json:"heartRateMin"`
		HeartRateAvg *float64 `json:"heartRateAvg"`
		HeartRateMax *float64 `json:"heartRateMax"`
		PauseSec     *float64 `json:"pauseSec"`
	} `json:"totals"`
	Route []struct {
		Time time.Time `json:"time"`
		Lat  *float64  `json:"lat"`
		Lon  *float64  `json:"lon"`
		Alt  *float64  `json:"alt"`
	} `json:"route"`
}

type sample struct {
	Time time.Time `json:"time"`
	BPM  *float64  `json:"bpm"`
}

// details is what session.details holds for a workout. Curve and Totals have the shape all
// sources share. Absent keys keep what an earlier part of the same version brought, so the
// route, which can come later, is not part of the curve.
type details struct {
	ExerciseType *int           `json:"exerciseType,omitempty"`
	Title        string         `json:"title,omitempty"`
	Notes        string         `json:"notes,omitempty"`
	Totals       *workoutTotals `json:"totals,omitempty"`
	Curve        []curvePoint   `json:"curve,omitempty"`
	Route        []routePoint   `json:"route,omitempty"`
}

// workoutTotals has no shared name for the last three, so they keep the app's.
type workoutTotals struct {
	Distance  *float64 `json:"distance_m,omitempty"`
	Energy    *float64 `json:"energy_kcal,omitempty"`
	AvgHR     *float64 `json:"avg_hr,omitempty"`
	MaxHR     *float64 `json:"max_hr,omitempty"`
	Elevation *float64 `json:"elevation_gain_m,omitempty"`
	MinHR     *float64 `json:"heartRateMin,omitempty"`
	Steps     *float64 `json:"steps,omitempty"`
	Pause     *float64 `json:"pauseSec,omitempty"`
}

// T is in seconds since the start of the session.
type curvePoint struct {
	T  float64 `json:"t"`
	HR float64 `json:"hr"`
}

type routePoint struct {
	T   float64  `json:"t"`
	Lat float64  `json:"lat"`
	Lon float64  `json:"lon"`
	Alt *float64 `json:"alt,omitempty"`
}

// workout leaves out points from before the start, because readers expect no negative time,
// and points without a value. The original keeps them.
func workout(r record) details {
	d := details{ExerciseType: r.ExerciseType, Title: r.Title, Notes: r.Notes}
	if t := r.Totals; t != nil {
		d.Totals = &workoutTotals{t.DistanceM, t.EnergyKcal, t.HeartRateAvg, t.HeartRateMax, t.ElevationM, t.HeartRateMin, t.Steps, t.PauseSec}
	}
	for _, s := range r.Samples {
		if s.BPM != nil && !s.Time.Before(r.Start) {
			d.Curve = append(d.Curve, curvePoint{s.Time.Sub(r.Start).Seconds(), *s.BPM})
		}
	}
	for _, p := range r.Route {
		if p.Lat != nil && p.Lon != nil && !p.Time.Before(r.Start) {
			d.Route = append(d.Route, routePoint{p.Time.Sub(r.Start).Seconds(), *p.Lat, *p.Lon, p.Alt})
		}
	}
	return d
}

type aggregate struct {
	Metric     string     `json:"metric"`
	Day        string     `json:"day"`
	Value      *float64   `json:"value"`
	ComputedAt *time.Time `json:"computedAt"`
}

// item is one entry of the message, in the words the app expects. The status can still
// change when the item is stored.
type item struct {
	Kind   string `json:"kind"`
	Index  int    `json:"index"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	id     string
}

// parsed is a message with an answer for each item.
type parsed struct {
	batch   ingest.Batch
	items   []item
	samples int // counted like the app does: heart rate samples and route points
}

// read never fails because of a single item. It hands broken items to the ingester in a
// form that it rejects, so they are counted with the message.
func read(m ingest.Message) (parsed, error) {
	var body struct {
		Records    []json.RawMessage `json:"records"`
		Aggregates []json.RawMessage `json:"aggregates"`
		Deletes    []string          `json:"deletes"`
	}
	if err := json.Unmarshal(m.Body, &body); err != nil {
		return parsed{}, errors.New("not a batch") // the JSON error can quote a value
	}
	u := parsed{batch: ingest.Batch{Unknown: map[string]int{}}}
	present := map[string]bool{}
	for i, raw := range body.Records {
		it := item{Kind: "record", Index: i, Status: "inserted"}
		var r record
		if json.Unmarshal(raw, &r) != nil || r.Type == "" {
			it.Status, it.Reason = "rejected", "malformed"
			var head struct{ ID, Type string }
			err := json.Unmarshal(raw, &head)
			it.id = head.ID
			if err == nil && head.Type != "" && !known(head.Type) {
				// A new type may use the same names for something else.
				it.Status, it.Reason = "inserted", ""
				u.batch.Unknown[head.Type]++
			} else {
				u.broken(m, it.id)
			}
		} else {
			it.id = r.ID
			u.samples += len(r.Samples) + len(r.Route)
			if reason := u.record(m, r); reason != "" {
				it.Status, it.Reason = "skipped", reason
			}
		}
		if it.Reason == "" && it.id != "" {
			present[it.id] = true
		}
		u.items = append(u.items, it)
	}
	for i, raw := range body.Aggregates {
		it := item{Kind: "aggregate", Index: i, Status: "inserted"}
		var a aggregate
		if json.Unmarshal(raw, &a) != nil || a.Metric == "" {
			var head struct{ Metric string }
			err := json.Unmarshal(raw, &head)
			if _, ok := totals[head.Metric]; err == nil && head.Metric != "" && !ok {
				u.batch.Unknown[head.Metric]++
			} else {
				it.Status, it.Reason = "rejected", "malformed"
				u.broken(m, "")
			}
		} else {
			it.id = "day:" + a.Metric + ":" + a.Day
			u.total(m, it.id, a)
		}
		u.items = append(u.items, it)
	}
	for i, id := range body.Deletes {
		it := item{Kind: "delete", Index: i, Status: "deleted", id: id}
		// The app reads a record after the change log told it about the deletion. So a
		// record that is here as well was created again under its old id.
		if present[id] {
			it.Status, it.Reason = "skipped", "superseded"
		} else {
			u.batch.Deletions = append(u.batch.Deletions, ingest.Deletion{Provider: provider, RecordID: id})
		}
		u.items = append(u.items, it)
	}
	return u, nil
}

// broken adds a reading without a time.
func (u *parsed) broken(m ingest.Message, id string) {
	u.batch.Readings = append(u.batch.Readings, ingest.Reading{
		Record: ingest.Record{Source: ingest.Source{Provider: provider}, ID: id, Version: m.ReceivedAt},
		Metric: "heart_rate", Unit: "bpm",
	})
}

// record adds the content of r. It returns why there is nothing to store, or nothing.
func (u *parsed) record(m ingest.Message, r record) string {
	rec := ingest.Record{
		Source: ingest.Source{Provider: provider, App: r.Package, Device: strings.TrimSpace(r.Device.Manufacturer + " " + r.Device.Model)},
		ID:     r.ID, Version: version(m, r.LastModified),
	}
	reading := func(metric, unit string, at time.Time, value float64, offset *int) {
		u.batch.Readings = append(u.batch.Readings, ingest.Reading{
			Record: rec, Metric: metric, Unit: unit, Value: value, Start: at, End: at, OffsetMinutes: minutes(offset),
		})
	}
	switch r.Type {
	case heartRate:
		if len(r.Samples) == 0 {
			return "empty"
		}
		for _, s := range r.Samples {
			reading("heart_rate", "bpm", s.Time, number(s.BPM), r.StartOffset)
		}
	case skinTemperature:
		if len(r.Deltas) == 0 {
			return "empty"
		}
		for _, d := range r.Deltas {
			reading("skin_temperature_change", "degC", d.Time, number(d.Delta), r.StartOffset)
		}
	case sleep:
		s := ingest.Session{Record: rec, Kind: ingest.Sleep, Start: r.Start, End: r.End, OffsetMinutes: minutes(first(r.EndOffset, r.StartOffset))}
		for _, st := range r.Stages {
			name := "not in the list" // the ingester rejects it
			if st.Stage != nil && stages[*st.Stage] != "" {
				name = stages[*st.Stage]
			}
			s.Stages = append(s.Stages, ingest.Stage{Name: name, Start: st.Start, End: st.End})
		}
		u.batch.Sessions = append(u.batch.Sessions, s)
	case exercise:
		activity := "other"
		if r.ExerciseType != nil && activities[*r.ExerciseType] != "" {
			activity = activities[*r.ExerciseType]
		}
		// The totals and the curve stay with the workout. As readings they would count
		// twice, because the day totals and the heart rate records contain them.
		d, err := json.Marshal(workout(r))
		if err != nil {
			d = json.RawMessage("{") // cannot happen, and the ingester would reject it
		}
		u.batch.Sessions = append(u.batch.Sessions, ingest.Session{
			Record: rec, Kind: ingest.Workout, Activity: activity, Start: r.Start, End: r.End,
			OffsetMinutes: minutes(first(r.StartOffset, r.EndOffset)), Details: d,
		})
	default:
		fields, ok := spots[r.Type]
		if !ok {
			// The original is stored, and the app must not send it again.
			u.batch.Unknown[r.Type]++
			return ""
		}
		for _, f := range fields {
			value, ok := r.Fields[f.name].(float64)
			if !ok {
				value = math.NaN()
			}
			if r.Type == "HeightRecord" { // the only one outside of fields
				value = number(r.Height)
			}
			reading(f.metric, f.unit, r.Time, value, r.Offset)
		}
	}
	return ""
}

// total adds a day total. The app names the day but no time zone, so the reading spans the
// day in UTC and says that UTC was local: it then belongs to that day for every tenant.
// It has no app or device, because Health Connect merges them.
func (u *parsed) total(m ingest.Message, id string, a aggregate) {
	t, ok := totals[a.Metric]
	if !ok {
		u.batch.Unknown[a.Metric]++
		return
	}
	r := ingest.Reading{
		Record: ingest.Record{Source: ingest.Source{Provider: provider}, ID: id, Version: version(m, a.ComputedAt)},
		Metric: t.metric, Unit: t.unit, Value: number(a.Value) / t.divisor, OffsetMinutes: new(0),
	}
	if day, err := time.Parse(time.DateOnly, a.Day); err == nil { // otherwise it has no time and is rejected
		r.Start, r.End = day, day.AddDate(0, 0, 1)
	}
	u.batch.Readings = append(u.batch.Readings, r)
}

// version falls back to the arrival, which a replay does not change.
func version(m ingest.Message, t *time.Time) time.Time {
	if t == nil {
		return m.ReceivedAt
	}
	return *t
}

// number makes a missing value one that is rejected, instead of zero.
func number(v *float64) float64 {
	if v == nil {
		return math.NaN()
	}
	return *v
}

func first(a, b *int) *int {
	if a != nil {
		return a
	}
	return b
}

func minutes(seconds *int) *int {
	if seconds == nil {
		return nil
	}
	return new(*seconds / 60)
}
