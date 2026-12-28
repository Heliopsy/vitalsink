package apple

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // records name their time zone, and the machine may not know it

	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Parser reads the messages of Read.
var Parser = ingest.Parser{Version: "1", Parse: parse}

const (
	provider  = "apple_health_export" // the live sync has "apple_health", and an import never shares a source
	sleepType = "HKCategoryTypeIdentifierSleepAnalysis"
	pulseType = "HKQuantityTypeIdentifierHeartRate"
	timeForm  = "2006-01-02 15:04:05 -0700"
)

// dailyTotals are the rings of the Fitness app, where Apple has removed the overlap of
// iPhone and Watch.
var dailyTotals = ingest.Source{Provider: provider, Device: "all devices", App: "daily totals"}

// metrics lists the types that mean the same as a metric of the catalogue.
var metrics = map[string]string{
	"HKQuantityTypeIdentifierStepCount":              "steps",
	"HKQuantityTypeIdentifierDistanceWalkingRunning": "distance",
	"HKQuantityTypeIdentifierFlightsClimbed":         "floors",
	"HKQuantityTypeIdentifierActiveEnergyBurned":     "active_energy",
	"HKQuantityTypeIdentifierBasalEnergyBurned":      "resting_energy",
	pulseType: "heart_rate",
	"HKQuantityTypeIdentifierRestingHeartRate":         "resting_heart_rate",
	"HKQuantityTypeIdentifierHeartRateVariabilitySDNN": "hrv_sdnn",
	"HKQuantityTypeIdentifierOxygenSaturation":         "oxygen_saturation",
	"HKQuantityTypeIdentifierRespiratoryRate":          "respiratory_rate",
	"HKQuantityTypeIdentifierBloodPressureSystolic":    "blood_pressure_systolic",
	"HKQuantityTypeIdentifierBloodPressureDiastolic":   "blood_pressure_diastolic",
	"HKQuantityTypeIdentifierBloodGlucose":             "blood_glucose",
	"HKQuantityTypeIdentifierBodyTemperature":          "body_temperature",
	"HKQuantityTypeIdentifierBodyMass":                 "weight",
	"HKQuantityTypeIdentifierHeight":                   "height",
	"HKQuantityTypeIdentifierBodyFatPercentage":        "body_fat",
	"HKQuantityTypeIdentifierLeanBodyMass":             "lean_mass",
	"HKQuantityTypeIdentifierVO2Max":                   "vo2_max",
	"HKQuantityTypeIdentifierDietaryWater":             "hydration",
}

// stages has the name of each sleep value. The number decides which one counts where
// several overlap: lying in bed says least, and awake most, as in the summaries.
var stages = map[string]struct {
	name string
	rank int
}{
	"HKCategoryValueSleepAnalysisAwake":             {ingest.Awake, 6},
	"HKCategoryValueSleepAnalysisAsleepDeep":        {ingest.Deep, 5},
	"HKCategoryValueSleepAnalysisAsleepREM":         {ingest.REM, 4},
	"HKCategoryValueSleepAnalysisAsleepCore":        {ingest.Light, 3},
	"HKCategoryValueSleepAnalysisAsleepUnspecified": {ingest.Sleeping, 2},
	"HKCategoryValueSleepAnalysisAsleep":            {ingest.Sleeping, 2}, // before iOS 16
	"HKCategoryValueSleepAnalysisInBed":             {ingest.InBed, 1},
}

// span reads the time of an element. Exports of iOS 16.0 and 16.1 have startDate twice and
// no endDate. Then the second one is the end.
func (a attributes) span() (start, end time.Time, ok bool) {
	var starts []string
	for _, v := range a {
		if v[0] == "startDate" {
			starts = append(starts, v[1])
		}
	}
	if len(starts) == 0 {
		return start, end, false
	}
	start, err := time.Parse(timeForm, starts[0])
	if err != nil {
		return start, end, false
	}
	last := a.get("endDate")
	if last == "" {
		last = starts[len(starts)-1]
	}
	end, err = time.Parse(timeForm, last)
	return start.UTC(), end.UTC(), err == nil && !end.Before(start)
}

// version is when the record was made. A record without this date never changes.
func (a attributes) version(end time.Time) time.Time {
	if t, err := time.Parse(timeForm, a.get("creationDate")); err == nil {
		return t.UTC()
	}
	return end
}

