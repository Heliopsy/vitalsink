package garminfile

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Parser reads the messages that Read makes.
//
// Version 2 reads the stages of each night, the Body Battery, race times, recovery and heat.
var Parser = ingest.Parser{Version: "2", Parse: parse,
	Reread: ingest.Reread{Versions: []string{"1"}, Kinds: []string{sleep, keep.Kind, monitoring, readiness}}}

// It is not the source of the live connection, so that nothing is added up.
var source = ingest.Source{Provider: "garmin_export"}

type parser struct{ ingest.Batch }

func parse(m ingest.Message) (ingest.Batch, error) {
	p := parser{ingest.Batch{Unknown: map[string]int{}}}
	var err error
	switch m.Kind {
	case keep.Kind:
		err = p.kept(m.Body)
	case left:
		p.Unknown, err = leftOut(m.Body)
	case monitoring, hrv:
		err = p.recording(m.Body)
	case days:
		err = each(&p, "UDSFile", m.Body, p.day)
	case sleep:
		err = each(&p, "sleepData", m.Body, p.night)
	case readiness:
		err = p.readiness(m.Body)
	case load:
		err = p.latest(m.Body, "dailyTrainingLoadAcute", "training_load")
	case endurance:
		err = p.latest(m.Body, "overallScore", "endurance_score")
	default:
		err = errors.New("unknown kind of message")
	}
	if err != nil {
		return ingest.Batch{}, err
	}
	return p.Batch, nil
}

// each decodes a list. An element of another form costs only itself.
func each[T any](p *parser, what string, body []byte, do func(T)) error {
	var all []json.RawMessage
	if json.Unmarshal(body, &all) != nil {
		return errors.New("not a list")
	}
	for _, raw := range all {
		var v T
		if json.Unmarshal(raw, &v) != nil {
			p.Unknown[what+" (not as expected)"]++
			continue
		}
		do(v)
	}
	return nil
}

// stamp is a time such as "2026-03-08T22:00:00.0", without a zone. The name of its field says
// whether it is in UTC.
type stamp struct{ time.Time }

func (s *stamp) UnmarshalJSON(b []byte) error {
	var text string
	if json.Unmarshal(b, &text) != nil {
		return nil //nolint:nilerr // like a missing time
	}
	s.Time, _ = time.Parse("2006-01-02T15:04:05", text)
	return nil
}

func isDay(s string) bool { _, err := time.Parse(time.DateOnly, s); return err == nil }

func (p *parser) add(id string, version time.Time, metric, unit string, v *float64, start, end time.Time, offset *int) {
	if v == nil {
		return
	}
	p.Readings = append(p.Readings, ingest.Reading{Record: ingest.Record{Source: source, ID: id, Version: version},
		Metric: metric, Unit: unit, Value: *v, Start: start, End: end, OffsetMinutes: offset})
}

// positive is for figures where zero means that there was no measurement.
func positive(v *float64) *float64 {
	if v == nil || *v <= 0 {
		return nil
	}
	return v
}

type day struct {
	Day        string   `json:"calendarDate"`
	StartGMT   stamp    `json:"wellnessStartTimeGmt"`
	StartLocal stamp    `json:"wellnessStartTimeLocal"`
	EndGMT     stamp    `json:"wellnessEndTimeGmt"`
	HasData    *bool    `json:"includesWellnessData"`
	Steps      *float64 `json:"totalSteps"`
	Distance   *float64 `json:"totalDistanceMeters"`
	Active     *float64 `json:"activeKilocalories"`
	Resting    *float64 `json:"bmrKilocalories"`
	Total      *float64 `json:"totalKilocalories"`
	Moderate   *float64 `json:"moderateIntensityMinutes"`
	Vigorous   *float64 `json:"vigorousIntensityMinutes"`
	// "restingHeartRate" is smoothed over several days. The live connection gives this one.
	Pulse *float64 `json:"currentDayRestingHeartRate"`
	Goal  *float64 `json:"dailyStepGoal"`
}

// day reads the totals of a day, as the live connection does. The end is the version: a later
// file has more of a day that was not over yet, whichever file comes first.
func (p *parser) day(d day) {
	if d.StartGMT.IsZero() || d.HasData != nil && !*d.HasData {
		return // the watch was not worn, and zeros would look like a lazy day
	}
	start, end := d.StartGMT.Time, d.EndGMT.Time
	if !isDay(d.Day) || end.Before(start) {
		p.Unknown["UDSFile (day not clear)"]++
		return
	}
	offset := offsetOf(d.StartLocal.Time, start)
	for _, v := range []struct {
		metric, unit string
		value        *float64
	}{
		{"steps", "count", d.Steps}, {"distance", "m", d.Distance},
		{"active_energy", "kcal", d.Active}, {"resting_energy", "kcal", d.Resting}, {"total_energy", "kcal", d.Total},
		{"moderate_activity", "min", d.Moderate}, {"vigorous_activity", "min", d.Vigorous}, {"step_goal", "count", positive(d.Goal)},
	} {
		p.add("day:"+d.Day, end, v.metric, v.unit, v.value, start, end, offset)
	}
	p.add("day:"+d.Day, end, "resting_heart_rate", "bpm", positive(d.Pulse), start, start, offset)
}

