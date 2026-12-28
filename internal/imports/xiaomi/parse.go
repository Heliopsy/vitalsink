package xiaomi

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Parser reads the messages that Read makes.
var Parser = ingest.Parser{Version: "1", Parse: parse}

type parser struct{ ingest.Batch }

func parse(m ingest.Message) (ingest.Batch, error) {
	p := parser{ingest.Batch{Unknown: map[string]int{}}}
	bad := errors.New("not the expected JSON") // the real error can quote a value
	switch m.Kind {
	case keep.Kind:
		return keep.Parse(m.Body)
	case left:
		if json.Unmarshal(m.Body, &p.Unknown) != nil {
			return p.Batch, bad
		}
		return p.Batch, nil
	}
	var rows []row
	if json.Unmarshal(m.Body, &rows) != nil {
		return p.Batch, bad
	}
	for _, r := range rows {
		name := label(r.Key)
		var read func(*parser, row, value)
		switch m.Kind {
		case readings:
			read = meanings(r.Key)
		case workouts:
			read = workout
		case reports:
			name += " of a day (from the values that are read)"
			if r.Tag == "daily_report" && r.Key == "sleep" {
				read = score
			}
		default:
			return p.Batch, errors.New("unknown kind of message")
		}
		var v value
		switch {
		case read == nil:
			p.Unknown[name]++
		case json.Unmarshal(r.Value, &v) != nil:
			p.Unknown[name+" (value not clear)"]++
		case r.Time < firstTime || r.Time > lastTime:
			p.Unknown[name+" (time not clear)"]++ // a band whose clock was never set
		default:
			read(&p, r, v)
		}
	}
	return p.Batch, nil
}

const (
	firstTime = 1388534400 // 2014, before the first band
	lastTime  = 4102444800 // 2100. The core rejects the future.
)

// value has the fields of all keys. A key uses only some of them.
type value struct {
	BPM      float64 `json:"bpm"`
	SpO2     float64 `json:"spo2"`
	Stress   float64 `json:"stress"`
	Steps    float64 `json:"steps"`
	Distance float64 `json:"distance"`
	Weight   float64 `json:"weight"`
	Fat      float64 `json:"body_fat_rate"`
	Score    float64 `json:"sleep_score"`
	DateTime int64   `json:"date_time"`
	Start    int64   `json:"start_time"`
	End      int64   `json:"end_time"`
	Calories float64 `json:"calories"`
	AvgHR    float64 `json:"avg_hrm"`
	MaxHR    float64 `json:"max_hrm"`
	Climb    float64 `json:"rise_height"`
	zoned
	night          // most files have one night per row
	Nights []night `json:"segment_details"`
}

type zoned struct {
	Quarters *int `json:"timezone"` // of an hour
}

type night struct {
	Bed   int64 `json:"bedtime"`
	Wake  int64 `json:"wake_up_time"`
	Items []struct {
		Start int64 `json:"start_time"`
		End   int64 `json:"end_time"`
		State int   `json:"state"`
	} `json:"items"`
}

func (z zoned) offset() *int {
	if z.Quarters == nil || *z.Quarters < -56 || *z.Quarters > 56 {
		return nil
	}
	return new(*z.Quarters * 15)
}

// meanings returns how to read a key of the table with readings, if that is confirmed.
func meanings(key string) func(*parser, row, value) {
	switch key {
	case "heart_rate", "single_heart_rate":
		return func(p *parser, r row, v value) { p.moment(r, "heart_rate", "bpm", v.BPM) }
	case "spo2", "single_spo2":
		return func(p *parser, r row, v value) { p.moment(r, "oxygen_saturation", "%", v.SpO2) }
	case "stress", "single_stress":
		return func(p *parser, r row, v value) { p.moment(r, "stress", "points", v.Stress) }
	case "weight":
		return func(p *parser, r row, v value) {
			p.moment(r, "weight", "kg", v.Weight)
			p.moment(r, "body_fat", "%", v.Fat)
		}
	case "resting_heart_rate":
		return func(p *parser, r row, v value) { p.day(r, "resting_heart_rate", "bpm", v.DateTime, v.BPM) }
	case "steps":
		return steps
	case "sleep":
		return sleep
	}
	return nil
}

func at(seconds int64) time.Time { return time.Unix(seconds, 0).UTC() }

// record has no number of the data source in its id: one device can have two, and then the
// same minute would count twice.
func (r row) record(name string) ingest.Record {
	version := at(r.Updated)
	if r.Updated < firstTime || r.Updated > lastTime {
		version = at(r.Time)
	}
	return ingest.Record{Source: ingest.Source{Provider: "mi_fitness", Device: strings.ToValidUTF8(r.Model[:min(len(r.Model), 200)], ""), App: "Mi Fitness"},
		ID: fmt.Sprintf("%s/%d", name, r.Time), Version: version}
}