// source uses the exact model, such as Watch7,8. The name that people give a device only
// counts as the app, which is what it is for all others. The rest of the device text has a
// memory address that differs in every export.
func (a attributes) source() ingest.Source {
	device := ""
	for _, key := range []string{"hardware:", "model:"} {
		if _, rest, ok := strings.Cut(a.get("device"), ", "+key); ok {
			rest, _, _ = strings.Cut(strings.TrimRight(rest, ">"), ", ") // Watch7,8 has a comma too
			if device = rest; device != "" {
				break
			}
		}
	}
	return ingest.Source{Provider: provider, Device: short(device), App: short(a.get("sourceName"))}
}

func short(s string) string {
	return strings.ToValidUTF8(s[:min(len(s), 200)], "")
}

// id is made of what stays the same in every later export. Records have none of their own.
// The value is left out, because its unit follows the settings of the phone.
func id(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}

func unix(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) }

type parser struct {
	ingest.Batch
	exported time.Time
	zones    map[string]*time.Location
}

func parse(m ingest.Message) (ingest.Batch, error) {
	if m.Kind == keep.Kind {
		return keep.Parse(m.Body)
	}
	p := parser{zones: map[string]*time.Location{}}
	p.Unknown = map[string]int{}
	s, err := split(bytes.NewReader(m.Body), root, len(m.Body)+1)
	if err != nil {
		return ingest.Batch{}, errors.New("not a message of this reader")
	}
	for {
		e, err := s.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return ingest.Batch{}, err
		}
		a := parseTag(e.raw[:e.head])
		switch e.name {
		case "ExportDate":
			p.exported, _ = time.Parse(timeForm, a.get("value"))
		case "Record":
			p.record(e, a)
		case "ActivitySummary":
			p.rings(a)
		case "Night":
			p.night(e, a)
		case "Session":
			p.workout(e)
		case "Skipped":
			n, _ := strconv.Atoi(a.get("count"))
			p.Unknown[keep.LeftOut+a.get("type")] += n
		case "Me":
			p.Unknown["birth date, sex and other facts of the profile"]++
		default:
			p.Unknown[cmp.Or(a.get("type"), e.name)]++ // a correlation repeats records that are there on their own
		}
	}
	if n := s.broken + s.long; n > 0 {
		p.Unknown["broken element"] += n
	}
	return p.Batch, nil
}

// unit translates Apple's spelling. What is left over is counted as unknown by ingest.
func unit(metric, u string) string {
	switch {
	case u == "count/min" && metric == "respiratory_rate":
		return "breaths/min"
	case u == "count/min":
		return "bpm"
	case u == "%": // 97 percent are written as 0.97
		return "fraction"
	case u == "Cal": // the large calorie of food labels
		return "kcal"
	case strings.HasPrefix(u, "mmol<") && strings.HasSuffix(u, ">/L"):
		return "mmol/L"
	case metric == "vo2_max" && (u == "mL/min·kg" || u == "mL/kg·min" || u == "ml/kg*min" || u == "mL/(kg·min)"):
		return "mL/kg/min"
	}
	return u
}

func number(s string) *float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

func (p *parser) record(e element, a attributes) {
	kind := a.get("type")
	metric, ok := metrics[kind]
	if !ok {
		p.Unknown[cmp.Or(kind, "Record without a type")]++
		return
	}
	start, end, ok := a.span()
	value := number(a.get("value"))
	if !ok || value == nil {
		p.Unknown[kind+" (no usable time or value)"]++
		return
	}
	r := ingest.Reading{Metric: metric, Unit: unit(metric, a.get("unit")), Value: *value, Start: start, End: end}
	if r.Unit == "fraction" && r.Value > 1 {
		p.Unknown[kind+" (over 100 %)"]++
		return
	}
	key := []string{kind, unix(start), unix(end)}
	if metric == "hydration" {
		// Two drinks can be written down for the same minute.
		key = append(key, a.get("creationDate"))
		if t, err := time.Parse(timeForm, a.get("creationDate")); err == nil {
			key[3] = unix(t)
		}
	}
	r.Record = ingest.Record{Source: a.source(), ID: id(key...), Version: a.version(end)}
	r.OffsetMinutes = p.offset(zone(e), start)
	p.Readings = append(p.Readings, r)
}

