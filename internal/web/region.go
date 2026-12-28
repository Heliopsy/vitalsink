package web

import (
	"context"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/identity"
)

// region is how one person reads dates, times and values. Every page writes them through it.
// The zero value is the default. Times are given as the clock of the person showed them.
type region struct {
	Dates  string // "dots", "slashes" or "iso", all else is words
	Twelve bool   // the clock with AM and PM
	Sunday bool   // the first day of the week, instead of Monday
	US     bool   // pounds, miles, feet and Fahrenheit. What is stored stays metric
}

// layouts are the forms of one date style: in full, and without the year.
type layouts struct{ Date, Day string }

func (r region) layouts() (short, long layouts) {
	switch r.Dates {
	case "dots":
		short = layouts{"02.01.2006", "02.01."}
	case "slashes":
		short = layouts{"1/2/2006", "1/2"}
	case "iso":
		short = layouts{"2006-01-02", "01-02"}
	default:
		return layouts{"2 Jan 2006", "2 Jan"}, layouts{"2 January 2006", "2 January"}
	}
	return short, short
}

func (r region) date(t time.Time) string { s, _ := r.layouts(); return t.Format(s.Date) }

// day is a date without the year.
func (r region) day(t time.Time) string { s, _ := r.layouts(); return t.Format(s.Day) }

// longDate and longDay write the month in full, if the person wants words.
func (r region) longDate(t time.Time) string { _, l := r.layouts(); return t.Format(l.Date) }
func (r region) longDay(t time.Time) string  { _, l := r.layouts(); return t.Format(l.Day) }

// span writes the first and last day of a period, with the year where it is needed.
func (r region) span(from, to time.Time) string {
	switch {
	case from.Equal(to):
		return r.longDate(to)
	case from.Year() == to.Year() && (r.Dates == "" || r.Dates == "words"):
		return r.longDay(from) + " to " + r.longDate(to)
	}
	return r.longDate(from) + " to " + r.longDate(to)
}

func (r region) time(t time.Time) string {
	if r.Twelve {
		return t.Format("3:04 PM")
	}
	return t.Format("15:04")
}

// hour is for scales, where only full hours stand.
func (r region) hour(t time.Time) string {
	if r.Twelve {
		return t.Format("3 PM")
	}
	return t.Format("15:04")
}

// clock writes minutes since midnight as a time. Evenings are negative.
func (r region) clock(minutes float64) string { return r.time(sinceMidnight(minutes)) }

func sinceMidnight(minutes float64) time.Time {
	return time.Date(2000, 1, 1, 0, int(math.Round(minutes)), 0, 0, time.UTC)
}

// Names of days and months are the same for everybody.
func weekday(t time.Time) string      { return t.Format("Monday") }
func shortWeekday(t time.Time) string { return t.Format("Mon") }
func month(t time.Time) string        { return t.Format("January") }
func shortMonth(t time.Time) string   { return t.Format("Jan") }

// intoWeek is how many days of its week are before this one.
func (r region) intoWeek(t time.Time) int {
	if r.Sunday {
		return int(t.Weekday())
	}
	return sinceMonday(t)
}

func sinceMonday(t time.Time) int { return (int(t.Weekday()) + 6) % 7 }

func (r region) weekdays() []string {
	if r.Sunday {
		return []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
	}
	return []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}
}

// stop ends a sentence. A date in dots can already end with one.
func stop(s string) string { return strings.TrimSuffix(s, ".") + "." }

// The exact definitions, in the units that are stored.
const (
	mile  = 1609.344   // meters
	foot  = 0.3048     // meters
	pound = 0.45359237 // kilograms
)

// metric returns how a figure of the catalogue is written.
func (r region) metric(name string) metric {
	m := metrics[name]
	if !r.US {
		return m
	}
	switch m.Unit {
	case "kg":
		m.Unit, m.Divide, m.Span = "lb", pound, math.Round(m.Span/pound)
	case "km":
		m.Unit, m.Divide = "mi", mile
	case "°C":
		m.Unit, m.Divide, m.Span = "°F", 5.0/9, m.Span*9/5
		// A change has no zero point of its own.
		if name != "skin_temperature_change" {
			m.Add = 32
		}
	}
	return m
}

// distance writes meters, for example of a workout.
func (r region) distance(meters float64) (value, unit string) {
	digits := 1
	if meters < 10000 {
		digits = 2
	}
	d, unit := r.long()
	return number(meters/d, digits), unit
}

// long is the unit for distances, in meters. Speed and pace use it too.
func (r region) long() (meters float64, unit string) {
	if r.US {
		return mile, "mi"
	}
	return 1000, "km"
}

func (r region) speed() string {
	if r.US {
		return "mph"
	}
	return "km/h"
}

// height is the unit for heights, in meters.
func (r region) height() (meters float64, unit string) {
	if r.US {
		return foot, "ft"
	}
	return 1, "m"
}

// The form in the settings

type regionForm struct {
	Zones   []zoneGroup
	Deleted bool // some readings were deleted, so days next to them stay as they are
	Fields  []regionField
}

type regionField struct {
	Name, Title string
	Options     []option
}

type option struct {
	Value, Text string
	On          bool
}

func (r region) form(zones []zoneGroup) regionForm {
	words := r.Dates == "" || r.Dates == "words"
	return regionForm{Zones: zones, Fields: []regionField{
		{"dates", "Dates", []option{{"words", "28 Dec 2026", words}, {"dots", "28.12.2026", r.Dates == "dots"},
			{"slashes", "12/28/2026", r.Dates == "slashes"}, {"iso", "2026-12-28", r.Dates == "iso"}}},
		{"clock", "Clock", []option{{"24", "24 hours, like 15:04", !r.Twelve}, {"12", "AM and PM, like 3:04 PM", r.Twelve}}},
		{"week", "First day of the week", []option{{"1", "Monday", !r.Sunday}, {"0", "Sunday", r.Sunday}}},
		{"units", "Units", []option{{"metric", "Metric: kg, km, °C", !r.US}, {"us", "US: lb, miles, °F", r.US}}},
	}}
}

type zoneGroup struct {
	Name  string
	Zones []option
}

// zoneList keeps the names, because PostgreSQL reads hundreds of files to list them.
type zoneList struct {
	sync.Mutex
	names []string
}

// choices groups the zones by the part before the first slash. The chosen one is always there.
func (z *zoneList) choices(ctx context.Context, pool db.DB, chosen string) ([]zoneGroup, error) {
	z.Lock()
	defer z.Unlock()
	if z.names == nil {
		names, err := identity.TimeZones(ctx, pool)
		if err != nil {
			return nil, err
		}
		z.names = names
	}
	names := z.names
	if !slices.Contains(names, chosen) {
		names = append([]string{chosen}, names...)
	}
	var out []zoneGroup
	other := zoneGroup{Name: "Other"}
	for _, n := range names {
		o := option{n, strings.ReplaceAll(n, "_", " "), n == chosen}
		group, _, ok := strings.Cut(n, "/")
		if !ok {
			other.Zones = append(other.Zones, o)
			continue
		}
		if len(out) == 0 || out[len(out)-1].Name != group {
			out = append(out, zoneGroup{Name: group})
		}
		out[len(out)-1].Zones = append(out[len(out)-1].Zones, o)
	}
	return append(out, other), nil
}
