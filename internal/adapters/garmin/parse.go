package garmin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Name is the adapter's name in raw_message.
const Name = "garmin"

// Kinds of messages. Each is one of Garmin's answers.
const (
	kindHeartRate  = "heart-rate"
	kindDay        = "daily-summary"
	kindSleep      = "sleep"
	kindHRV        = "hrv"
	kindWeight     = "weight"
	kindActivities = "activities"
	// The activity from the list as JSON, directly followed by its file as downloaded. They
	// are one message because a newer version replaces a session as a whole.
	kindActivity   = "activity"
	kindVO2Max     = "vo2-max"
	kindFitnessAge = "fitness-age"
	kindHydration  = "hydration"
)

// Parser reads all kinds. Garmin does not say when it changed something, so the time of
// arrival is the version of every record.
//
// Version 2 also reads Body Battery, the parts of stress, sitting time, goals, sleep need, the
// HRV range and the BMI.
var Parser = ingest.Parser{Version: "2", Parse: parse,
	Reread: ingest.Reread{Versions: []string{"1"}, Kinds: []string{kindDay, kindSleep, kindHRV, kindWeight}}}

var source = ingest.Source{Provider: "garmin"}

func parse(m ingest.Message) (ingest.Batch, error) {
	p := parser{version: m.ReceivedAt, unknown: map[string]int{}}
	var err error
	switch m.Kind {
	case kindHeartRate:
		err = p.heartRate(m.Body)
	case kindDay:
		err = p.day(m.Body)
	case kindSleep:
		err = p.sleep(m.Body)
	case kindHRV:
		err = p.hrv(m.Body)
	case kindWeight:
		err = p.weight(m.Body)
	case kindVO2Max:
		err = p.vo2Max(m.Body)
	case kindFitnessAge:
		err = p.fitnessAge(m.Body)
	case kindHydration:
		err = p.hydration(m.Body)
	case kindActivities:
		// Only kept as the original. Each activity in it becomes a message of its own.
	case kindActivity:
		err = p.activity(m.Body)
	default:
		if !kept(m.Kind) {
			err = errors.New("unknown kind of message")
		}
		p.unknown[m.Kind]++ // no page has it yet, but the original is there
	}
	if err != nil {
		return ingest.Batch{}, err
	}
	return ingest.Batch{Readings: p.readings, Sessions: p.sessions, Unknown: p.unknown}, nil
}

type parser struct {
	version  time.Time
	readings []ingest.Reading
	sessions []ingest.Session
	unknown  map[string]int
}

func (p *parser) record(id string) ingest.Record {
	return ingest.Record{Source: source, ID: id, Version: p.version}
}

// add leaves out missing values.
func (p *parser) add(id, metric, unit string, value *float64, start, end time.Time, offset *int) {
	if value == nil {
		return
	}
	p.readings = append(p.readings, ingest.Reading{Record: p.record(id), Metric: metric, Unit: unit,
		Value: *value, Start: start, End: end, OffsetMinutes: offset})
}

func (p *parser) heartRate(body []byte) error {
	var a struct {
		Day         calendarDay `json:"calendarDate"`
		StartGMT    stamp       `json:"startTimestampGMT"`
		StartLocal  stamp       `json:"startTimestampLocal"`
		EndGMT      stamp       `json:"endTimestampGMT"`
		EndLocal    stamp       `json:"endTimestampLocal"`
		Resting     *float64    `json:"restingHeartRate"`
		Descriptors []struct {
			Index int    `json:"index"`
			Key   string `json:"key"`
		} `json:"heartRateValueDescriptors"`
		Values [][]json.RawMessage `json:"heartRateValues"`
	}
	if err := decode(body, &a); err != nil {
		return err
	}
	if a.Resting == nil && len(a.Values) == 0 {
		return nil
	}
	if a.Day == "" {
		return errors.New("no calendar date")
	}
	id := "heart-rate:" + string(a.Day)
	start := offset(a.StartLocal, a.StartGMT)
	each := start
	if end := offset(a.EndLocal, a.EndGMT); start == nil || end == nil || *start != *end {
		each = nil // the clocks changed on this day, so the tenant's time zone decides
	}
	at, bpm := 0, 1
	for _, d := range a.Descriptors {
		switch d.Key {
		case "timestamp":
			at = d.Index
		case "heartrate":
			bpm = d.Index
		}
	}
	bad := 0
	for _, row := range a.Values {
		if at < 0 || bpm < 0 || at >= len(row) || bpm >= len(row) {
			bad++
			continue
		}
		var t stamp
		var v *float64
		if t.UnmarshalJSON(row[at]) != nil || t.IsZero() || json.Unmarshal(row[bpm], &v) != nil {
			bad++
			continue
		}
		if v = positive(v); v != nil { // empty while the watch was off
			p.add(id, "heart_rate", "bpm", v, t.Time, t.Time, each)
		}
	}
	if bad > 0 {
		p.unknown["heart rate row"] = bad
	}
	if !a.StartGMT.IsZero() {
		p.add(id, "resting_heart_rate", "bpm", positive(a.Resting), a.StartGMT.Time, a.StartGMT.Time, start)
	}
	return nil
}