// zone is the time zone that a record names. The offset in its dates is no use: it is the
// one of the phone on the day of the export, for all years.
func zone(e element) (name string) {
	depth := 0
	inner(e, func(tag string, kind int, raw []byte) {
		if tag == "MetadataEntry" && depth == 0 && name == "" {
			if a := parseTag(raw); a.get("key") == "HKTimeZone" {
				name = a.get("value")
			}
		}
		depth += step(kind)
	})
	return name
}

func step(kind int) int {
	switch kind {
	case opening:
		return 1
	case closing:
		return -1
	}
	return 0
}

func (p *parser) offset(name string, at time.Time) *int {
	if !strings.Contains(name, "/") && name != "UTC" && name != "GMT" {
		return nil // also "Local", which would be the zone of this machine
	}
	loc, ok := p.zones[name]
	if !ok {
		loc, _ = time.LoadLocation(name)
		p.zones[name] = loc
	}
	if loc == nil {
		return nil
	}
	_, seconds := at.In(loc).Zone()
	return new(seconds / 60)
}

// rings reads the energy of a day. Its other values have no metric that means the same.
func (p *parser) rings(a attributes) {
	day, err := time.Parse(time.DateOnly, a.get("dateComponents"))
	value := number(a.get("activeEnergyBurned"))
	if err != nil || p.exported.IsZero() {
		p.Unknown["ActivitySummary (no usable time)"]++
		return
	}
	if value == nil || *value <= 0 {
		return // no ring on this day
	}
	p.Readings = append(p.Readings, ingest.Reading{
		// The day of the export is not over yet, so the value of a later one counts.
		Record: ingest.Record{Source: dailyTotals, ID: "active_energy:" + day.Format(time.DateOnly), Version: p.exported.UTC()},
		Metric: "active_energy", Unit: unit("active_energy", a.get("activeEnergyBurnedUnit")), Value: *value,
		Start: day, End: day.AddDate(0, 0, 1), OffsetMinutes: new(0),
	})
}

type part struct {
	start, end time.Time
	name       string
	rank       int
}

func (p *parser) night(e element, a attributes) {
	var moments [3]time.Time
	for i, name := range []string{"start", "end", "version"} {
		n, err := strconv.ParseInt(a.get(name), 10, 64)
		if err != nil {
			p.Unknown["Night"]++
			return
		}
		moments[i] = time.Unix(n, 0).UTC()
	}
	var parts []part
	var src ingest.Source
	var offset *int
	s, err := split(bytes.NewReader(e.raw), e.name, len(e.raw)+1)
	for err == nil {
		var rec element
		if rec, err = s.next(); err != nil {
			break
		}
		a := parseTag(rec.raw[:rec.head])
		src = a.source()
		start, end, ok := a.span()
		if !ok {
			continue // Read lets none of these pass
		}
		stage, ok := stages[a.get("value")]
		if !ok {
			p.Unknown[sleepType+" "+a.get("value")]++
			stage.name = ingest.UnknownStage
		}
		if offset == nil {
			offset = p.offset(zone(rec), moments[1])
		}
		parts = append(parts, part{start, end, stage.name, stage.rank})
	}
	if len(parts) == 0 {
		return
	}
	p.Sessions = append(p.Sessions, ingest.Session{
		Record: ingest.Record{Source: src, ID: id("sleep", a.get("start")), Version: moments[2]},
		Kind:   ingest.Sleep, Start: moments[0], End: moments[1], OffsetMinutes: offset, Stages: timeline(parts),
	})
}

// timeline turns overlapping parts into stages that follow each other. A session holds one
// stage per start time, so otherwise some would be lost.
func timeline(parts []part) []ingest.Stage {
	var cuts []time.Time
	for _, g := range parts {
		cuts = append(cuts, g.start, g.end)
	}
	slices.SortFunc(cuts, time.Time.Compare)
	cuts = slices.CompactFunc(cuts, time.Time.Equal)
	slices.SortStableFunc(parts, func(a, b part) int { return a.start.Compare(b.start) })

	var out []ingest.Stage
	var open []part
	for i := 0; i+1 < len(cuts); i++ {
		from, to := cuts[i], cuts[i+1]
		for len(parts) > 0 && !parts[0].start.After(from) {
			open, parts = append(open, parts[0]), parts[1:]
		}
		open = slices.DeleteFunc(open, func(g part) bool { return !g.end.After(from) })
		if len(open) == 0 {
			continue // a gap stays a gap
		}
		name := slices.MaxFunc(open, func(a, b part) int { return cmp.Compare(a.rank, b.rank) }).name
		if n := len(out); n > 0 && out[n-1].Name == name && out[n-1].End.Equal(from) {
			out[n-1].End = to
			continue
		}
		out = append(out, ingest.Stage{Name: name, Start: from, End: to})
	}
	return out
}

