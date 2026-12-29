package web

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// A full week, Monday to Sunday, against what is usual for the person. The same weeks are used
// for everybody, whatever day their calendar starts with, as for the training load.

const (
	weekPath       = "/week"
	usualWeeks     = 8 // so many weeks before are looked at
	usualLeast     = 3 // of them need enough data
	recapDays      = 3 // after a week ends, Today leads to it
	weekPlotHeight = 110
)

type weekView struct {
	Any, Here         bool // data exists at all, and in this week
	Range, Say        string
	Earlier, Later    string
	Share             *offer
	Few               bool // nothing could be compared
	Least, LeastWeeks int
	Charts            []*chart
	Rows              []weekRow
	Best, Records     []everRecord
	Workouts          []workoutRow
	Notes             []noteRow
}

// recap leads from Today to the week that has just ended.
type recap struct{ Range, Say string }

func (a *app) weekPage(w http.ResponseWriter, r *http.Request, v visitor) error {
	var d weekView
	err := a.in(r.Context(), v, func(tx pgx.Tx) (err error) {
		q := newQuery(r.Context(), tx, v)
		last := q.weekEnd(r.URL.Query().Get("week"))
		if d, err = q.weekView(last); err != nil {
			return err
		}
		day := q.date(last + 1).Format(time.DateOnly)
		s, err := a.flexWeek(q.on(day))
		if s != nil {
			d.Share = &offer{shareAddress("week", "", url.Values{"day": {day}}), "Share this week"}
		}
		return err
	})
	if err != nil {
		return err
	}
	return a.render(w, http.StatusOK, view{Title: "Your week", Page: "week", Visitor: &v, Data: d})
}

// weekEnd returns the Sunday of the week with the given date. A date that cannot be, or whose
// week is not over, leads to the last full week.
func (q query) weekEnd(text string) int {
	last := -sinceMonday(q.today) - 1
	day, err := time.Parse(time.DateOnly, text)
	if err != nil || day.Year() < 1970 || !day.Before(q.today) {
		return last
	}
	return min(last, int(day.Sub(q.today).Hours()/24)-sinceMonday(day)+6)
}

func (q query) weekAddress(last int) string {
	return weekPath + "?week=" + q.date(last-6).Format(time.DateOnly)
}

// weekly is one figure of a week and what it usually is.
type weekly struct {
	Now   float64
	Days  int     // with data
	Usual float64 // none with too few weeks
	Weeks int     // before this one that have enough data
}

func (w weekly) compared() bool { return w.Days >= weekMin && w.Weeks >= usualLeast }

// weekly makes one figure of the days of each week and takes the middle one of the weeks before.
func (d days) weekly(last int, figureOf func([]figure) float64) weekly {
	in := d.window(last-6, last)
	w := weekly{Now: none, Days: len(in), Usual: none}
	if len(in) > 0 {
		w.Now = figureOf(in)
	}
	var before []float64
	for k := 1; k <= usualWeeks; k++ {
		if in := d.window(last-7*k-6, last-7*k); len(in) >= weekMin {
			before = append(before, figureOf(in))
		}
	}
	if w.Weeks = len(before); w.Weeks >= usualLeast {
		slices.Sort(before)
		w.Usual = (before[(w.Weeks-1)/2] + before[w.Weeks/2]) / 2
	}
	return w
}

func total(in []figure) float64 { return mean(in) * float64(len(in)) }

// row returns false if there is nothing to say.
func (w weekly) row(name string, m metric, each string) (weekRow, bool) {
	r := weekRow{Name: name, Icon: m.Icon, Hue: m.Page, Text: "Not compared", Compared: w.compared()}
	if w.Days == 0 && w.Weeks == 0 {
		return r, false
	}
	now := weekBar{Name: "This week", Value: "–", Days: fmt.Sprintf("%d of 7 days", w.Days)}
	usual := weekBar{Name: "Usual", Value: "–", Days: "only " + plural(w.Weeks, "week") + " with enough data"}
	if w.Weeks == 0 {
		usual.Days = "no week with enough data"
	}
	if w.Days > 0 {
		now.Value = m.format(w.Now) + each
	}
	if w.Weeks >= usualLeast {
		usual.Value, usual.Days = m.format(w.Usual)+each, "from "+plural(w.Weeks, "week")
	}
	// A pulse has no zero that a length could start from.
	if most := max(w.Now, w.Usual); m.Total && r.Compared && most > 0 {
		now.Width, usual.Width = percent(w.Now/most), percent(w.Usual/most)
	}
	if r.Compared {
		r.Text = m.moreOrLess(w.Now, w.Usual, each)
	}
	r.Bars = []weekBar{now, usual}
	return r, true
}