func (p *parser) day(body []byte) error {
	var a struct {
		Day        calendarDay `json:"calendarDate"`
		StartGMT   stamp       `json:"wellnessStartTimeGmt"`
		StartLocal stamp       `json:"wellnessStartTimeLocal"`
		EndGMT     stamp       `json:"wellnessEndTimeGmt"`
		HasData    *bool       `json:"includesWellnessData"`
		Steps      *float64    `json:"totalSteps"`
		Distance   *float64    `json:"totalDistanceMeters"`
		Floors     *float64    `json:"floorsAscended"`
		Active     *float64    `json:"activeKilocalories"`
		Resting    *float64    `json:"bmrKilocalories"`
		Total      *float64    `json:"totalKilocalories"`
		Moderate   *float64    `json:"moderateIntensityMinutes"`
		Vigorous   *float64    `json:"vigorousIntensityMinutes"`
		Stress     *float64    `json:"averageStressLevel"`

		BatteryHigh   maybe `json:"bodyBatteryHighestValue"`
		BatteryLow    maybe `json:"bodyBatteryLowestValue"`
		BatteryWake   maybe `json:"bodyBatteryAtWakeTime"`
		StressRest    maybe `json:"restStressDuration"`
		StressLow     maybe `json:"lowStressDuration"`
		StressMedium  maybe `json:"mediumStressDuration"`
		StressHigh    maybe `json:"highStressDuration"`
		Sitting       maybe `json:"sedentarySeconds"`
		StepGoal      maybe `json:"dailyStepGoal"`
		IntensityGoal maybe `json:"intensityMinutesGoal"`
	}
	if err := decode(body, &a); err != nil {
		return err
	}
	if a.StartGMT.IsZero() || a.HasData != nil && !*a.HasData {
		return nil // the watch was not worn, and zeros would look like a lazy day
	}
	if a.Day == "" {
		return errors.New("no calendar date")
	}
	id, start, end, local := "day:"+string(a.Day), a.StartGMT.Time, a.EndGMT.Time, offset(a.StartLocal, a.StartGMT)
	if end.Before(start) {
		end = start
	}
	for _, v := range []struct {
		metric, unit string
		value        *float64
	}{
		{"steps", "count", a.Steps}, {"distance", "m", a.Distance}, {"floors", "count", a.Floors},
		{"active_energy", "kcal", a.Active}, {"resting_energy", "kcal", a.Resting}, {"total_energy", "kcal", a.Total},
		{"moderate_activity", "min", a.Moderate}, {"vigorous_activity", "min", a.Vigorous},
	} {
		p.add(id, v.metric, v.unit, v.value, start, end, local)
	}
	if a.Stress != nil && *a.Stress >= 0 { // negative means not measured
		p.add(id, "stress", "points", a.Stress, start, end, local)
	}
	for _, v := range []struct {
		metric, unit string
		value        maybe
	}{
		{"body_battery_highest", "points", a.BatteryHigh}, {"body_battery_lowest", "points", a.BatteryLow}, {"body_battery_wake", "points", a.BatteryWake},
		{"sedentary_time", "s", a.Sitting}, {"step_goal", "count", a.StepGoal}, {"intensity_goal", "min", a.IntensityGoal},
	} {
		p.add(id, v.metric, v.unit, positive(v.value.v), start, end, local)
	}
	// Without a measurement all four are zero or missing. Otherwise zero means none of it.
	parts, measured := []maybe{a.StressRest, a.StressLow, a.StressMedium, a.StressHigh}, false
	for _, v := range parts {
		measured = measured || positive(v.v) != nil
	}
	for i, metric := range []string{"stress_rest", "stress_low", "stress_medium", "stress_high"} {
		if v := parts[i].v; measured && v != nil && *v >= 0 {
			p.add(id, metric, "s", v, start, end, local)
		}
	}
	return nil
}

