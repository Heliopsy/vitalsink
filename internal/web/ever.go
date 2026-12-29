package web

import (
	"cmp"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/insights"
)

// Everything since the first data. Sums and records are plain facts, and what is estimated
// says so. As in the pictures, none compares people.

const everPath = "/all-time"

const (
	stepStreak  = 10000
	stepLongest = 1.3      // meters, the average of a day with a long run stays below
	floorsHigh  = 3.0      // meters, what watches count as a floor
	everest     = 8849.0   // meters
	earth       = 40075000 // meters, around the equator
	danube      = 2850000  // meters
	marathon    = 42195    // meters
	everLeast   = 7        // days before one of them is a record
)

type everFact struct{ Name, Value, Unit, Text string }

type everRecord struct {
	Icon, Name, Value, Unit, When, Address string
	day                                    int
}

type everRow struct {
	Name  string
	Cells []string
}

type everTable struct {
	Title, First string
	Columns      []string
	Rows         []everRow
}

type everView struct {
	Any        bool
	Since      string
	Say        string
	Facts      []everFact
	Records    []everRecord
	Milestones []everRecord // newest first
	Next       []string
	Sports     everTable
	Years      everTable
}

func (a *app) everPage(w http.ResponseWriter, r *http.Request, v visitor) error {
	var d everView
	err := a.in(r.Context(), v, func(tx pgx.Tx) (err error) {
		d, err = newQuery(r.Context(), tx, v).ever()
		return err
	})
	if err != nil {
		return err
	}
	return a.render(w, http.StatusOK, view{Title: "All time", Page: "ever", Visitor: &v, Data: d})
}

func (d days) sum() (total float64) {
	for _, f := range d {
		total += f.Value
	}
	return total
}

// onFoot removes the days with more distance than their steps can cover. Garmin adds bike
// rides to the distance of a day.
func onFoot(distance, steps days) {
	for day, f := range distance {
		if s, ok := steps[day]; ok && f.Value > s.Value*stepLongest {
			delete(distance, day)
		}
	}
}

// sleepTarget returns the minutes a person wants to sleep.
func (q query) sleepTarget() (target float64, err error) {
	err = q.tx.QueryRow(q.ctx, "SELECT coalesce((SELECT sleep_target_minutes FROM insight_setting), $1::int)::float8", insights.DefaultSleepTarget).Scan(&target)
	return target, err
}

// history is everything there is about the days and workouts of a person.
type history struct {
	daily  map[string]days
	list   []session // newest first
	first  int       // the first day with data, 1 if there is none
	target float64   // minutes of sleep
}

func (q query) history(more ...string) (h history, err error) {
	names := append([]string{"steps", "distance", "floors", "active_energy", "sleep_duration", "resting_heart_rate", "heart_rate"}, more...)
	if h.daily, err = q.daily(everyDay, 0, names...); err != nil {
		return h, err
	}
	onFoot(h.daily["distance"], h.daily["steps"])
	if h.list, err = q.workouts(everyDay, 0); err != nil {
		return h, err
	}
	if len(h.list) > 0 {
		if err := q.addTotals(h.list); err != nil {
			return h, err
		}
	}
	if h.target, err = q.sleepTarget(); err != nil {
		return h, err
	}
	h.first = 1
	for _, d := range h.daily {
		for day := range d {
			h.first = min(h.first, day)
		}
	}
	for _, w := range h.list {
		h.first = min(h.first, w.Day)
	}
	return h, nil
}

func (q query) ever() (d everView, err error) {
	h, err := q.history()
	if err != nil || h.first > 0 {
		return d, err
	}
	daily, list, first := h.daily, h.list, h.first
	d.Any, d.Since = true, q.show.longDate(q.date(first))
	q.everFacts(&d, daily, list)
	d.Records = q.everRecords(h)
	q.everMilestones(&d, daily, list)
	q.everSports(&d, list)
	q.everYears(&d, daily, list)
	return d, nil
}

