package web

import (
	"fmt"
	"net/url"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// The page of today, or of an earlier day.

type todayView struct {
	Say, Date     string
	Past          bool
	Before, After *dayLink
	Problems      []string
	Files         []fileReminder // for which a new one is due
	Notes         []noteRow      // about this day
	AddNote       string
	Sleep         *card
	Cards         []card
	Goals         []goalCard // only of today
	Table         *cardTable
	Workouts      []workoutRow
	Worth         []hint
	Compared      bool // enough data to find something unusual
	Week          *week
	Recap         *recap
	Links         *links
	Empty         bool
	Waiting       bool
}

type dayLink struct{ Address, Text string }

type hint struct{ Hue, Icon, Address, Title, Text string }

const todayDays = 14

func (q query) weekdayAndDay(day int) string {
	return shortWeekday(q.date(day)) + " " + q.show.day(q.date(day))
}

func todayPage(q query, form url.Values) (any, error) {
	now := q.today
	q = q.on(form.Get("day"))
	d := todayView{Date: weekday(q.today) + ", " + q.show.longDay(q.today), Past: q.past}
	if q.today.Year() != now.Year() {
		d.Date = weekday(q.today) + ", " + q.show.longDate(q.today)
	}
	some, before, waiting, err := q.state()
	if err != nil {
		return nil, err
	}
	if before {
		d.Before = &dayLink{dayAddress(q.date(-1)), q.weekdayAndDay(-1)}
	}
	if q.past {
		d.After = &dayLink{dayAddress(q.date(1)), q.weekdayAndDay(1)}
		if q.date(1).Equal(now) {
			d.After = &dayLink{"/", "Today"}
		}
	} else if d.Problems, err = q.problems(); err != nil {
		return nil, err
	} else {
		files, err := fileReminders(q.ctx, q.tx)
		if err != nil {
			return nil, err
		}
		d.Files = slices.DeleteFunc(files, func(f fileReminder) bool { return !f.due(time.Now(), f.Last) })
	}
	if d.Notes, err = q.noteRows(0, 0); err != nil {
		return nil, err
	}
	d.AddNote = notesPath + "?day=" + q.today.Format(time.DateOnly)
	if !some {
		d.Empty, d.Waiting = true, waiting
		return d, nil
	}
	latest, err := q.latest("sleep_duration", "resting_heart_rate", "hrv_rmssd", "hrv_sdnn", "steps", "weight", "body_battery_wake")
	if err != nil {
		return nil, err
	}
	names := []string{"sleep_duration", "resting_heart_rate", hrv(latest), "body_battery_wake", "steps", "weight"}
	l := loaded{query: q, latest: latest}
	for k := range todayDays {
		day := k - todayDays + 1
		l.from = append(l.from, day)
		l.Slots = append(l.Slots, slot{Label: q.weekdayAndDay(day), Today: day == 0 && !q.past, Partial: day == 0 && !q.past})
	}
	// The other three only tell whether a device was used, for the week.
	if l.daily, err = q.daily(-14, 0, append(slices.Clone(names), "workout_duration", "active_energy", "heart_rate", "step_goal", "body_battery_highest", "body_battery_lowest")...); err != nil {
		return nil, err
	}
	if l.normal, err = q.normal(-todayDays, 0, names...); err != nil {
		return nil, err
	}
	if !q.past {
		if d.Goals, err = q.goalCards(); err != nil {
			return nil, err
		}
	}
	var all []card
	for _, name := range names {
		day, ok := latest[name]
		if !ok || q.past && name == "sleep_duration" && day != 0 {
			continue // an earlier night does not belong to an earlier day
		}
		if day < -14 { // older than the small line
			old, err := q.daily(day, day, name)
			if err != nil {
				return nil, err
			}
			l.daily[name][day] = old[name][day]
		}
		c := l.card(name, day)
		c.Address = q.covering(c.Address, now)
		switch {
		case name == "sleep_duration":
			c.Name, c.When = "Sleep", q.nightName(day)
			nights, err := q.nights(day, day)
			if err != nil {
				return nil, err
			}
			if c.Night, err = q.night(nights, day); err != nil {
				return nil, err
			}
			all = append(all, c)
			d.Sleep = &c
			continue
		case name == "body_battery_wake":
			c.battery(l, day)
		case name == "steps" && l.unfinished(metrics[name], day):
			if v := l.daily[name].value(-1); !missing(v) {
				c.Lines = append([]string{"Yesterday " + metrics[name].plain(v)}, c.Lines...)
			}
		}
		if goal := l.daily["step_goal"].value(day); name == "steps" && !missing(goal) && !slices.ContainsFunc(d.Goals, func(g goalCard) bool { return g.Name == "steps" }) {
			c.Lines = append(c.Lines, "Goal "+metrics["steps"].plain(goal))
		}
		all = append(all, c)
		d.Cards = append(d.Cards, c)
	}
	d.Say = glue(l.sayToday())
	if len(all) > 0 {
		title := "The last 14 days as a table"
		if q.past {
			title = "The 14 days up to this one as a table"
		}
		d.Table = cardTable{Title: title, First: "Day"}.fill(l.Slots, all)
	}
	list, err := q.workouts(0, 0)
	if err != nil {
		return nil, err
	}
	if d.Workouts, err = q.workoutRows(list, q.show.time); err != nil {
		return nil, err
	}
	d.Week = l.week()
	if d.Recap, err = q.recap(); err != nil {
		return nil, err
	}
	if d.Worth, d.Compared, err = q.worth(); err != nil {
		return nil, err
	}
	for i := range d.Worth {
		d.Worth[i].Address = q.covering(d.Worth[i].Address, now)
	}
	if !q.past { // the links as of an earlier day are not kept
		d.Links, err = q.links()
	}
	return d, err
}

// covering adds the shortest period that has the day which is shown.
func (q query) covering(address string, now time.Time) string {
	if !q.past {
		return address
	}
	ago := int(now.Sub(q.today).Hours() / 24)
	for _, n := range []int{7, 30, 90, 365} {
		if ago < n {
			return fmt.Sprintf("%s?days=%d", address, n)
		}
	}
	return address + "?" + ownDates(q.date(-29), q.today)
}

func (l loaded) sayToday() string {
	when, walked, day := "last night", "yesterday", -1
	if l.past {
		when, walked, day = "that night", "that day", 0
	}
	// Before the night has a range of its own, the one of yesterday is nearly the same.
	at := func(name string, day int) usual {
		if u, ok := l.normal[name][day]; ok {
			return u
		}
		if u, ok := l.normal[name][day-1]; ok && !l.past {
			return u
		}
		return usual{Median: none}
	}
	if f, ok := l.daily["sleep_duration"][0]; ok {
		return sayNight(f.Value, at("sleep_duration", 0), when)
	}
	if f, ok := l.daily["steps"][day]; ok {
		return sayWalk(f.Value, at("steps", day), walked)
	}
	return ""
}

// What to mention, the most telling first. Of the metrics that move together, such as steps
// and distance, one is enough.
var worthOrder = [][]string{
	{"sleep_duration"}, {"resting_heart_rate"}, {"hrv_rmssd", "hrv_sdnn"},
	{"steps", "active_energy", "distance"}, {"respiratory_rate"}, {"oxygen_saturation"}, {"body_temperature", "skin_temperature_change"},
	{"stress", "body_battery"}, {"weight", "body_fat", "muscle_mass", "lean_mass"}, {"blood_pressure_systolic", "blood_pressure_diastolic"},
}

const worthDays, worthMost = 7, 5

// worth lists what was unusual in the last week, or on the earlier day that is shown.
func (q query) worth() ([]hint, bool, error) {
	from := -worthDays
	if q.past {
		from = 0
	}
	days, err := q.unusual(from)
	if err != nil {
		return nil, false, err
	}
	trends, err := q.trends()
	if err != nil {
		return nil, false, err
	}
	var out []hint
	for _, group := range worthOrder {
	metric:
		for _, name := range group {
			for _, u := range days { // newest first
				if u.Metric != name {
					continue
				}
				m := q.show.metric(name)
				word := " lower than usual"
				if u.High {
					word = " higher than usual"
				}
				when := " " + q.dayName(u.Day)
				if q.past {
					when = ""
				} else if u.Day < -1 {
					when = " on" + when
				}
				out = append(out, hint{m.Page, m.Icon, "/" + m.Page, m.Name + word,
					stop(m.format(u.Value)+when) + " On most days it is around " + m.format(u.Median) + "."})
				break metric
			}
		}
	}
	for _, group := range worthOrder {
		for _, name := range group {
			if t, ok := trends[name]; ok {
				m := q.show.metric(name)
				out = append(out, hint{m.Page, m.Icon, "/" + m.Page + "?days=90", m.Name, m.trend(t)})
				break
			}
		}
	}
	since := q.date(-13)
	if q.past {
		since = q.today
	}
	var compared bool
	err = q.tx.QueryRow(q.ctx, `SELECT EXISTS (SELECT FROM insight WHERE name = 'normal_range' AND day BETWEEN $2 AND $1 AND result->'days_30' ? 'low')`, q.today, since).Scan(&compared)
	return out[:min(len(out), worthMost)], compared, err
}

// The week at a glance

type week struct {
	Range string
	Rows  []weekRow
	Few   int // days that a week needs, if one had fewer
}

// weekRow compares the average of a day. The sum would mostly compare how many days have data.
type weekRow struct {
	Name, Icon, Hue string
	Text            string // the difference
	Compared        bool
	Bars            []weekBar
}

type weekBar struct{ Name, Value, Days, Width string }

// week compares the last 7 full days with the 7 before them. Today is not over.
func (l loaded) week() *week {
	last := -1
	if l.past {
		last = 0
	}
	// A day on which a device was used but no workout recorded is a day without training.
	training := days{}
	for day := last - 13; day <= last; day++ {
		if used(l.daily, day) {
			training[day] = l.daily["workout_duration"][day]
		}
	}
	trained := slices.ContainsFunc(training.window(last-13, last), func(f figure) bool { return f.Value > 0 })
	w := &week{Range: l.show.longDay(l.date(last-6)) + " to " + l.show.longDay(l.date(last))}
	for _, x := range []struct {
		name, metric string
		d            days
	}{{"Sleep", "sleep_duration", l.daily["sleep_duration"]}, {"Steps", "steps", l.daily["steps"]}, {"Workouts", "workout_duration", training}} {
		if x.metric == "workout_duration" && !trained {
			continue
		}
		if r, ok := compareWeeks(x.name, metrics[x.metric], x.d.window(last-6, last), x.d.window(last-13, last-7)); ok {
			w.Rows = append(w.Rows, r)
			if !r.Compared {
				w.Few = weekMin
			}
		}
	}
	if len(w.Rows) == 0 {
		return nil
	}
	return w
}

func compareWeeks(name string, m metric, now, before []figure) (weekRow, bool) {
	r := weekRow{Name: name, Icon: m.Page, Hue: m.Page}
	if len(now)+len(before) == 0 {
		return r, false
	}
	each := " a day"
	if m.Page == "sleep" {
		each = " a night"
	}
	most := 0.0
	for _, in := range [][]figure{now, before} {
		if len(in) > 0 {
			most = max(most, mean(in))
		}
	}
	for i, in := range [][]figure{now, before} {
		b := weekBar{Name: "Last 7 days", Value: "–", Days: fmt.Sprintf("%d of 7 days", len(in))}
		if i == 1 {
			b.Name = "Before"
		}
		if len(in) > 0 {
			b.Value = m.plain(mean(in)) + each
		}
		if len(in) > 0 && most > 0 {
			b.Width = percent(mean(in) / most)
		}
		r.Bars = append(r.Bars, b)
	}
	if len(now) < weekMin || len(before) < weekMin {
		r.Text = "Not compared"
		return r, true
	}
	r.Compared = true
	r.Text = m.moreOrLess(mean(now), mean(before), each)
	return r, true
}

// moreOrLess says how two figures of a week differ.
func (m metric) moreOrLess(now, before float64, each string) string {
	if m.plain(now) == m.plain(before) {
		return "About the same"
	}
	word := " more"
	switch {
	case !m.Total && now < before:
		word = " lower"
	case !m.Total:
		word = " higher"
	case now < before && (m.minutes() || m.Unit != ""):
		word = " less"
	case now < before:
		word = " fewer"
	}
	return m.gap(now, before) + m.ending() + word + each
}

// Values that move together

type links struct {
	Found []link
	None  string // why there are none
}

type link struct{ Icon, Hue, Text, Strength string }

// The two halves of the sentence, for a first value that is higher and for a second one that is
// higher or lower. The pairs are fixed in internal/insights.
var (
	linkFirst = map[string]map[int]string{
		"sleep_duration": {0: "When you sleep longer, "},
		"steps":          {1: "After a day with more steps, "},
		"active_energy":  {1: "After a more active day, "},
	}
	linkSecond = map[string][2]string{
		"resting_heart_rate": {"your resting pulse is often lower.", "your resting pulse is often higher."},
		"hrv_rmssd":          {"your heart rate variability is often lower.", "your heart rate variability is often higher."},
		"stress":             {"your stress score is often lower that day.", "your stress score is often higher that day."},
		"steps":              {"you often take fewer steps that day.", "you often take more steps that day."},
		"sleep_duration":     {"you often sleep shorter.", "you often sleep longer."},
	}
)

type storedLink struct {
	First, Second string
	Later, Days   int
	Missing       int
	Rho           *float64 // only if the link passed the test
}

// links returns nil if the person has turned them off.
func (q query) links() (*links, error) {
	var off bool
	if err := q.tx.QueryRow(q.ctx, "SELECT coalesce((SELECT 'links' = ANY(turned_off) FROM insight_setting), false)").Scan(&off); err != nil || off {
		return nil, err
	}
	rows, _ := q.tx.Query(q.ctx, `SELECT coalesce(result->>'first', ''), coalesce(result->>'second', ''), coalesce((result->>'days_later')::int, 0),
			coalesce((result->>'days')::int, 0), coalesce((result->>'missing_days')::int, 0),
			CASE WHEN (result->>'link')::boolean THEN (result->>'rho')::float8 END
		FROM insight WHERE name = 'links' AND day BETWEEN $1::date - 4 AND $1
		ORDER BY abs((result->>'rho')::float8) DESC NULLS LAST, subject`, q.today)
	stored, err := pgx.CollectRows(rows, pgx.RowToStructByPos[storedLink])
	if err != nil {
		return nil, err
	}
	return describeLinks(stored), nil
}

func describeLinks(stored []storedLink) *links {
	out := &links{}
	tested, most, least := 0, 0, 0
	for _, s := range stored {
		switch {
		case s.Missing > 0:
			if least == 0 || s.Missing < least {
				least = s.Missing
			}
			continue
		default:
			tested++
			most = max(most, s.Days)
		}
		first, second := linkFirst[s.First][s.Later], linkSecond[s.Second]
		if s.Rho == nil || *s.Rho == 0 || first == "" || second[0] == "" {
			continue
		}
		// The usual words for the size of a correlation, by Cohen.
		size, strength := *s.Rho, "a weak pattern"
		text := first + second[1]
		if size < 0 {
			size, text = -size, first+second[0]
		}
		if size >= 0.5 {
			strength = "a strong pattern"
		} else if size >= 0.3 {
			strength = "a moderate pattern"
		}
		m := metrics[s.Second]
		out.Found = append(out.Found, link{m.Icon, m.Page, text, capital(strength) + " over " + plural(s.Days, "day")})
	}
	switch {
	case len(out.Found) > 0:
	case tested > 0:
		out.None = fmt.Sprintf("None found. %s were compared over up to %s, and none moved together clearly enough to tell it from chance.",
			capital(plural(tested, "pair")+" of values"), plural(most, "day"))
		if tested == 1 {
			out.None = fmt.Sprintf("None found. One pair of values was compared over %s, and it did not move together clearly enough to tell it from chance.", plural(most, "day"))
		}
	case least > 0:
		out.None = "Not known yet. This needs " + plural(least, "more day") + " on which two values were both measured, such as sleep and resting pulse."
	default:
		out.None = "Not known yet. This needs about two months with sleep or activity, and pulse or stress, on the same days."
	}
	return out
}