func (p *parser) sleep(body []byte) error {
	var a struct {
		Day        calendarDay `json:"calendarDate"`
		StartGMT   stamp       `json:"sleepStartTimestampGMT"`
		EndGMT     stamp       `json:"sleepEndTimestampGMT"`
		EndLocal   stamp       `json:"sleepEndTimestampLocal"`
		Asleep     *float64    `json:"sleepTimeSeconds"`
		Deep       *float64    `json:"deepSleepSeconds"`
		Light      *float64    `json:"lightSleepSeconds"`
		REM        *float64    `json:"remSleepSeconds"`
		Awake      *float64    `json:"awakeSleepSeconds"`
		SpO2       *float64    `json:"averageSpO2Value"`
		Breathing  *float64    `json:"averageRespirationValue"`
		ScoreItems map[string]struct {
			Value *float64 `json:"value"`
		} `json:"sleepScores"`
		Naps []struct {
			StartGMT stamp    `json:"napStartTimestampGMT"`
			EndGMT   stamp    `json:"napEndTimestampGMT"`
			Offset   *int     `json:"napEndTimeOffset"`
			Asleep   *float64 `json:"napTimeSec"`
		} `json:"dailyNapDTOS"`
		Need json.RawMessage `json:"sleepNeed"`
	}
	if err := decode(body, &a); err != nil {
		return err
	}
	if (!a.StartGMT.IsZero() || len(a.Naps) > 0) && a.Day == "" {
		return errors.New("no calendar date")
	}
	id := "sleep:" + string(a.Day)
	if end := a.EndGMT.Time; !a.StartGMT.IsZero() && end.After(a.StartGMT.Time) {
		local := offset(a.EndLocal, a.EndGMT)
		p.session(id, ingest.Sleep, "", a.StartGMT.Time, end, local, details{Totals: totals{
			Asleep: a.Asleep, Deep: a.Deep, Light: a.Light, REM: a.REM, Awake: a.Awake}})
		// At the end of the sleep, because it belongs to that day.
		p.add(id, "sleep_score", "points", positive(a.ScoreItems["overall"].Value), end, end, local)
		p.add(id, "oxygen_saturation", "%", positive(a.SpO2), end, end, local)
		p.add(id, "respiratory_rate", "breaths/min", positive(a.Breathing), end, end, local)
		var need struct {
			Actual maybe `json:"actual"`
		}
		_ = json.Unmarshal(a.Need, &need) // stays empty if it has another form
		// Garmin does not document the unit. Real answers have minutes, so what cannot be
		// minutes of sleep is left out.
		if v := positive(need.Actual.v); v != nil && *v >= 120 && *v <= 960 {
			p.add(id, "sleep_need", "min", v, end, end, local)
		} else if v != nil {
			p.unknown["sleep need out of range"]++
		}
	}
	for _, n := range a.Naps {
		if n.StartGMT.IsZero() || !n.EndGMT.After(n.StartGMT.Time) {
			p.unknown["nap without times"]++
			continue
		}
		p.session("nap:"+strconv.FormatInt(n.StartGMT.Unix(), 10), ingest.Sleep, "nap",
			n.StartGMT.Time, n.EndGMT.Time, n.Offset, details{Totals: totals{Asleep: n.Asleep}})
	}
	return nil
}

