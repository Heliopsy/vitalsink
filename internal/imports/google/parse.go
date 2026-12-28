package google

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

// Parser reads the messages that Read makes.
var Parser = ingest.Parser{Version: "1", Parse: parse}

// Google does not say when a value was last changed. One fixed time for all means that
// importing the same file again changes nothing.
var unversioned = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// Apps as sources. The tables of Fitbit and Google Health are the same data, so they share one.
const (
	appHealth = "Google Health"
	appFitbit = "Fitbit" // the older JSON files, which hold the same values once more
	appFit    = "Google Fit"
)

type parser struct{ ingest.Batch }

func parse(m ingest.Message) (ingest.Batch, error) {
	p := parser{ingest.Batch{Unknown: map[string]int{}}}
	var err error
	switch {
	case m.Kind == keep.Kind:
		return keep.Parse(m.Body)
	case m.Kind == kindLeft:
		err = decode(m.Body, &p.Unknown)
	case m.Kind == kindExercises:
		err = p.table(m, p.exercise)
	case m.Kind == kindScores:
		err = p.table(m, p.score)
	case m.Kind == kindSleep:
		err = p.sleeps(m.Body)
	case m.Kind == kindOldSleep:
		err = p.oldSleeps(m.Body)
	case m.Kind == kindPoints:
		err = p.points(m.Body)
	case m.Kind == kindSession:
		err = p.fitSession(m.Body)
	case oldSeries[m.Kind].metric != "":
		err = p.oldSeries(m)
	case knownTables[m.Kind].columns != nil:
		err = p.series(m)
	default:
		err = errors.New("unknown kind of message")
	}
	p.sort()
	return p.Batch, err
}

// decode hides the message of the error, because it can quote a value.
func decode(b []byte, v any) error {
	if json.Unmarshal(b, v) != nil {
		return errors.New("not the expected JSON")
	}
	return nil
}

// sort puts what a device measured before what an app passed on. Until the person ranks
// them, the source that came first is shown.
func (p *parser) sort() {
	rank := func(s ingest.Source) int {
		switch {
		case strings.Contains(s.Device, "Health Connect"):
			return 2
		case strings.HasPrefix(s.Device, "Google Health") || strings.HasPrefix(s.Device, "Fitbit App"):
			return 1
		}
		return 0
	}
	slices.SortStableFunc(p.Readings, func(a, b ingest.Reading) int { return cmp.Compare(rank(a.Source), rank(b.Source)) })
}

func source(device, app string) ingest.Source {
	return ingest.Source{Provider: "google_takeout", Device: device, App: app}
}

// moment reads the forms of time that name their zone, and nothing else.
func moment(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05-0700", "2006-01-02 15:04:05Z07:00", "2006-01-02T15:04:05-0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// day reads a time that stands for a calendar day.
func day(s string, naive bool) (time.Time, bool) {
	date, clock, _ := strings.Cut(strings.Replace(s, " ", "T", 1), "T")
	t, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return t, false
	}
	clock, hasZone := strings.CutSuffix(clock, "Z")
	if !hasZone {
		clock, hasZone = strings.CutSuffix(clock, "+0000")
	}
	clock, _, _ = strings.Cut(clock, ".")
	return t, clock == "" && !hasZone || clock == "00:00:00" && (hasZone || naive)
}

