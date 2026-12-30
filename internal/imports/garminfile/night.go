package garminfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"time"

	"github.com/muktihari/fit/decoder"
	"github.com/muktihari/fit/profile/basetype"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"
	"github.com/muktihari/fit/profile/untyped/fieldnum"
	"github.com/muktihari/fit/profile/untyped/mesgnum"
	"github.com/muktihari/fit/proto"

	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// kept reads what an earlier version could only store. The messages stay as they were, so
// that the originals of older imports have it as well.
func (p *parser) kept(body []byte) error {
	b, err := keep.ParseWith(body, func(f keep.Piece) bool {
		if f.Damaged || f.Part > 0 {
			return false
		}
		switch {
		case f.Label == "RunRacePredictions":
			return p.races([]byte(f.Text)) == nil
		case f.Label == "MetricsHeatAltitudeAcclimation":
			return p.heat([]byte(f.Text)) == nil
		case len(f.Data) > 0 && fileType(f.Data) == nightly:
			return p.stages(f.Data) == nil
		}
		return false
	})
	for name, n := range b.Unknown {
		p.Unknown[name] += n
	}
	return err
}

// Garmin describes the messages of a night, but not that the time of a stage is its end.
// Only then do the sums agree with those that Garmin shows.
var stageNames = map[typedef.SleepLevel]string{
	typedef.SleepLevelUnmeasurable: ingest.UnknownStage,
	typedef.SleepLevelAwake:        ingest.Awake,
	typedef.SleepLevelLight:        ingest.Light,
	typedef.SleepLevelDeep:         ingest.Deep,
	typedef.SleepLevelRem:          ingest.REM,
}

// nightID names a night by its end, because a day can have two. The list and the recording of
// the same night agree on it, so both become one.
func nightID(end time.Time) string { return "night:" + end.UTC().Format(time.RFC3339) }

// stages reads when each stage of a night was.
func (p *parser) stages(body []byte) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("not readable")
		}
	}()
	fit, err := decoder.New(bytes.NewReader(body)).Decode()
	if err != nil {
		return errors.New("not readable")
	}
	var start, end, local time.Time
	var levels []*mesgdef.SleepLevel
	var score *float64
	for i := range fit.Messages {
		m := &fit.Messages[i]
		switch m.Num {
		case mesgnum.Event:
			e := mesgdef.NewEvent(m)
			if e.EventType == typedef.EventTypeStart {
				start = e.Timestamp
				continue
			}
			end, local = e.Timestamp, time.Time{}
			// The data of these events is the local time.
			if v := m.FieldValueByNum(fieldnum.EventData).Uint32(); v != basetype.Uint32Invalid {
				local = fitTime(v)
			}
		case mesgnum.SleepLevel:
			levels = append(levels, mesgdef.NewSleepLevel(m))
		case mesgnum.SleepAssessment:
			if v := mesgdef.NewSleepAssessment(m).OverallSleepScore; v != basetype.Uint8Invalid {
				score = new(float64(v))
			}
		}
	}
	offset := offsetOf(local, end)
	if start.Year() < 2000 || !end.After(start) || end.Sub(start) > 24*time.Hour || offset == nil || len(levels) == 0 {
		return errors.New("no night") // naps have another form, and the list has them
	}
	s := ingest.Session{Kind: ingest.Sleep, Start: start, End: end, OffsetMinutes: offset}
	from := start
	for _, l := range levels {
		name, ok := stageNames[l.SleepLevel]
		if !ok || !l.Timestamp.After(from) || l.Timestamp.After(end) {
			return errors.New("not as expected")
		}
		s.Stages = append(s.Stages, ingest.Stage{Name: name, Start: from, End: l.Timestamp})
		from = l.Timestamp
	}
	id := nightID(end)
	s.Record = ingest.Record{Source: source, ID: id, Version: end}
	p.Sessions = append(p.Sessions, s)
	p.add(id, end, "sleep_score", "points", positive(score), end, end, nil)
	return nil
}

// races reads the times that the watch thinks possible, in seconds. The last of a day counts.
func (p *parser) races(body []byte) error {
	return each(p, "RunRacePredictions", body, func(r struct {
		stamped
		Five     *float64 `json:"raceTime5K"`
		Ten      *float64 `json:"raceTime10K"`
		Half     *float64 `json:"raceTimeHalf"`
		Marathon *float64 `json:"raceTimeMarathon"`
	}) {
		date, ok := r.date()
		if !ok {
			p.Unknown["RunRacePredictions (day not clear)"]++
			return
		}
		p.daily("race_time_5k", "s", date, r.At.Time, positive(r.Five))
		p.daily("race_time_10k", "s", date, r.At.Time, positive(r.Ten))
		p.daily("race_time_half_marathon", "s", date, r.At.Time, positive(r.Half))
		p.daily("race_time_marathon", "s", date, r.At.Time, positive(r.Marathon))
	})
}

func (p *parser) heat(body []byte) error {
	return each(p, "MetricsHeatAltitudeAcclimation", body, func(r struct {
		stamped
		Heat *float64 `json:"heatAcclimationPercentage"`
	}) {
		date, ok := r.date()
		if !ok {
			p.Unknown["MetricsHeatAltitudeAcclimation (day not clear)"]++
			return
		}
		p.daily("heat_acclimation", "%", date, r.At.Time, r.Heat) // zero is a real value
	})
}

// stamped has a day and the time when the watch calculated it, both as text.
type stamped struct {
	Day json.RawMessage `json:"calendarDate"`
	At  stamp           `json:"timestamp"`
}

func (s stamped) date() (time.Time, bool) {
	var day string
	if json.Unmarshal(s.Day, &day) != nil || s.At.IsZero() {
		return time.Time{}, false
	}
	date, err := time.Parse(time.DateOnly, day)
	return date, err == nil
}

// bodyBattery is in the messages about stress, in a field that Garmin does not describe.
// Its highest and lowest values are those that Garmin shows for the day.
const bodyBatteryField = 3

func bodyBattery(m *proto.Message) (float64, bool) {
	v := m.FieldValueByNum(bodyBatteryField).Int8()
	return float64(v), v >= 0 && v <= 100 // the largest number, 127, means nothing
}