func (p *parser) hrv(body []byte) error {
	var a struct {
		Summary struct {
			Day     calendarDay `json:"calendarDate"`
			Average *float64    `json:"lastNightAvg"`
			Week    maybe       `json:"weeklyAvg"`
			Range   struct {
				Low  maybe `json:"balancedLow"`
				High maybe `json:"balancedUpper"`
			} `json:"baseline"`
		} `json:"hrvSummary"`
		EndGMT   stamp `json:"sleepEndTimestampGMT"`
		EndLocal stamp `json:"sleepEndTimestampLocal"`
		Readings []struct {
			Value *float64 `json:"hrvValue"`
			GMT   stamp    `json:"readingTimeGMT"`
			Local stamp    `json:"readingTimeLocal"`
		} `json:"hrvReadings"`
	}
	if err := decode(body, &a); err != nil {
		return err
	}
	if len(a.Readings) == 0 && a.Summary.Average == nil {
		return nil
	}
	if a.Summary.Day == "" {
		return errors.New("no calendar date")
	}
	id := "hrv:" + string(a.Summary.Day)
	for _, r := range a.Readings {
		if !r.GMT.IsZero() {
			p.add(id, "hrv_rmssd", "ms", positive(r.Value), r.GMT.Time, r.GMT.Time, offset(r.Local, r.GMT))
		}
	}
	// Only as a replacement. Next to the readings it would count twice.
	if len(p.readings) == 0 && !a.EndGMT.IsZero() {
		p.add(id, "hrv_rmssd", "ms", positive(a.Summary.Average), a.EndGMT.Time, a.EndGMT.Time, offset(a.EndLocal, a.EndGMT))
	}
	// They are about the day as a whole.
	p.daily("hrv", "hrv_week", "ms", positive(a.Summary.Week.v), a.Summary.Day)
	if low, high := positive(a.Summary.Range.Low.v), positive(a.Summary.Range.High.v); low != nil && high != nil && *low < *high {
		p.daily("hrv", "hrv_range_low", "ms", low, a.Summary.Day)
		p.daily("hrv", "hrv_range_high", "ms", high, a.Summary.Day)
	}
	return nil
}

func (p *parser) weight(body []byte) error {
	var a struct {
		Days []struct {
			Day calendarDay `json:"summaryDate"`
			All []struct {
				Local  stamp    `json:"date"`
				GMT    stamp    `json:"timestampGMT"`
				Weight *float64 `json:"weight"`
				Fat    *float64 `json:"bodyFat"`
				Water  *float64 `json:"bodyWater"`
				Bone   *float64 `json:"boneMass"`
				Muscle *float64 `json:"muscleMass"`
				BMI    maybe    `json:"bmi"`
			} `json:"allWeightMetrics"`
		} `json:"dailyWeightSummaries"`
	}
	if err := decode(body, &a); err != nil {
		return err
	}
	for _, d := range a.Days {
		for _, w := range d.All {
			if d.Day == "" || w.GMT.IsZero() {
				p.unknown["weight without a time"]++
				continue
			}
			// One record per day, so that a value deleted in Garmin Connect goes away here
			// too, as long as the day has another one.
			id, at, local := "weight:"+string(d.Day), w.GMT.Time, offset(w.Local, w.GMT)
			for _, v := range []struct {
				metric string
				value  *float64
			}{{"weight", w.Weight}, {"bone_mass", w.Bone}, {"muscle_mass", w.Muscle}} {
				p.add(id, v.metric, massUnit(v.value), positive(v.value), at, at, local)
			}
			p.add(id, "body_fat", "%", positive(w.Fat), at, at, local)
			p.add(id, "body_water", "%", positive(w.Water), at, at, local)
			p.add(id, "bmi", "kg/m2", positive(w.BMI.v), at, at, local)
		}
	}
	return nil
}

// vo2Max reads a list with one entry per day that has a value. Garmin estimates it per sport,
// and "generic" is the one of running and walking. They are never mixed, because the same
// person gets different values.
func (p *parser) vo2Max(body []byte) error {
	var days []map[string]json.RawMessage
	if json.Unmarshal(body, &days) != nil {
		// One object for one day is how other interfaces of Garmin answer.
		var one map[string]json.RawMessage
		if err := decode(body, &one); err != nil {
			return err
		}
		days = append(days, one)
	}
	for _, d := range days {
		for _, sport := range []struct{ key, metric string }{{"generic", "vo2_max"}, {"cycling", "vo2_max_cycling"}, {"rowing", "vo2_max_rowing"}} {
			var v *struct {
				Day     calendarDay `json:"calendarDate"`
				Precise *float64    `json:"vo2MaxPreciseValue"`
				Rounded *float64    `json:"vo2MaxValue"`
			}
			if raw, ok := d[sport.key]; !ok || string(raw) == "null" {
				continue
			} else if json.Unmarshal(raw, &v) != nil {
				p.unknown["vo2 max of "+sport.key]++
				continue
			}
			value := positive(v.Precise)
			if value == nil {
				value = positive(v.Rounded)
			}
			switch {
			case value == nil:
			case v.Day == "":
				p.unknown["vo2 max without a day"]++
			case *value > 120: // more than any person was ever measured with
				p.unknown["vo2 max out of range"]++
			default:
				p.daily(kindVO2Max, sport.metric, "mL/kg/min", value, v.Day)
			}
		}
		if len(d) > 0 && d["generic"] == nil && d["cycling"] == nil && d["rowing"] == nil {
			p.unknown["vo2 max of another form"]++
		}
	}
	return nil
}

