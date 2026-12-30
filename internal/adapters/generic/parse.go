// Package generic is the adapter for vitalsink's own upload format, meant for scripts and
// tools that no other adapter covers. docs/generic-format.md describes it.
package generic

import (
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Format is the name and version every message carries. An incompatible change gets a new number.
const Format = "vitalsink-generic-1"

const (
	// Every reading can be a record of its own, and storing looks up each record.
	maxReadings  = 500
	maxSessions  = 100
	maxDeletions = 500

	maxValue = 1e9

	// A clock may be wrong, but a version far in the future would block later corrections.
	clockError = 24 * time.Hour
)

// Parser reads stored messages.
var Parser = ingest.Parser{Version: "1", Parse: parse}

// metrics are the names and units of the metric table without those calculated from sessions.
var metrics = map[string]string{
	"heart_rate": "bpm", "resting_heart_rate": "bpm",
	"hrv_rmssd": "ms", "hrv_sdnn": "ms",
	"respiratory_rate":  "breaths/min",
	"oxygen_saturation": "%", "body_fat": "%", "body_water": "%",
	"body_temperature": "degC", temperatureChange: "degC",
	"blood_pressure_systolic": "mmHg", "blood_pressure_diastolic": "mmHg",
	"blood_glucose": "mmol/L",
	"vo2_max":       "mL/kg/min", "vo2_max_cycling": "mL/kg/min", "vo2_max_rowing": "mL/kg/min",
	"fitness_age": "years",
	"stress":      "points", "body_battery": "points", "sleep_score": "points", "readiness_score": "points",
	"recovery_time": "min", "race_time_5k": "min", "race_time_10k": "min", "race_time_half_marathon": "min", "race_time_marathon": "min",
	"heat_acclimation": "%",
	"training_load":    "points", "endurance_score": "points",
	"body_battery_highest": "points", "body_battery_lowest": "points", "body_battery_wake": "points",
	"weight": "kg", "lean_mass": "kg", "muscle_mass": "kg", "bone_mass": "kg",
	"height": "m", "distance": "m",
	"bmi":   "kg/m2",
	"steps": "count", "floors": "count", "step_goal": "count",
	"active_energy": "kcal", "resting_energy": "kcal", "total_energy": "kcal",
	"moderate_activity": "min", "vigorous_activity": "min", "intensity_goal": "min",
	"sedentary_time": "min", "sleep_need": "min",
	"stress_rest": "min", "stress_low": "min", "stress_medium": "min", "stress_high": "min",
	"hrv_week": "ms", "hrv_range_low": "ms", "hrv_range_high": "ms",
	"hydration": "mL",
}

// Only this one can be below zero.
const temperatureChange = "skin_temperature_change"

var stages = []string{
	ingest.Awake, ingest.AwakeInBed, ingest.OutOfBed, ingest.InBed, ingest.UnknownStage,
	ingest.Sleeping, ingest.Light, ingest.Deep, ingest.REM,
}

// The schema in docs/ has the same patterns. Go and JSON Schema agree on this syntax.
var (
	formatPattern   = regexp.MustCompile("^" + Format + "$")
	sourcePattern   = regexp.MustCompile(`^[^/\x00-\x1f\x7f]{1,60}$`) // "/" separates it in record ids
	idPattern       = regexp.MustCompile(`^[ -~]{1,200}$`)
	namePattern     = regexp.MustCompile(`^[a-z][a-z0-9_]{0,59}$`)
	unitPattern     = regexp.MustCompile(`^[ -~]{1,20}$`)
	stagePattern    = regexp.MustCompile("^(" + strings.Join(stages, "|") + ")$")
	deletionPattern = regexp.MustCompile("^(" + reading + "|" + ingest.Sleep + "|" + ingest.Workout + ")$")
)

// Kinds of records. Each has its own ids, so a script may number each of them from 1.
const reading = "reading"

type message struct {
	reader
	latest time.Time
	source string
	batch  ingest.Batch
}

func parse(m ingest.Message) (ingest.Batch, error) {
	p := message{reader: newReader(m.Body), latest: m.ReceivedAt.Add(clockError)}
	var format string
	err := p.object(func(name string) error {
		switch name {
		case "format":
			return p.text(&format, formatPattern, `must be "`+Format+`"`)
		case "source":
			return p.text(&p.source, sourcePattern, `must be a name of 1 to 60 characters without "/"`)
		case "readings":
			return p.array(maxReadings, p.reading)
		case "sleep":
			return p.array(maxSessions, func() error { return p.session(ingest.Sleep) })
		case "workouts":
			return p.array(maxSessions, func() error { return p.session(ingest.Workout) })
		case "deletions":
			return p.array(maxDeletions, p.deletion)
		}
		return p.unknownField()
	}, "format", "source")
	if err == nil {
		err = p.end()
	}
	if err != nil {
		return ingest.Batch{}, err
	}
	// The source can stand anywhere in the message, so records get it at the end.
	for i := range p.batch.Readings {
		p.complete(&p.batch.Readings[i].Record, m.ReceivedAt)
	}
	for i := range p.batch.Sessions {
		p.complete(&p.batch.Sessions[i].Record, m.ReceivedAt)
	}
	for i := range p.batch.Deletions {
		p.batch.Deletions[i].RecordID = p.source + "/" + p.batch.Deletions[i].RecordID
	}
	return p.batch, nil
}

// complete adds the source to the id, because a deletion applies to all sources of a provider.
// Without a version of its own, the message that arrives last is right.
func (p *message) complete(r *ingest.Record, received time.Time) {
	r.Source = ingest.Source{Provider: adapter, Device: p.source}
	r.ID = p.source + "/" + r.ID
	if r.Version.IsZero() {
		r.Version = received
	}
}

func (p *message) id(dst *string) error {
	return p.text(dst, idPattern, "must be 1 to 200 printable ASCII characters")
}

func (p *message) reading() error {
	var (
		id                  string
		r                   ingest.Reading
		start, end, updated moment
	)
	err := p.object(func(name string) error {
		switch name {
		case "metric":
			if err := p.text(&r.Metric, namePattern, "is not a known metric"); err != nil {
				return err
			}
			if _, ok := metrics[r.Metric]; !ok {
				return p.fail("is not a known metric")
			}
			return nil
		case "value":
			return p.number(&r.Value, -maxValue, maxValue)
		case "unit":
			return p.text(&r.Unit, unitPattern, "is not a known unit")
		case "start":
			return p.moment(&start, p.latest)
		case "end":
			return p.moment(&end, p.latest)
		case "id":
			return p.id(&id)
		case "updated":
			return p.moment(&updated, p.latest)
		}
		return p.unknownField()
	}, "metric", "value", "unit", "start")
	if err != nil {
		return err
	}
	if units := ingest.UnitsFor(metrics[r.Metric]); !slices.Contains(units, r.Unit) {
		return p.failAt("unit", "does not fit the metric, use: "+strings.Join(units, ", "))
	}
	if r.Value < 0 && r.Metric != temperatureChange {
		return p.failAt("value", "must not be below 0")
	}
	if end.IsZero() {
		end = start
	}
	if end.Before(start.Time) {
		return p.failAt("end", "is before the start")
	}
	if id == "" {
		id = r.Metric + "@" + utc(start)
	}
	r.ID, r.Version = reading+"/"+id, updated.Time
	r.Start, r.End, r.OffsetMinutes = start.Time, end.Time, start.offset
	p.batch.Readings = append(p.batch.Readings, r)
	return nil
}

func (p *message) session(kind string) error {
	var (
		id                  string
		s                   = ingest.Session{Kind: kind}
		start, end, updated moment
	)
	required := []string{"start", "end"}
	if kind == ingest.Workout {
		required = append(required, "activity")
	}
	err := p.object(func(name string) error {
		switch {
		case name == "start":
			return p.moment(&start, p.latest)
		case name == "end":
			return p.moment(&end, p.latest)
		case name == "id":
			return p.id(&id)
		case name == "updated":
			return p.moment(&updated, p.latest)
		case name == "stages" && kind == ingest.Sleep:
			return p.array(math.MaxInt, func() error { return p.stage(&s) })
		case name == "activity" && kind == ingest.Workout:
			return p.text(&s.Activity, namePattern, "must be a name of 1 to 60 characters from a-z, 0-9 and _, starting with a letter")
		case name == "details" && kind == ingest.Workout:
			return p.details(&s)
		}
		return p.unknownField()
	}, required...)
	if err != nil {
		return err
	}
	if !end.After(start.Time) {
		return p.failAt("end", "is not after the start")
	}
	if n := len(s.Stages); n > 0 && (s.Stages[0].Start.Before(start.Time) || s.Stages[n-1].End.After(end.Time)) {
		return p.failAt("stages", "must be between start and end")
	}
	if id == "" {
		id = utc(start)
	}
	s.ID, s.Version = kind+"/"+id, updated.Time
	s.Start, s.End, s.OffsetMinutes = start.Time, end.Time, start.offset
	if kind == ingest.Sleep {
		s.OffsetMinutes = end.offset // sleep belongs to the day it ends
	}
	p.batch.Sessions = append(p.batch.Sessions, s)
	return nil
}

func (p *message) stage(s *ingest.Session) error {
	var st ingest.Stage
	var start, end moment
	err := p.object(func(name string) error {
		switch name {
		case "stage":
			return p.text(&st.Name, stagePattern, "must be one of: "+strings.Join(stages, ", "))
		case "start":
			return p.moment(&start, p.latest)
		case "end":
			return p.moment(&end, p.latest)
		}
		return p.unknownField()
	}, "stage", "start", "end")
	if err != nil {
		return err
	}
	if !end.After(start.Time) {
		return p.failAt("end", "is not after the start")
	}
	// Overlapping stages would count the same minutes twice.
	if n := len(s.Stages); n > 0 && start.Before(s.Stages[n-1].End) {
		return p.failAt("start", "is before the end of the previous stage")
	}
	st.Start, st.End = start.Time, end.Time
	s.Stages = append(s.Stages, st)
	return nil
}

func (p *message) details(s *ingest.Session) error {
	var details struct {
		Totals map[string]float64   `json:"totals,omitempty"`
		Curve  []map[string]float64 `json:"curve,omitempty"`
	}
	err := p.object(func(name string) error {
		switch name {
		case "totals":
			details.Totals = map[string]float64{}
			return p.object(func(name string) error {
				switch name {
				case "distance_m", "energy_kcal", "avg_hr", "max_hr", "elevation_gain_m":
					return p.figure(details.Totals, name, 0, maxValue)
				}
				return p.unknownField()
			})
		case "curve":
			return p.array(math.MaxInt, func() error {
				point := map[string]float64{}
				if err := p.point(point); err != nil {
					return err
				}
				if n := len(details.Curve); n > 0 && point["t"] <= details.Curve[n-1]["t"] {
					return p.failAt("t", "is not after the previous point")
				}
				details.Curve = append(details.Curve, point)
				return nil
			})
		}
		return p.unknownField()
	})
	if err != nil {
		return err
	}
	s.Details, err = json.Marshal(details)
	return err
}

func (p *message) point(point map[string]float64) error {
	return p.object(func(name string) error {
		switch name {
		case "t", "hr", "speed", "power", "cadence":
			return p.figure(point, name, 0, maxValue)
		case "lat":
			return p.figure(point, name, -90, 90)
		case "lon":
			return p.figure(point, name, -180, 180)
		case "alt":
			return p.figure(point, name, -maxValue, maxValue)
		}
		return p.unknownField()
	}, "t")
}

func (p *message) figure(dst map[string]float64, name string, low, high float64) error {
	var f float64
	err := p.number(&f, low, high)
	dst[name] = f
	return err
}

func (p *message) deletion() error {
	var kind, id string
	err := p.object(func(name string) error {
		switch name {
		case "type":
			return p.text(&kind, deletionPattern, "must be reading, sleep or workout")
		case "id":
			return p.id(&id)
		}
		return p.unknownField()
	}, "type", "id")
	if err != nil {
		return err
	}
	p.batch.Deletions = append(p.batch.Deletions, ingest.Deletion{Provider: adapter, RecordID: kind + "/" + id})
	return nil
}

func utc(m moment) string { return m.UTC().Format(time.RFC3339Nano) }
