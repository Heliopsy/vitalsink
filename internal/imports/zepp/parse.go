package zepp

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Parser reads the messages that Read makes.
var Parser = ingest.Parser{Version: "1", Parse: parse}

var source = ingest.Source{Provider: "zepp_life", App: "Zepp Life"}

type parser struct{ ingest.Batch }

// tables are the ones that are read, with the columns that they need. What stands in brackets
// after a name is its unit, and older files do not have it.
var tables = map[string]struct {
	need [][]string
	read func(*parser, *rows)
}{
	activity:  {[][]string{{"date"}, {"steps"}, {"distance"}}, day},
	body:      {[][]string{{"time", "timestamp"}, {"weight"}}, weighed},
	heartRate: {[][]string{{"time", "timestamp"}, {"heartrate"}}, pulse},
	sleep:     {[][]string{{"start"}, {"stop"}, {"deepsleeptime"}, {"shallowsleeptime"}}, night},
	sport:     {[][]string{{"type"}, {"starttime"}, {"sporttime(s)", "sporttime"}}, workout},
}

func parse(m ingest.Message) (ingest.Batch, error) {
	p := parser{ingest.Batch{Unknown: map[string]int{}}}
	switch m.Kind {
	case keep.Kind:
		return keep.Parse(m.Body)
	case left:
		if json.Unmarshal(m.Body, &p.Unknown) != nil {
			return p.Batch, errors.New("not the expected JSON") // the real error can quote a value
		}
		return p.Batch, nil
	}
	table, ok := tables[m.Kind]
	if !ok {
		return p.Batch, errors.New("unknown kind of message")
	}
	r := newRows(m.Body)
	for _, names := range table.need {
		if !slices.ContainsFunc(names, func(n string) bool { return slices.Contains(r.head, n) }) {
			table.read = func(p *parser, _ *rows) { p.Unknown[m.Kind+" (columns not as expected)"]++ }
		}
	}
	for r.next() {
		table.read(&p, r)
	}
	if r.broken > 0 {
		p.Unknown[m.Kind+" (broken row)"] += r.broken
	}
	return p.Batch, nil
}

// rows walks through a table. A broken row costs only itself.
type rows struct {
	rest      string
	head, row []string
	broken    int
}

func newRows(b []byte) *rows {
	r := &rows{rest: strings.TrimPrefix(string(b), "\ufeff")}
	if r.next() {
		for _, c := range r.row {
			r.head = append(r.head, strings.ToLower(strings.ReplaceAll(strings.TrimSpace(c), " ", "")))
		}
	}
	return r
}

func (r *rows) next() bool {
	for r.rest != "" {
		var line string
		line, r.rest, _ = strings.Cut(r.rest, "\n")
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		// JSON in a cell has its quotes doubled in some files and with a backslash in others.
		c := csv.NewReader(strings.NewReader(strings.ReplaceAll(line, `\"`, `""`)))
		row, err := c.Read()
		if err != nil || r.head != nil && len(row) != len(r.head) {
			r.broken++
			continue
		}
		r.row = row
		return true
	}
	return false
}

// get returns the first of these columns that has something in it.
func (r *rows) get(names ...string) string {
	for _, name := range names {
		if i := slices.Index(r.head, name); i >= 0 && i < len(r.row) {
			if v := strings.TrimSpace(r.row[i]); v != "" && v != "null" {
				return v
			}
		}
	}
	return ""
}

// num is 0 for everything that is no positive number. The files write 0 for nothing measured.
func (r *rows) num(names ...string) float64 {
	v, err := strconv.ParseFloat(r.get(names...), 64)
	if err != nil || !(v > 0) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

var (
	first = time.Date(2014, 1, 1, 0, 0, 0, 0, time.UTC) // before the first band
	last  = time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC) // the core rejects the future
)

// moment reads the times that name their zone: seconds since 1970, or with the offset from UTC.
func moment(s string) (time.Time, bool) {
	t, err := time.Parse("2006-01-02 15:04:05-0700", s)
	if n, bad := strconv.ParseInt(s, 10, 64); bad == nil {
		t, err = time.Unix(n, 0), nil
	}
	return t.UTC(), err == nil && !t.Before(first) && t.Before(last)
}

func (p *parser) add(rec ingest.Record, metric, unit string, value float64, start, end time.Time, offset *int) {
	if value > 0 {
		rec.ID = metric + "/" + rec.ID
		p.Readings = append(p.Readings, ingest.Reading{Record: rec, Metric: metric, Unit: unit, Value: value, Start: start, End: end, OffsetMinutes: offset})
	}
}

// other counts rows that have more than what is shown.
func (p *parser) other(r *rows, what string, names ...string) {
	if slices.ContainsFunc(names, func(n string) bool { return r.num(n) > 0 }) {
		p.Unknown[what]++
	}
}

func record(t time.Time) ingest.Record {
	return ingest.Record{Source: source, ID: strconv.FormatInt(t.Unix(), 10), Version: t}
}

