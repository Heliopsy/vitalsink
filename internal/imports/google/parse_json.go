package google

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/heliopsy/vitalsink/internal/ingest"
)

// oldTime is how the older JSON files write a time: month first, and in UTC.
const oldTime = "01/02/06 15:04:05"

// oldSeries reads the JSON files with one value per time.
func (p *parser) oldSeries(m ingest.Message) error {
	var items []struct {
		At    string          `json:"dateTime"`
		Value json.RawMessage `json:"value"`
	}
	if err := decode(m.Body, &items); err != nil {
		return err
	}
	c, src, means := oldSeries[m.Kind], source("", appFitbit), averages{}
	for _, i := range items {
		at, err := time.Parse(oldTime, i.At)
		if err != nil {
			p.Unknown[m.Kind+" (time not clear)"]++
			continue
		}
		ok := false
		switch c.metric {
		case "steps":
			var s string
			var v float64
			if ok = json.Unmarshal(i.Value, &s) == nil; ok {
				v, ok = figure(s)
			}
			if ok && v != 0 {
				p.add(src, stamp(at), c, v, at, at.Add(time.Minute), nil)
			}
		case "heart_rate":
			var v struct {
				BPM        *float64 `json:"bpm"`
				Confidence *int     `json:"confidence"`
			}
			ok = json.Unmarshal(i.Value, &v) == nil && v.BPM != nil
			// Without any confidence the watch was not worn, and the number is made up.
			if ok && *v.BPM > 0 && (v.Confidence == nil || *v.Confidence > 0) {
				means.add(src, at, *v.BPM)
			}
		case "resting_heart_rate":
			var v struct {
				Date  *string  `json:"date"`
				Value *float64 `json:"value"`
			}
			ok = json.Unmarshal(i.Value, &v) == nil && v.Value != nil
			if !ok || *v.Value == 0 || v.Date == nil {
				break // days without a value have 0 and no date
			}
			var date time.Time
			if date, err = time.Parse("01/02/06", *v.Date); err != nil {
				ok = false
				break
			}
			p.add(src, stamp(date), c, *v.Value, date, date, new(int))
		}
		if !ok {
			p.Unknown[m.Kind+" (value not clear)"]++
		}
	}
	means.into(p)
	return nil
}

const localTime = "2006-01-02T15:04:05"

// inZone finds the moment of a local time. It refuses the hour that a clock change skips or
// repeats.
func inZone(s string, zone *time.Location) (time.Time, bool) {
	s, _, _ = strings.Cut(s, ".")
	t, err := time.ParseInLocation(localTime, s, zone)
	if err != nil || t.Format(localTime) != s {
		return t, false
	}
	return t, t.Add(-time.Hour).Format(localTime) != s && t.Add(time.Hour).Format(localTime) != s
}

func (p *parser) oldSleeps(body []byte) error {
	var m zoned
	if err := decode(body, &m); err != nil {
		return err
	}
	zone, err := time.LoadLocation(m.Zone)
	if err != nil {
		return errors.New("unknown time zone")
	}
	for _, raw := range m.Nights {
		var n struct {
			ID     json.Number `json:"logId"`
			Start  string      `json:"startTime"`
			End    string      `json:"endTime"`
			Asleep *float64    `json:"minutesAsleep"`
			Levels struct {
				Data []struct {
					At      string  `json:"dateTime"`
					Level   string  `json:"level"`
					Seconds float64 `json:"seconds"`
				} `json:"data"`
			} `json:"levels"`
		}
		if json.Unmarshal(raw, &n) != nil || n.ID == "" {
			p.Unknown["json/sleep (night not clear)"]++
			continue
		}
		start, ok1 := inZone(n.Start, zone)
		end, ok2 := inZone(n.End, zone)
		if !ok1 || !ok2 {
			p.Unknown["json/sleep (time not clear)"]++
			continue
		}
		s := ingest.Session{Record: ingest.Record{Source: source("", appFitbit), ID: "sleep/" + n.ID.String(), Version: unversioned},
			Kind: ingest.Sleep, Start: start.UTC(), End: end.UTC()}
		_, seconds := end.Zone()
		s.OffsetMinutes = new(seconds / 60)
		first, _ := time.Parse(localTime, strings.SplitN(n.Start, ".", 2)[0])
		for _, d := range n.Levels.Data {
			// Counted from the start of the night, so that a clock change cannot move a stage.
			// The list itself is in local time, and would jump there.
			at, err := time.Parse(localTime, strings.SplitN(d.At, ".", 2)[0])
			if err != nil || d.Seconds <= 0 || d.Seconds > 86_400 {
				p.Unknown["json/sleep (stage not clear)"]++
				continue
			}
			from := s.Start.Add(at.Sub(first))
			s.Stages = append(s.Stages, ingest.Stage{Name: p.stage(d.Level), Start: from, End: from.Add(time.Duration(d.Seconds) * time.Second)})
		}
		if _, before := start.Zone(); before != seconds && len(s.Stages) > 0 {
			// Then it is not known which stages come after the change.
			s.Stages = nil
			p.Unknown["json/sleep (stages in the night of a clock change)"]++
		}
		if len(s.Stages) == 0 && n.Asleep != nil && *n.Asleep > 0 {
			s.Details = totals{Asleep: new(*n.Asleep * 60)}.json()
		}
		p.Sessions = append(p.Sessions, s)
	}
	return nil
}