func (q query) everFacts(d *everView, daily map[string]days, list []session) {
	add := func(name, value, unit, text string) { d.Facts = append(d.Facts, everFact{name, value, unit, text}) }
	on := func(x days) string { return "on " + plural(len(x), "day") }
	if v := daily["steps"].sum(); v > 0 {
		add("Steps", number(v, 0), "", on(daily["steps"]))
	}
	if v := daily["distance"].sum(); v > 0 {
		value, unit := q.show.distance(v)
		add("On foot", value, unit, on(daily["distance"]))
		d.Say = "You covered " + value + " " + unit + " on foot, " + far(v) + "."
	}
	if v := daily["floors"].sum(); v > 0 {
		text := number(v*floorsHigh/everest, 1) + " times up Mount Everest"
		if v*floorsHigh < everest {
			text = number(100*v*floorsHigh/everest, 0) + "% of the way up Mount Everest"
		}
		add("Floors", number(v, 0), "", text)
	}
	if len(list) > 0 {
		sum := 0.0
		for _, w := range list {
			sum += w.minutes()
		}
		add("Workouts", number(float64(len(list)), 0), "", duration(sum)+" in all")
	}
	if v := daily["sleep_duration"].sum(); v > 0 {
		add("Asleep", number(v/60/24, 0), "days", "in "+plural(len(daily["sleep_duration"]), "night"))
	}
	if v := daily["active_energy"].sum(); v > 0 {
		add("Active energy", number(v, 0), "kcal", on(daily["active_energy"]))
	}
	if x := daily["heart_rate"]; len(x) > 0 {
		add("Heartbeats, estimated", number(x.sum()*24*60/1e6, 1), "million", "from the average pulse of "+plural(len(x), "day"))
	}
}

// far compares a distance with one that people know.
func far(meters float64) string {
	switch {
	case meters >= earth:
		return number(meters/earth, 1) + " times around the Earth"
	case meters >= danube:
		return number(meters/danube, 1) + " times the length of the Danube and " + number(100*meters/earth, 0) + "% of the way around the Earth"
	}
	return "as far as " + number(meters/marathon, 1) + " marathons"
}

func (q query) everRecords(h history) (out []everRecord) {
	daily, list := h.daily, h.list
	add := func(day int, icon, name, value, unit, when, address string) {
		out = append(out, everRecord{icon, name, value, unit, when, address, day})
	}
	for _, r := range []struct{ metric, name string }{{"steps", "Most steps in a day"}, {"distance", "Farthest on foot in a day"}, {"floors", "Most floors in a day"}, {"sleep_duration", "Longest sleep"}} {
		if x := daily[r.metric]; len(x) >= everLeast {
			if best, value := x.most(); value > 0 {
				m := q.show.metric(r.metric)
				t := q.date(best)
				add(best, m.Icon, r.name, m.plain(value), m.Unit, q.show.longDate(t), dayAddress(t))
			}
		}
	}
	if x := daily["resting_heart_rate"]; len(x) >= everLeast {
		low, value := 0, math.Inf(1)
		for day, f := range x {
			if f.Value < value || f.Value == value && day > low {
				low, value = day, f.Value
			}
		}
		add(low, "heart", "Lowest resting pulse", number(value, 0), "bpm", q.show.longDate(q.date(low)), dayAddress(q.date(low)))
	}
	of := func(icon, name string, get func(session) float64, write func(float64) (string, string)) {
		best := -1
		for i, w := range list {
			if v := get(w); v > 0 && (best < 0 || v > get(list[best])) {
				best = i
			}
		}
		if best >= 0 {
			value, unit := write(get(list[best]))
			w := list[best]
			add(w.Day, icon, name, value, unit, activityName(w.Activity)+", "+q.show.longDate(w.From), fmt.Sprintf("/activity/%d", w.ID))
		}
	}
	of("activity", "Longest workout", session.minutes, func(v float64) (string, string) { return duration(v), "" })
	of("run", "Farthest workout", func(w session) float64 { return w.Totals["distance_m"] }, q.show.distance)
	of("heart", "Highest pulse in a workout", func(w session) float64 { return w.Totals["max_hr"] },
		func(v float64) (string, string) { return number(v, 0), "bpm" })
	up, unit := q.show.height()
	of("up", "Most height climbed", func(w session) float64 { return w.Totals["elevation_gain_m"] },
		func(v float64) (string, string) { return number(v/up, 0), unit })
	for _, r := range []struct {
		icon, name, metric, unit string
		least                    float64
	}{{"activity", "Most days in a row with " + number(stepStreak, 0) + " steps", "steps", "day", stepStreak},
		{"sleep", "Most nights in a row with " + duration(h.target) + " of sleep", "sleep_duration", "night", h.target}} {
		if from, n := longestStreak(daily[r.metric], h.first, r.least); n >= streakLeast {
			value, word, _ := strings.Cut(plural(n, r.unit), " ")
			add(from+n-1, r.icon, r.name, value, word, q.between(from, from+n-1), dayAddress(q.date(from+n-1)))
		}
	}
	return out
}