// fitnessAge reads one value, the last one before the day that was asked for. Garmin's
// description says that it is a list, but real answers are not.
func (p *parser) fitnessAge(body []byte) error {
	type age struct {
		Age     *float64 `json:"fitnessAge"`
		Updated stamp    `json:"lastUpdated"`
	}
	var list []age
	if json.Unmarshal(body, &list) != nil {
		var one age
		if err := decode(body, &one); err != nil {
			return err
		}
		list = append(list, one)
	}
	for _, a := range list {
		switch v := positive(a.Age); {
		case v == nil: // too little data, Garmin says why in invalidReason
		case a.Updated.IsZero():
			p.unknown["fitness age without a day"]++
		case *v > 120:
			p.unknown["fitness age out of range"]++
		default:
			p.daily(kindFitnessAge, "fitness_age", "years", v, calendarDay(a.Updated.Format(time.DateOnly)))
		}
	}
	return nil
}

func (p *parser) hydration(body []byte) error {
	var days []struct {
		Day   calendarDay `json:"calendarDate"`
		Drunk *float64    `json:"valueInML"`
	}
	if err := decode(body, &days); err != nil {
		return err
	}
	for _, d := range days {
		// Zero is what somebody has who does not write it down.
		if v := positive(d.Drunk); v != nil && d.Day == "" {
			p.unknown["drinks without a day"]++
		} else {
			p.daily(kindHydration, "hydration", "mL", v, d.Day)
		}
	}
	return nil
}

// daily adds a value that belongs to a date and to no time. Noon without an offset is on that
// date in every time zone of the person.
func (p *parser) daily(kind, metric, unit string, value *float64, day calendarDay) {
	at, err := time.Parse(time.DateOnly, string(day))
	if err != nil {
		return
	}
	at = at.Add(12 * time.Hour)
	p.add(kind+":"+string(day), metric, unit, value, at, at, new(int))
}

// maybe is a number that must not cost the whole answer if it has another form.
type maybe struct{ v *float64 }

func (m *maybe) UnmarshalJSON(b []byte) error {
	if json.Unmarshal(b, &m.v) != nil {
		m.v = nil
	}
	return nil
}

// massUnit tells grams from kilograms. Garmin documents kilograms, but uses whole numbers for
// bones and muscles and is known to send grams. No part of a body has 500 kg, and none that
// Garmin reports has less than 500 g.
func massUnit(v *float64) string {
	if v != nil && *v >= 500 {
		return "g"
	}
	return "kg"
}

type listed struct {
	ID         int64 `json:"activityId"`
	StartGMT   stamp `json:"startTimeGMT"`
	StartLocal stamp `json:"startTimeLocal"`
	EndGMT     stamp `json:"endTimeGMT"`
	Type       struct {
		Key string `json:"typeKey"`
	} `json:"activityType"`
	Elapsed  float64  `json:"elapsedDuration"`
	Duration float64  `json:"duration"`
	Distance *float64 `json:"distance"`
	Energy   *float64 `json:"calories"`
	AvgHR    *float64 `json:"averageHR"`
	MaxHR    *float64 `json:"maxHR"`
	Climbed  *float64 `json:"elevationGain"`
}

func (p *parser) activity(body []byte) error {
	var a listed
	d := json.NewDecoder(bytes.NewReader(body))
	if err := d.Decode(&a); err != nil {
		return jsonError(err)
	}
	file := body[d.InputOffset():]
	if a.ID <= 0 || a.StartGMT.IsZero() {
		return errors.New("activity without id or start")
	}
	start, end := a.StartGMT.Time, a.EndGMT.Time
	if end.Before(start) {
		end = start.Add(time.Duration(max(a.Elapsed, a.Duration, 0) * float64(time.Second)))
	}
	info := details{Totals: totals{Distance: a.Distance, Energy: a.Energy,
		AvgHR: positive(a.AvgHR), MaxHR: positive(a.MaxHR), Climbed: a.Climbed}}
	if len(file) > 0 {
		var err error
		if info.Curve, err = curve(file, start); err != nil {
			// The summary is still good. The file stays in the original for a better parser.
			p.unknown["activity file: "+err.Error()]++
		}
	}
	p.session("activity:"+strconv.FormatInt(a.ID, 10), ingest.Workout, a.Type.Key, start, end, offset(a.StartLocal, a.StartGMT), info)
	return nil
}