type totals struct {
	Asleep *float64 `json:"asleep_s,omitempty"`
	Awake  *float64 `json:"awake_s,omitempty"`
	Deep   *float64 `json:"deep_s,omitempty"`
	Light  *float64 `json:"light_s,omitempty"`
	REM    *float64 `json:"rem_s,omitempty"`
}

type nap struct {
	Start  stamp    `json:"napStartTimestampGMT"`
	End    stamp    `json:"napEndTimestampGMT"`
	Asleep *float64 `json:"napTimeSec"`
}

type night struct {
	Day    string   `json:"calendarDate"`
	Start  stamp    `json:"sleepStartTimestampGMT"`
	End    stamp    `json:"sleepEndTimestampGMT"`
	Deep   *float64 `json:"deepSleepSeconds"`
	Light  *float64 `json:"lightSleepSeconds"`
	REM    *float64 `json:"remSleepSeconds"`
	Awake  *float64 `json:"awakeSleepSeconds"`
	Scores struct {
		Overall *float64 `json:"overallScore"`
	} `json:"sleepScores"`
	Naps []nap `json:"napList"`
}

// night reads how long somebody slept. When each stage was is only in the recordings, see stages.
func (p *parser) night(n night) {
	if isDay(n.Day) && n.End.After(n.Start.Time) && !n.Start.IsZero() {
		t := totals{Awake: n.Awake, Deep: n.Deep, Light: n.Light, REM: n.REM}
		var sum float64
		for _, v := range []*float64{n.Deep, n.Light, n.REM} {
			if v != nil {
				sum += *v
			}
		}
		t.Asleep = positive(&sum)
		id := nightID(n.End.Time)
		// Version 1 named a night by its day.
		p.Deletions = append(p.Deletions, ingest.Deletion{Provider: source.Provider, RecordID: "sleep:" + n.Day})
		p.sleep(id, "", n.Start.Time, n.End.Time, t)
		p.add(id, n.End.Time, "sleep_score", "points", positive(n.Scores.Overall), n.End.Time, n.End.Time, nil)
	}
	for _, s := range n.Naps {
		if s.Start.IsZero() || !s.End.After(s.Start.Time) {
			p.Unknown["sleepData (nap without times)"]++
			continue
		}
		p.sleep("nap:"+s.Start.Format(time.RFC3339), "nap", s.Start.Time, s.End.Time, totals{Asleep: s.Asleep})
	}
}

func (p *parser) sleep(id, activity string, start, end time.Time, t totals) {
	details, err := json.Marshal(map[string]totals{"totals": t})
	if err != nil {
		return
	}
	p.Sessions = append(p.Sessions, ingest.Session{Record: ingest.Record{Source: source, ID: id, Version: end},
		Kind: ingest.Sleep, Activity: activity, Start: start, End: end, Details: details})
}

// daily adds a value that belongs to a date and to no time. Noon without an offset is on that
// date in every time zone of the person.
func (p *parser) daily(metric, unit string, date, version time.Time, v *float64) {
	at := date.Add(12 * time.Hour)
	p.add(metric+":"+date.Format(time.DateOnly), version, metric, unit, v, at, at, new(int))
}

// readiness reads the value after waking up. It changes during the day, and only this one can
// be compared with other days.
func (p *parser) readiness(body []byte) error {
	return each(p, "TrainingReadinessDTO", body, func(r struct {
		Day   string   `json:"calendarDate"`
		At    stamp    `json:"timestamp"`
		Why   string   `json:"inputContext"`
		Score *float64 `json:"score"`
		Rest  *float64 `json:"recoveryTime"` // in minutes
	}) {
		date, err := time.Parse(time.DateOnly, r.Day)
		switch {
		case err != nil || r.At.IsZero():
			p.Unknown["TrainingReadinessDTO (day not clear)"]++
		case r.Why != "AFTER_WAKEUP_RESET":
			p.Unknown["TrainingReadinessDTO (later on the day)"]++
		default:
			p.daily("readiness_score", "points", date, r.At.Time, positive(r.Score))
			p.daily("recovery_time", "min", date, r.At.Time, r.Rest) // zero means ready
		}
	})
}

// dated has a day and a time in milliseconds, the day as midnight in UTC.
type dated struct {
	Day int64 `json:"calendarDate"`
	At  int64 `json:"timestamp"`
}

// latest reads the last value of each day. The time is the version, so this also works over several messages.
func (p *parser) latest(body []byte, field, metric string) error {
	return each(p, field, body, func(raw json.RawMessage) {
		var d dated
		values := map[string]json.RawMessage{}
		var v *float64
		if json.Unmarshal(raw, &d) != nil || json.Unmarshal(raw, &values) != nil || values[field] != nil && json.Unmarshal(values[field], &v) != nil {
			p.Unknown[field+" (not as expected)"]++
			return
		}
		date := time.UnixMilli(d.Day).UTC()
		if d.Day <= 0 || d.At <= 0 || !date.Equal(date.Truncate(24*time.Hour)) {
			p.Unknown[field+" (day not clear)"]++
			return
		}
		if v != nil && *v >= 0 { // no load at all is a real value
			p.daily(metric, "points", date, time.UnixMilli(d.At).UTC(), v)
		}
	})
}