// everMilestones finds the days on which round sums were reached.
func (q query) everMilestones(d *everView, daily map[string]days, list []session) {
	type reached struct {
		day int
		everRecord
	}
	var all []reached
	unit, name := q.show.long()
	workouts := days{}
	for _, w := range list {
		f := workouts[w.Day]
		f.Value++
		workouts[w.Day] = f
	}
	for _, c := range []struct {
		icon, unit string
		in         days
		divide     float64
		marks      []float64
	}{
		{"activity", "steps", daily["steps"], 1, []float64{1e6, 5e6, 1e7, 1.5e7, 2e7, 2.5e7, 3e7, 4e7, 5e7, 1e8}},
		{"run", name + " on foot", daily["distance"], unit, []float64{100, 500, 1000, 2500, 5000, 1e4, 1.5e4, 2e4, 3e4, 4e4}},
		{"weights", "workouts", workouts, 1, []float64{10, 50, 100, 250, 500, 1000, 1500, 2000, 3000, 5000}},
	} {
		sum, next := 0.0, 0
		order := make([]int, 0, len(c.in))
		for day := range c.in {
			order = append(order, day)
		}
		slices.Sort(order)
		for _, day := range order {
			sum += c.in[day].Value / c.divide
			for next < len(c.marks) && sum >= c.marks[next] {
				t := q.date(day)
				all = append(all, reached{day, everRecord{c.icon, "", number(c.marks[next], 0), c.unit, q.show.longDate(t), dayAddress(t), day}})
				next++
			}
		}
		if sum > 0 && next < len(c.marks) {
			d.Next = append(d.Next, number(math.Ceil(c.marks[next]-sum), 0)+" more to "+number(c.marks[next], 0)+" "+c.unit)
		}
	}
	slices.SortStableFunc(all, func(a, b reached) int { return cmp.Compare(b.day, a.day) })
	for _, r := range all {
		d.Milestones = append(d.Milestones, r.everRecord)
	}
}

func (q query) everSports(d *everView, list []session) {
	type sum struct {
		name                       string
		count                      int
		minutes, distance, longest float64
	}
	var all []*sum
	by := map[string]*sum{}
	for _, w := range list {
		n := activityName(w.Activity)
		s := by[n]
		if s == nil {
			s = &sum{name: n}
			by[n], all = s, append(all, s)
		}
		far := max(w.Totals["distance_m"], 0)
		s.count++
		s.minutes += w.minutes()
		s.distance += far
		s.longest = max(s.longest, far)
	}
	slices.SortFunc(all, func(a, b *sum) int { return cmp.Or(b.count-a.count, cmp.Compare(a.name, b.name)) })
	d.Sports = everTable{Title: "Each sport", First: "Sport", Columns: []string{"Workouts", "Time", "Distance", "Farthest"}}
	for _, s := range all {
		d.Sports.Rows = append(d.Sports.Rows, everRow{s.name, []string{number(float64(s.count), 0), duration(s.minutes), q.length(s.distance), q.length(s.longest)}})
	}
}

// length writes a distance, or a dash if there is none.
func (q query) length(meters float64) string {
	if meters <= 0 {
		return "–"
	}
	value, unit := q.show.distance(meters)
	return value + " " + unit
}

func (q query) everYears(d *everView, daily map[string]days, list []session) {
	d.Years = everTable{Title: "Each year", First: "Year", Columns: []string{"Steps", "On foot", "Workouts", "Training", "Sleep a night", "Resting pulse"}}
	part := map[string]map[int]days{}
	years := map[int]bool{}
	for name, x := range daily {
		part[name] = map[int]days{}
		for day, f := range x {
			y := q.date(day).Year()
			if part[name][y] == nil {
				part[name][y] = days{}
			}
			part[name][y][day] = f
			years[y] = true
		}
	}
	count, minutes := map[int]int{}, map[int]float64{}
	for _, w := range list {
		y := q.date(w.Day).Year()
		count[y]++
		minutes[y] += w.minutes()
		years[y] = true
	}
	order := make([]int, 0, len(years))
	for y := range years {
		order = append(order, y)
	}
	slices.Sort(order)
	or := func(there bool, write func() string) string {
		if !there {
			return "–"
		}
		return write()
	}
	for _, y := range slices.Backward(order) {
		steps, distance, sleep, pulse := part["steps"][y], part["distance"][y], part["sleep_duration"][y], part["resting_heart_rate"][y]
		d.Years.Rows = append(d.Years.Rows, everRow{fmt.Sprint(y), []string{
			or(len(steps) > 0, func() string { return number(steps.sum(), 0) }),
			q.length(distance.sum()),
			or(count[y] > 0, func() string { return number(float64(count[y]), 0) }),
			or(count[y] > 0, func() string { return duration(minutes[y]) }),
			or(len(sleep) > 0, func() string { return duration(sleep.sum() / float64(len(sleep))) }),
			or(len(pulse) > 0, func() string { return number(pulse.sum()/float64(len(pulse)), 0) + " bpm" })}})
	}
}