type (
	totals struct {
		Distance  *float64 `json:"distance_m,omitempty"`
		Energy    *float64 `json:"energy_kcal,omitempty"`
		AvgHR     *float64 `json:"avg_hr,omitempty"`
		MaxHR     *float64 `json:"max_hr,omitempty"`
		MinHR     *float64 `json:"heartRateMin,omitempty"`
		Elevation *float64 `json:"elevation_gain_m,omitempty"`
		Steps     *float64 `json:"steps,omitempty"`
		Duration  *float64 `json:"duration_s,omitempty"` // without pauses
	}
	point struct {
		T     float64  `json:"t"`
		HR    *float64 `json:"hr,omitempty"`
		Speed *float64 `json:"speed,omitempty"`
		Lat   *float64 `json:"lat,omitempty"`
		Lon   *float64 `json:"lon,omitempty"`
		Alt   *float64 `json:"alt,omitempty"`
	}
)

// scales has the units of totals. Records have more, and ingest converts those.
var scales = map[string]float64{
	"m": 1, "km": 1000, "cm": 0.01, "mi": 1609.344, "yd": 0.9144, "ft": 0.3048,
	"kcal": 1, "Cal": 1, "kJ": 1 / 4.184, "J": 1 / 4184.0,
	"s": 1, "min": 60, "h": 3600, "hr": 3600,
	"count": 1, "count/min": 1,
}

// scaled returns nothing for a missing value and for a unit that is not known.
func (p *parser) scaled(value, unit string) *float64 {
	v := number(value)
	if v == nil {
		return nil
	}
	scale, ok := scales[unit]
	if !ok {
		p.Unknown["Workout ["+unit+"]"]++
		return nil
	}
	return new(*v * scale)
}

func (p *parser) workout(e element) {
	s, err := split(bytes.NewReader(e.raw), e.name, len(e.raw)+1)
	if err != nil {
		return
	}
	var w ingest.Session
	var sum totals
	var curve []point
	for {
		c, err := s.next()
		if err != nil {
			break
		}
		a := parseTag(c.raw[:c.head])
		switch c.name {
		case "Workout":
			start, end, ok := a.span()
			if !ok {
				p.Unknown["Workout (no usable time)"]++
				return
			}
			kind := a.get("workoutActivityType")
			w = ingest.Session{
				Record: ingest.Record{Source: a.source(), ID: id("workout", kind, unix(start), unix(end)), Version: a.version(end)},
				Kind:   ingest.Workout, Activity: activity(kind), Start: start, End: end, OffsetMinutes: p.offset(zone(c), start),
			}
			sum = p.totals(c, a)
		case "HeartRate":
			at, err := strconv.ParseInt(a.get("at"), 10, 64)
			if bpm := number(a.get("bpm")); err == nil && bpm != nil && *bpm > 0 {
				curve = append(curve, point{T: float64(at - w.Start.Unix()), HR: bpm})
			}
		case "gpx":
			curve = append(curve, p.route(c.raw, w.Start, w.End)...)
		}
	}
	if w.ID == "" {
		p.Unknown["Workout (broken)"]++
		return
	}
	details, err := json.Marshal(struct {
		Totals totals  `json:"totals"`
		Curve  []point `json:"curve,omitempty"`
	}{sum, join(curve)})
	if err == nil { // always, all numbers are finite
		w.Details = details
	}
	p.Sessions = append(p.Sessions, w)
}