// points reads a part of one stream of Google Fit.
func (p *parser) points(body []byte) error {
	var m fitPoints
	if err := decode(body, &m); err != nil {
		return err
	}
	kind, dataType, app, _ := stream{origin: m.Origin}.parts()
	t, ok := fitTypes[dataType]
	if !ok {
		return errors.New("unknown type of data")
	}
	if kind != "raw" {
		app = "" // of all apps together
	}
	src, c, means := source(app, appFit), column{metric: t.metric, unit: t.unit}, averages{}
	for _, raw := range m.Points {
		var pt struct {
			Start  json.Number `json:"startTimeNanos"`
			End    json.Number `json:"endTimeNanos"`
			Values []struct {
				Value struct {
					Int   *float64 `json:"intVal"`
					Float *float64 `json:"fpVal"`
				} `json:"value"`
			} `json:"fitValue"`
		}
		start, end, ok := time.Time{}, time.Time{}, json.Unmarshal(raw, &pt) == nil && len(pt.Values) == 1
		if ok {
			a, err1 := strconv.ParseInt(pt.Start.String(), 10, 64)
			b, err2 := strconv.ParseInt(pt.End.String(), 10, 64)
			start, end, ok = time.Unix(0, a).UTC(), time.Unix(0, b).UTC(), err1 == nil && err2 == nil && a > 0
		}
		var v *float64
		if ok {
			if v = pt.Values[0].Value.Float; v == nil {
				v = pt.Values[0].Value.Int
			}
		}
		switch {
		case v == nil:
			p.Unknown[strings.TrimPrefix(dataType, "com.google.")+" (point not clear)"]++
		case c.metric == "heart_rate":
			means.add(src, start, *v)
		case !t.total:
			p.add(src, stamp(start), c, *v, start, start, nil)
		case *v != 0:
			p.add(src, stamp(start)+"/"+stamp(end), c, *v, start, end, nil)
		}
	}
	means.into(p)
	return nil
}

// fitSession reads a workout or a night of Google Fit.
func (p *parser) fitSession(body []byte) error {
	var s struct {
		Activity string `json:"fitnessActivity"`
		Start    string `json:"startTime"`
		End      string `json:"endTime"`
		Sums     []struct {
			Name  string   `json:"metricName"`
			Float *float64 `json:"floatValue"`
			Int   *float64 `json:"intValue"`
		} `json:"aggregate"`
		App struct {
			Package string `json:"packageName"`
		} `json:"application"`
	}
	if err := decode(body, &s); err != nil {
		return err
	}
	start, ok1 := moment(s.Start)
	end, ok2 := moment(s.End)
	if !ok1 || !ok2 || s.Activity == "" {
		p.Unknown["session (not clear)"]++
		return nil
	}
	var t totals
	for _, a := range s.Sums {
		if a.Float == nil || *a.Float <= 0 {
			continue
		}
		switch a.Name {
		case "com.google.distance.delta":
			t.Distance = a.Float
		case "com.google.calories.expended":
			t.Energy = a.Float
		}
	}
	kind, name := ingest.Workout, activity(s.Activity)
	if name == "sleep" {
		kind, name, t = ingest.Sleep, "", totals{}
	}
	p.Sessions = append(p.Sessions, ingest.Session{
		Record: ingest.Record{Source: source(s.App.Package, appFit), ID: kind + "/" + activity(s.Activity) + "/" + stamp(start), Version: unversioned},
		Kind:   kind, Activity: name, Start: start, End: end, Details: t.json(),
	})
	return nil
}