// sayWeek has fixed rules like the other sentences, listed in docs/web-app.md.
func sayWeek(sleep, steps weekly) string {
	var parts []string
	switch d := sleep.Now - sleep.Usual; {
	case sleep.Days < weekMin:
	case !sleep.compared():
		parts = append(parts, "slept "+duration(sleep.Now)+" a night")
	case math.Abs(d) < 10:
		parts = append(parts, "slept about as long as usual")
	case d < 0:
		parts = append(parts, "slept "+duration(-d)+" a night less than usual")
	default:
		parts = append(parts, "slept "+duration(d)+" a night more than usual")
	}
	switch d := steps.Now - steps.Usual; {
	case steps.Days < weekMin:
	case !steps.compared():
		parts = append(parts, "took "+number(steps.Now, 0)+" steps a day")
	case math.Abs(d) < 0.05*steps.Usual || d == 0:
		parts = append(parts, "walked about as much as usual")
	default:
		parts = append(parts, "took "+aboutSteps(d)+" steps a day than usual")
	}
	if len(parts) == 0 {
		return ""
	}
	return glue("You " + strings.Join(parts, " and ") + ".")
}

func (q query) weekView(last int) (d weekView, err error) {
	d = weekView{Range: q.show.span(q.date(last-6), q.date(last)), Least: weekMin, LeastWeeks: usualLeast}
	if end := -sinceMonday(q.today) - 1; last < end {
		d.Later = q.weekAddress(last + 7)
	}
	h, err := q.history("workout_duration", "moderate_activity", "vigorous_activity")
	if err != nil || h.first > 0 {
		return d, err
	}
	d.Any = true
	first := last - 6
	if h.first < first {
		d.Earlier = q.weekAddress(last - 7)
	}
	// A day on which a device was used but no workout recorded is a day without training.
	active, count, minutes, meters := days{}, days{}, days{}, days{}
	for day := first - 7*usualWeeks; day <= last; day++ {
		if used(h.daily, day) {
			count[day], minutes[day], meters[day] = figure{}, figure{}, figure{}
		}
		for _, n := range []string{"moderate_activity", "vigorous_activity"} {
			if f, ok := h.daily[n][day]; ok {
				active[day] = figure{Value: active[day].Value + f.Value}
			}
		}
	}
	add := func(d days, day int, v float64) { d[day] = figure{Value: d[day].Value + v} }
	var list []session
	for _, w := range h.list {
		if w.Day > last || w.Day < first-7*usualWeeks {
			continue
		}
		add(count, w.Day, 1)
		add(minutes, w.Day, w.minutes())
		add(meters, w.Day, max(w.Totals["distance_m"], 0))
		if w.Day >= first {
			list = append(list, w)
		}
	}
	d.Here = len(list) > 0
	for _, x := range h.daily {
		d.Here = d.Here || len(x.window(first, last)) > 0
	}
	if !d.Here {
		return d, nil
	}

	if d.Notes, err = q.noteRows(first, last); err != nil {
		return d, err
	}
	sleep, steps := h.daily["sleep_duration"].weekly(last, mean), h.daily["steps"].weekly(last, mean)
	d.Say = sayWeek(sleep, steps)
	d.Few = true
	workouts := metric{Icon: "weights", Page: "activity", Total: true}
	for _, x := range []struct {
		name string
		w    weekly
		m    metric
		each string
	}{
		{"Sleep", sleep, metrics["sleep_duration"], " a night"},
		{"Steps", steps, metrics["steps"], " a day"},
		{"On foot", h.daily["distance"].weekly(last, mean), q.show.metric("distance"), " a day"},
		{"Active minutes", active.weekly(last, mean), metrics["moderate_activity"], " a day"},
		{"Resting pulse", h.daily["resting_heart_rate"].weekly(last, mean), metrics["resting_heart_rate"], ""},
		{"Workouts", count.weekly(last, total), workouts, ""},
		{"Training time", minutes.weekly(last, total), metrics["workout_duration"], ""},
		{"Workout distance", meters.weekly(last, total), q.show.metric("distance"), ""},
	} {
		// Somebody who never trains needs no row that says so.
		if (x.name == "Workouts" || x.name == "Training time" || x.name == "Workout distance") && !(x.w.Now > 0) && !(x.w.Usual > 0) {
			continue
		}
		if r, ok := x.w.row(x.name, x.m, x.each); ok {
			d.Rows = append(d.Rows, r)
			d.Few = d.Few && !r.Compared
		}
	}
	for _, x := range []struct {
		name string
		w    weekly
	}{{"sleep_duration", sleep}, {"steps", steps}} {
		if c := q.weekBars(x.name, h.daily[x.name], x.w, last); c != nil {
			d.Charts = append(d.Charts, c)
		}
	}
	d.Best = q.weekBest(h.daily["steps"], list, first, last)
	for _, r := range q.everRecords(h) {
		if r.day >= first && r.day <= last {
			d.Records = append(d.Records, r)
		}
	}
	d.Workouts, err = q.workoutRows(list, func(t time.Time) string {
		return shortWeekday(t) + " " + q.show.day(t) + ", " + q.show.time(t)
	})
	return d, err
}