// totals reads both forms: attributes until iOS 15, and one element per type since then.
func (p *parser) totals(e element, a attributes) totals {
	out := totals{
		Distance: p.scaled(a.get("totalDistance"), a.get("totalDistanceUnit")),
		Energy:   p.scaled(a.get("totalEnergyBurned"), a.get("totalEnergyBurnedUnit")),
		Duration: p.scaled(a.get("duration"), a.get("durationUnit")),
	}
	depth := 0
	var distance, energy *float64
	inner(e, func(name string, kind int, tag []byte) {
		direct := depth == 0 // the parts of a triathlon have totals of their own
		depth += step(kind)
		if !direct || kind == closing {
			return
		}
		a := parseTag(tag)
		switch name {
		case "WorkoutStatistics":
			unit := a.get("unit")
			switch what := strings.TrimPrefix(a.get("type"), "HKQuantityTypeIdentifier"); {
			case what == "HeartRate":
				out.AvgHR, out.MinHR, out.MaxHR = p.scaled(a.get("average"), unit), p.scaled(a.get("minimum"), unit), p.scaled(a.get("maximum"), unit)
			case what == "ActiveEnergyBurned":
				energy = p.scaled(a.get("sum"), unit)
			case what == "StepCount":
				out.Steps = p.scaled(a.get("sum"), unit)
			case strings.HasPrefix(what, "Distance"):
				if d := p.scaled(a.get("sum"), unit); d != nil && distance != nil {
					*distance += *d
				} else if d != nil {
					distance = d
				}
			}
		case "MetadataEntry":
			if a.get("key") == "HKElevationAscended" {
				value, unit, _ := strings.Cut(a.get("value"), " ")
				out.Elevation = p.scaled(value, unit)
			}
		}
	})
	out.Distance, out.Energy = cmp.Or(distance, out.Distance), cmp.Or(energy, out.Energy)
	return out
}

// route reads the points of a GPX file, up to the first fault.
func (p *parser) route(gpx []byte, start, end time.Time) []point {
	d := xml.NewDecoder(bytes.NewReader(gpx))
	var out []point
	for {
		t, err := d.Token()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			p.Unknown["WorkoutRoute (broken file)"]++
			return out
		}
		tag, ok := t.(xml.StartElement)
		if !ok || tag.Name.Local != "trkpt" {
			continue
		}
		var g struct {
			Lat   string `xml:"lat,attr"`
			Lon   string `xml:"lon,attr"`
			Alt   string `xml:"ele"`
			Time  string `xml:"time"`
			Speed string `xml:"extensions>speed"`
		}
		if err := d.DecodeElement(&g, &tag); err != nil {
			p.Unknown["WorkoutRoute (broken file)"]++
			return out
		}
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(g.Time))
		lat, lon := number(g.Lat), number(g.Lon)
		if err != nil || at.Before(start) || at.After(end) || lat == nil || lon == nil || math.Abs(*lat) > 90 || math.Abs(*lon) > 180 {
			continue
		}
		o := point{T: at.Sub(start).Seconds(), Lat: lat, Lon: lon, Alt: number(g.Alt)}
		if v := number(g.Speed); v != nil && *v >= 0 { // negative when the phone does not know it
			o.Speed = v
		}
		out = append(out, o)
	}
}

// join sorts the points, and makes one out of heart rate and place at the same second.
func join(all []point) []point {
	slices.SortStableFunc(all, func(a, b point) int { return cmp.Compare(a.T, b.T) })
	var out []point
	for _, o := range all {
		n := len(out) - 1
		if n < 0 || out[n].T != o.T {
			out = append(out, o)
			continue
		}
		last := &out[n]
		last.HR, last.Speed = cmp.Or(last.HR, o.HR), cmp.Or(last.Speed, o.Speed)
		if last.Lat == nil {
			last.Lat, last.Lon, last.Alt = o.Lat, o.Lon, o.Alt
		}
	}
	return out
}

// The names that other sources have for the same activity.
var activities = map[string]string{
	"cycling": "biking", "american_football": "football_american", "australian_football": "football_australian",
	"traditional_strength_training": "strength_training", "dance": "dancing", "social_dance": "dancing",
	"paddle_sports": "paddling", "disc_sports": "frisbee_disc", "": "other",
}

// activity turns HKWorkoutActivityTypeCrossTraining into cross_training.
func activity(kind string) string {
	var out strings.Builder
	for i, c := range strings.TrimPrefix(kind, "HKWorkoutActivityType") {
		switch {
		case c >= 'A' && c <= 'Z':
			if i > 0 {
				out.WriteByte('_')
			}
			out.WriteRune(c + 'a' - 'A')
		case c >= 'a' && c <= 'z':
			out.WriteRune(c)
		default:
			return "other"
		}
		if i > 100 {
			return "other"
		}
	}
	return cmp.Or(activities[out.String()], out.String())
}