// figure returns false for an empty cell and everything that is no number, such as NaN.
func figure(s string) (float64, bool) {
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func empty(s string) bool {
	return s == "" || strings.EqualFold(s, "nan") || strings.EqualFold(s, "null") || strings.EqualFold(s, "no data")
}

func (p *parser) add(src ingest.Source, id string, c column, value float64, start, end time.Time, offset *int) {
	p.Readings = append(p.Readings, ingest.Reading{
		Record: ingest.Record{Source: src, ID: c.metric + "/" + id, Version: unversioned},
		Metric: c.metric, Unit: c.unit, Value: value, Start: start, End: end, OffsetMinutes: offset,
	})
}

func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.999Z") }

// series reads a table with one row per time.
func (p *parser) series(m ingest.Message) error {
	t := knownTables[m.Kind]
	rows, err := parseTable(m.Body)
	if err != nil {
		return err
	}
	head, rows := rows[0], rows[1:]
	names := make([]string, len(t.columns))
	for i, c := range t.columns {
		for _, n := range c.names {
			if slices.Contains(head, n) {
				names[i] = n
				break
			}
		}
	}
	const usual = "baseline temperature celsius"
	if !slices.Contains(head, "timestamp") || slices.Contains(names, "") || m.Kind == kindSkin && !slices.Contains(head, usual) {
		p.Unknown[m.Kind+" (columns have changed)"] += len(rows)
		return nil
	}
	means := averages{}
	for _, row := range rows {
		var start time.Time
		var ok bool
		var offset *int
		if at := cell(head, row, "timestamp"); t.daily {
			start, ok = day(at, t.naive)
			offset = new(int) // counts for its own date in every time zone
		} else {
			start, ok = moment(at)
		}
		if !ok {
			p.Unknown[m.Kind+" (time not clear)"]++
			continue
		}
		src := source(cell(head, row, "data source"), appHealth)
		if strings.HasPrefix(m.Kind, "old/") {
			src = source("", appHealth)
		}
		var values []float64
		sum := 0.0
		for i := range t.columns {
			s := cell(head, row, names[i])
			v, ok := figure(s)
			if m.Kind == kindSkin && ok {
				base := cell(head, row, usual)
				if empty(base) {
					continue // no usual value in the first weeks
				}
				var b float64
				b, ok = figure(base)
				v = math.Round((v-b)*1000) / 1000
			}
			if !ok {
				if !empty(s) {
					p.Unknown[m.Kind+" (value not clear)"]++
				}
				continue
			}
			values, sum = append(values, v), sum+v
		}
		if len(values) != len(t.columns) {
			continue
		}
		end := start
		if t.total {
			// Minutes with nothing in them say no more than minutes that are missing.
			if sum == 0 {
				continue
			}
			end = start.Add(time.Minute)
			if t.columns[0].unit == "min" {
				if sum > 60 { // then the row is not about this minute
					p.Unknown[m.Kind+" (period not clear)"]++
					continue
				}
				end = start.Add(time.Duration(max(1, sum) * float64(time.Minute)))
			}
		}
		for i, c := range t.columns {
			switch {
			case t.average:
				means.add(src, start, values[i])
			case !t.total || values[i] != 0:
				p.add(src, stamp(start), c, values[i], start, end, offset)
			}
		}
	}
	means.into(p)
	return nil
}

// averages turns a pulse every few seconds into one value per minute. Five years would be a
// hundred million rows otherwise. The original keeps all of them.
type averages struct {
	order []minute
	sums  map[minute]*[2]float64
}

type minute struct {
	src ingest.Source
	at  int64
}

func (a *averages) add(src ingest.Source, at time.Time, v float64) {
	k := minute{src, at.Unix() / 60}
	if a.sums == nil {
		a.sums = map[minute]*[2]float64{}
	}
	if a.sums[k] == nil {
		a.sums[k] = new([2]float64)
		a.order = append(a.order, k)
	}
	a.sums[k][0] += v
	a.sums[k][1]++
}

func (a *averages) into(p *parser) {
	for _, k := range a.order {
		at, s := time.Unix(k.at*60, 0).UTC(), a.sums[k]
		p.add(k.src, stamp(at), column{metric: "heart_rate", unit: "bpm"}, math.Round(s[0]/s[1]*10)/10, at, at, nil)
	}
}

// table calls fn with a function that returns the cells of one row.
func (p *parser) table(m ingest.Message, fn func(get func(string) string)) error {
	rows, err := parseTable(m.Body)
	if err != nil {
		return err
	}
	for _, row := range rows[1:] {
		fn(func(name string) string { return cell(rows[0], row, name) })
	}
	return nil
}

// offset reads +07:00 as minutes, nil if there is none.
func offset(s string) *int {
	t, err := time.Parse("Z07:00", s)
	if err != nil {
		return nil
	}
	_, seconds := t.Zone()
	return new(seconds / 60)
}

func version(s string) time.Time {
	if t, ok := moment(s); ok {
		return t
	}
	return unversioned
}

// score reads the score of a night, which counts for the day on which it was made.
func (p *parser) score(get func(string) string) {
	at, ok := moment(get("score_time"))
	v, isNumber := figure(get("overall_score"))
	switch {
	case !ok || !isNumber || get("sleep_id") == "":
		p.Unknown[kindScores+" (row not clear)"]++
	case v > 0: // 0 and -1 stand for a night without a score
		p.Readings = append(p.Readings, ingest.Reading{
			Record: ingest.Record{Source: source("", appHealth), ID: "sleep_score/" + get("sleep_id"), Version: version(get("sleep_score_last_updated"))},
			Metric: "sleep_score", Unit: "points", Value: v, Start: at, End: at, OffsetMinutes: offset(get("score_utc_offset")),
		})
	}
}

// totals are what docs/data-model.md lists for the details of a session.
type totals struct {
	Distance  *float64 `json:"distance_m,omitempty"`
	Energy    *float64 `json:"energy_kcal,omitempty"`
	AvgHR     *float64 `json:"avg_hr,omitempty"`
	MaxHR     *float64 `json:"max_hr,omitempty"`
	Elevation *float64 `json:"elevation_gain_m,omitempty"`
	Asleep    *float64 `json:"asleep_s,omitempty"`
}

func (t totals) json() json.RawMessage {
	if t == (totals{}) {
		return nil
	}
	b, err := json.Marshal(map[string]totals{"totals": t})
	if err != nil {
		return nil // not possible, all numbers are finite
	}
	return b
}

func (p *parser) exercise(get func(string) string) {
	start, ok1 := moment(get("exercise_start"))
	end, ok2 := moment(get("exercise_end"))
	if !ok1 || !ok2 || get("exercise_id") == "" {
		p.Unknown[kindExercises+" (row not clear)"]++
		return
	}
	if gone := get("deletion_reason"); gone != "" && !strings.HasSuffix(strings.ToUpper(gone), "UNSPECIFIED") {
		p.Unknown["workouts that were deleted at Google"]++
		return
	}
	// The first that is there: from the watch, the sum that newer files have, typed in.
	first := func(div float64, names ...string) *float64 {
		for _, n := range names {
			if v, ok := figure(get(n)); ok && v > 0 {
				return new(v / div)
			}
		}
		return nil
	}
	t := totals{
		Distance:  first(1000, "tracker_total_distance_mm", "summary_distance_mm", "manually_logged_total_distance_mm"),
		Energy:    first(1, "tracker_total_calories", "summary_calories_kcal", "manually_logged_total_calories"),
		AvgHR:     first(1, "tracker_avg_heart_rate", "summary_avg_heart_rate"),
		MaxHR:     first(1, "tracker_peak_heart_rate"),
		Elevation: first(1000, "tracker_total_altitude_mm"),
	}
	p.Sessions = append(p.Sessions, ingest.Session{
		Record: ingest.Record{Source: source("", appHealth), ID: "exercise/" + get("exercise_id"), Version: version(get("exercise_last_updated"))},
		Kind:   ingest.Workout, Activity: activity(get("activity_name")), Start: start, End: end, OffsetMinutes: offset(get("utc_offset")), Details: t.json(),
	})
}

func activity(s string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), " ", "_")
}