// weekBars has one bar for each day, and a line at what is usual.
func (q query) weekBars(name string, in days, w weekly, last int) *chart {
	m := q.show.metric(name)
	p := plot{Title: m.Name, Hue: m.Page, Kind: "bars", Format: m.format, Unit: m.ending(), Axis: m.axis, Steps: m.Steps, First: "Day", Height: weekPlotHeight,
		Series: []series{{m.Name, "s1", nil}}}
	for i := range 7 {
		day := last - 6 + i
		p.Slots = append(p.Slots, slot{Label: q.weekdayAndDay(day)})
		p.Ticks = append(p.Ticks, tick{i, shortWeekday(q.date(day))})
		p.Series[0].Values = append(p.Series[0].Values, in.value(day))
	}
	each := "a day on average"
	if m.Page == "sleep" {
		each = "a night on average"
	}
	if w.Weeks >= usualLeast {
		p.Target, p.TargetName = w.Usual, "Usual"
	}
	c := p.draw()
	if c != nil {
		c.Headline = &headline{m.plain(w.Now), m.Unit, each}
	}
	return c
}

func (q query) weekBest(steps days, list []session, first, last int) (out []everRecord) {
	week := days{}
	for day := first; day <= last; day++ {
		if f, ok := steps[day]; ok {
			week[day] = f
		}
	}
	if best, value := week.most(); len(week) >= weekMin && value > 0 {
		t := q.date(best)
		out = append(out, everRecord{"activity", "Most steps", number(value, 0), "steps", weekday(t) + ", " + q.show.longDay(t), dayAddress(t), best})
	}
	if len(list) > 0 {
		w := slices.MaxFunc(list, func(a, b session) int { return compare(a.minutes(), b.minutes()) })
		out = append(out, everRecord{activityIcon(w.Activity), "Longest workout", duration(w.minutes()), "",
			activityName(w.Activity) + ", " + weekday(w.From), fmt.Sprintf("/activity/%d", w.ID), w.Day})
	}
	return out
}

// recap returns nil if no week has just ended, or if it cannot be compared.
func (q query) recap() (*recap, error) {
	if q.past || sinceMonday(q.today) >= recapDays {
		return nil, nil
	}
	last := q.weekEnd("")
	daily, err := q.daily(last-6-7*usualWeeks, last, "sleep_duration", "steps")
	if err != nil {
		return nil, err
	}
	sleep, steps := daily["sleep_duration"].weekly(last, mean), daily["steps"].weekly(last, mean)
	if !sleep.compared() && !steps.compared() {
		return nil, nil
	}
	return &recap{q.between(last-6, last), sayWeek(sleep, steps)}, nil
}