// details is the content of session.details, see docs/data-model.md.
type details struct {
	Totals totals  `json:"totals"`
	Curve  []point `json:"curve,omitempty"`
}

type totals struct {
	Distance *float64 `json:"distance_m,omitempty"`
	Energy   *float64 `json:"energy_kcal,omitempty"`
	AvgHR    *float64 `json:"avg_hr,omitempty"`
	MaxHR    *float64 `json:"max_hr,omitempty"`
	Climbed  *float64 `json:"elevation_gain_m,omitempty"`
	Asleep   *float64 `json:"asleep_s,omitempty"`
	Deep     *float64 `json:"deep_s,omitempty"`
	Light    *float64 `json:"light_s,omitempty"`
	REM      *float64 `json:"rem_s,omitempty"`
	Awake    *float64 `json:"awake_s,omitempty"`
}

func (p *parser) session(id, kind, activity string, start, end time.Time, local *int, d details) {
	b, err := json.Marshal(d)
	if err != nil {
		p.unknown["session details"]++ // only a number that is not finite, which JSON cannot hold
	}
	p.sessions = append(p.sessions, ingest.Session{Record: p.record(id), Kind: kind, Activity: activity,
		Start: start, End: end, OffsetMinutes: local, Details: b})
}

func decode(body []byte, v any) error {
	if err := json.Unmarshal(body, v); err != nil {
		return jsonError(err)
	}
	return nil
}

// jsonError names the place. The message of the error can quote the value.
func jsonError(err error) error {
	if e, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
		return fmt.Errorf("unexpected type at byte %d", e.Offset)
	}
	if e, ok := errors.AsType[*json.SyntaxError](err); ok {
		return fmt.Errorf("not JSON at byte %d", e.Offset)
	}
	return errors.New("not JSON")
}

func positive(v *float64) *float64 {
	if v == nil || *v <= 0 {
		return nil
	}
	return v
}

// offset compares the two ways Garmin writes one moment.
func offset(local, gmt stamp) *int {
	if local.IsZero() || gmt.IsZero() {
		return nil
	}
	d := local.Sub(gmt.Time)
	if d%time.Minute != 0 || d.Abs() > 18*time.Hour {
		return nil
	}
	return new(int(d / time.Minute))
}

// stamp reads every way in which Garmin writes a time: milliseconds, text with or without a
// zone, or an object with a "date". Text without a zone is taken as UTC. What it cannot read
// stays zero, because one odd time must not cost the whole answer.
type stamp struct{ time.Time }

func (s *stamp) UnmarshalJSON(b []byte) error {
	s.Time = time.Time{}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	if m, ok := v.(map[string]any); ok {
		v = m["date"]
	}
	switch v := v.(type) {
	case float64:
		if v > 0 && v < 1e14 {
			s.Time = time.UnixMilli(int64(v)).UTC()
		}
	case string:
		for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", time.DateTime, "2006-01-02T15:04:05Z0700"} {
			if t, err := time.Parse(layout, v); err == nil {
				s.Time = t.UTC()
				return nil
			}
		}
		if ms, err := strconv.ParseInt(v, 10, 64); err == nil && ms > 0 && ms < 1e14 {
			s.Time = time.UnixMilli(ms).UTC()
		}
	}
	return nil
}

// calendarDay is a date like 2026-01-31, or empty. Garmin writes it as text or as an object.
type calendarDay string

func (d *calendarDay) UnmarshalJSON(b []byte) error {
	*d = ""
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	if m, ok := v.(map[string]any); ok {
		if v, ok = m["localDate"]; !ok {
			v = m["date"]
		}
	}
	s, _ := v.(string)
	s, _, _ = strings.Cut(s, "T")
	if _, err := time.Parse(time.DateOnly, s); err == nil {
		*d = calendarDay(s)
	}
	return nil
}