// stageNames covers all tables and files. Restless is neither sleep nor clearly awake.
var stageNames = map[string]string{
	"awake": ingest.Awake, "wake": ingest.Awake, "light": ingest.Light, "deep": ingest.Deep, "rem": ingest.REM,
	"asleep": ingest.Sleeping, "restless": ingest.UnknownStage, "unspecified": ingest.UnknownStage,
}

func (p *parser) stage(name string) string {
	if s := stageNames[strings.ToLower(name)]; s != "" {
		return s
	}
	p.Unknown["sleep stage that is not known"]++
	return ingest.UnknownStage
}

func (p *parser) sleeps(body []byte) error {
	var m sleepTables
	if err := decode(body, &m); err != nil {
		return err
	}
	stages := map[string][]ingest.Stage{}
	if len(m.Stages) > 0 {
		for _, row := range m.Stages[1:] {
			get := func(name string) string { return cell(m.Stages[0], row, name) }
			start, ok1 := moment(get("sleep_stage_start"))
			end, ok2 := moment(get("sleep_stage_end"))
			if !ok1 || !ok2 {
				p.Unknown["usersleepstages (time not clear)"]++
				continue
			}
			id := get("sleep_id")
			stages[id] = append(stages[id], ingest.Stage{Name: p.stage(get("sleep_stage_type")), Start: start, End: end})
		}
	}
	if len(m.Sleeps) == 0 {
		return errors.New("no nights")
	}
	for _, row := range m.Sleeps[1:] {
		get := func(name string) string { return cell(m.Sleeps[0], row, name) }
		id := get("sleep_id")
		start, ok1 := moment(get("sleep_start"))
		end, ok2 := moment(get("sleep_end"))
		if !ok1 || !ok2 || id == "" {
			p.Unknown["usersleeps (row not clear)"]++
			continue
		}
		from, to := offset(get("start_utc_offset")), offset(get("end_utc_offset"))
		// One program found nights typed in by hand whose local time is labelled as UTC. Only
		// stages can tell, and these nights have none.
		if len(stages[id]) == 0 && (to == nil || *to == 0) {
			p.Unknown["sleep without stages (time zone not clear)"]++
			continue
		}
		var t totals
		if v, ok := figure(get("minutes_asleep")); ok && v > 0 && len(stages[id]) == 0 {
			t.Asleep = new(v * 60)
		}
		if to == nil {
			to = from
		}
		p.Sessions = append(p.Sessions, ingest.Session{
			Record: ingest.Record{Source: source("", appHealth), ID: "sleep/" + id, Version: version(get("sleep_last_updated"))},
			Kind:   ingest.Sleep, Start: start, End: end, OffsetMinutes: to, Stages: stages[id], Details: t.json(),
		})
	}
	return nil
}