// moment adds a value. Zero stands for nothing measured.
func (p *parser) moment(r row, metric, unit string, v float64) {
	if v > 0 {
		p.Readings = append(p.Readings, ingest.Reading{Record: r.record(metric), Metric: metric, Unit: unit, Value: v, Start: at(r.Time), End: at(r.Time)})
	}
}

// steps are those of one minute. Around a workout there can be two rows for a minute, one
// for a part of it. The larger one gets a later version, by less than a second.
func steps(p *parser, r row, v value) {
	for _, m := range []struct {
		metric, unit string
		value        float64
	}{{"steps", "count", v.Steps}, {"distance", "m", v.Distance}} {
		if m.value > 0 {
			rec := r.record(m.metric)
			rec.Version = rec.Version.Add(time.Duration(min(m.value*10, 999_999)) * time.Microsecond)
			p.Readings = append(p.Readings, ingest.Reading{Record: rec, Metric: m.metric, Unit: m.unit, Value: m.value, Start: at(r.Time), End: at(r.Time + 60)})
		}
	}
}

// day adds a value of a calendar day, which the files write as midnight in UTC.
func (p *parser) day(r row, metric, unit string, day int64, v float64) {
	if v <= 0 {
		return
	}
	if day%86400 != 0 || day < firstTime {
		p.Unknown[metric+" (day not clear)"]++
		return
	}
	r.Time = day
	p.Readings = append(p.Readings, ingest.Reading{Record: r.record(metric), Metric: metric, Unit: unit, Value: v, Start: at(day), End: at(day), OffsetMinutes: new(int)})
}

func score(p *parser, r row, v value) { p.day(r, "sleep_score", "points", r.Time, v.Score) }

var stages = map[int]string{2: ingest.Deep, 3: ingest.Light, 4: ingest.REM, 5: ingest.Awake}

func sleep(p *parser, r row, v value) {
	nights := v.Nights
	if len(nights) == 0 {
		nights = []night{v.night}
	}
	for i, n := range nights {
		if n.Bed < firstTime || n.Wake <= n.Bed {
			p.Unknown["sleep (time not clear)"]++
			continue
		}
		rec := r.record("sleep")
		if i > 0 {
			rec.ID += "/" + strconv.Itoa(i)
		}
		s := ingest.Session{Record: rec, Kind: ingest.Sleep, Start: at(n.Bed), End: at(n.Wake), OffsetMinutes: v.offset()}
		for _, item := range n.Items {
			name := stages[item.State]
			if name == "" {
				name = ingest.UnknownStage
				p.Unknown["sleep stage that is not known"]++
			}
			s.Stages = append(s.Stages, ingest.Stage{Name: name, Start: at(item.Start), End: at(item.End)})
		}
		p.Sessions = append(p.Sessions, s)
	}
}

// activities has the names that Health Connect uses, for the most common sports. Others
// keep the name of Xiaomi.
var activities = map[string]string{
	"outdoor_running": "running", "indoor_running": "running_treadmill",
	"outdoor_walking": "walking", "indoor_walking": "walking",
	"outdoor_riding": "biking", "indoor_riding": "biking_stationary",
	"pool_swimming": "swimming_pool", "open_swimming": "swimming_open_water",
	"outdoor_hiking": "hiking", "elliptical_trainer": "elliptical", "rope_skipping": "jump_rope",
	"high_interval_training": "high_intensity_interval_training", "dumbbell_training": "strength_training",
	"football": "soccer", "pingpong": "table_tennis",
}

func workout(p *parser, r row, v value) {
	if v.Start < firstTime || v.End <= v.Start {
		p.Unknown["workouts (time not clear)"]++
		return
	}
	totals := map[string]float64{}
	for name, n := range map[string]float64{"distance_m": v.Distance, "energy_kcal": v.Calories, "avg_hr": v.AvgHR, "max_hr": v.MaxHR, "elevation_gain_m": v.Climb} {
		if n > 0 {
			totals[name] = n
		}
	}
	var details json.RawMessage
	if len(totals) > 0 {
		details, _ = json.Marshal(map[string]any{"totals": totals}) // finite numbers cannot fail
	}
	p.Sessions = append(p.Sessions, ingest.Session{Record: r.record("workout"), Kind: ingest.Workout, Activity: cmp.Or(activities[r.Key], label(r.Key)),
		Start: at(v.Start), End: at(v.End), OffsetMinutes: v.offset(), Details: details})
}