// day reads the total of a calendar day, wherever the person was.
func day(p *parser, r *rows) {
	at, err := time.Parse(time.DateOnly, r.get("date"))
	if err != nil || at.Before(first) || !at.Before(last) {
		p.Unknown[activity+" (day not clear)"]++
		return
	}
	for _, m := range []struct{ metric, unit, column string }{{"steps", "count", "steps"}, {"distance", "m", "distance"}} {
		v := r.num(m.column)
		// The last day of a file is not over. In a later file it has more, which has to win
		// whichever file comes first.
		rec := ingest.Record{Source: source, ID: at.Format(time.DateOnly), Version: at.Add(time.Duration(min(v, 1e9)) * time.Microsecond)}
		p.add(rec, m.metric, m.unit, v, at, at.AddDate(0, 0, 1), new(int))
	}
	p.other(r, "activity (calories and running distance)", "calories", "rundistance")
}

func weighed(p *parser, r *rows) {
	at, ok := moment(r.get("time", "timestamp"))
	if !ok {
		p.Unknown[body+" (time not clear)"]++
		return
	}
	p.add(record(at), "weight", "kg", r.num("weight"), at, at, nil)
	p.add(record(at), "body_fat", "%", r.num("fatrate"), at, at, nil)
	p.add(record(at), "body_water", "%", r.num("bodywaterrate"), at, at, nil)
	p.add(record(at), "bone_mass", "kg", r.num("bonemass"), at, at, nil)
	p.other(r, "body (height, BMI, muscle, metabolism and visceral fat)", "height", "bmi", "musclerate", "metabolism", "visceralfat")
}

func pulse(p *parser, r *rows) {
	at, ok := moment(r.get("time", "timestamp"))
	if !ok {
		p.Unknown[heartRate+" (time not clear)"]++
		return
	}
	p.add(record(at), "heart_rate", "bpm", r.num("heartrate"), at, at, nil)
}

// night reads one night. The file has only how long each stage was, not when.
func night(p *parser, r *rows) {
	deep, light, rem := r.num("deepsleeptime"), r.num("shallowsleeptime"), r.num("remtime")
	asleep := deep + light + rem
	if naps := r.get("naps"); naps != "" && naps != "[]" {
		p.Unknown[sleep+" (naps, meaning not clear)"]++
	}
	if asleep == 0 {
		return // a day without a night has a row too
	}
	start, ok1 := moment(r.get("start"))
	end, ok2 := moment(r.get("stop"))
	if !ok1 || !ok2 || !end.After(start) || end.Sub(start) > 24*time.Hour {
		p.Unknown[sleep+" (time not clear)"]++
		return
	}
	rec := record(start)
	rec.ID, rec.Version = "sleep/"+rec.ID, end
	s := ingest.Session{Record: rec, Kind: ingest.Sleep, Start: start, End: end}
	if asleep > end.Sub(start).Minutes()+1 { // both are cut to minutes
		p.Unknown[sleep+" (stages longer than the night)"]++
	} else {
		s.Details = totals(map[string]float64{"asleep_s": asleep * 60, "deep_s": deep * 60, "light_s": light * 60, "rem_s": rem * 60, "awake_s": r.num("waketime") * 60})
	}
	p.Sessions = append(p.Sessions, s)
}

// sports has the codes on which independent sources agree. Others keep their number.
var sports = map[string]string{"1": "running", "6": "walking", "9": "biking", "14": "swimming_pool"}

func workout(p *parser, r *rows) {
	start, ok := moment(r.get("starttime"))
	seconds := r.num("sporttime(s)", "sporttime")
	if !ok || seconds < 1 || seconds > 7*86400 {
		p.Unknown[sport+" (time not clear)"]++
		return
	}
	code := r.get("type")
	name := sports[code]
	if name == "" {
		n, err := strconv.ParseUint(code, 10, 16)
		if err != nil {
			p.Unknown[sport+" (type not clear)"]++
			name = "unknown"
		} else {
			p.Unknown[fmt.Sprintf("name of the workout type %d", n)]++
			name = fmt.Sprintf("workout_type_%d", n)
		}
	}
	rec := record(start)
	rec.ID = "workout/" + rec.ID
	p.other(r, sport+" (pace)", "avgpace(/meter)", "maxpace(/meter)", "minpace(/meter)", "avgpace", "maxpace", "minpace")
	p.Sessions = append(p.Sessions, ingest.Session{Record: rec, Kind: ingest.Workout, Activity: name,
		Start: start, End: start.Add(time.Duration(seconds) * time.Second),
		Details: totals(map[string]float64{"distance_m": r.num("distance(m)", "distance"), "energy_kcal": r.num("calories(kcal)", "calories")})})
}

// totals leaves out what is not there.
func totals(all map[string]float64) json.RawMessage {
	for name, v := range all {
		if v <= 0 {
			delete(all, name)
		}
	}
	if len(all) == 0 {
		return nil
	}
	b, _ := json.Marshal(map[string]any{"totals": all}) // finite numbers cannot fail
	return b
}
