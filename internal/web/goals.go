package web

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/insights"
)

// Goals that people set themselves. The page says how far they are and leaves it at that:
// there is no praise, no advice and no reminder.

const goalsPath = "/goals"

func (a *app) goalRoutes() {
	a.page("GET "+goalsPath, func(w http.ResponseWriter, r *http.Request, v visitor) error {
		return a.goalsPage(w, r, v, "", "", "")
	})
	a.page("POST "+goalsPath, a.saveGoal)
	a.page("POST "+goalsPath+"/off", a.stopGoal)
}

// goalKind is something that can have a goal. The value is stored as in the metric table.
type goalKind struct {
	Name, Title, Icon, Hue, Address string
	Label, Hint                     string  // of the field
	Low, High                       float64 // what can be typed
	Scale                           float64 // from what is typed to what is stored
	Whole                           bool    // no decimals
	Weekly                          bool
	write                           func(float64) string
	per                             string
}

var goalKinds = []goalKind{
	{Name: "sleep", Title: "Sleep", Icon: "sleep", Hue: "sleep", Address: "/sleep", Label: "Hours each night", Hint: "For example 7.5",
		Low: insights.MinSleepTarget / 60, High: insights.MaxSleepTarget / 60, Scale: 60, write: duration, per: "a night"},
	{Name: "steps", Title: "Steps", Icon: "run", Hue: "activity", Address: "/activity", Label: "Steps each day", Hint: "For example 8000",
		Low: 100, High: 100000, Scale: 1, Whole: true, write: func(v float64) string { return number(v, 0) + " steps" }, per: "a day"},
	{Name: "active", Title: "Active minutes", Icon: "activity", Hue: "activity", Address: "/activity", Label: "Minutes each week", Hint: "For example 150. Vigorous minutes count twice",
		Low: 10, High: 5000, Scale: 1, Whole: true, Weekly: true, write: func(v float64) string { return number(v, 0) + " min" }, per: "a week"},
	{Name: "workouts", Title: "Workouts", Icon: "weights", Hue: "activity", Address: "/activity#workouts", Label: "Workouts each week", Hint: "For example 3",
		Low: 1, High: 50, Scale: 1, Whole: true, Weekly: true, write: func(v float64) string { return counted(int(math.Round(v)), "workout", "workouts") }, per: "a week"},
	{Name: "weight", Title: "Weight", Icon: "body", Hue: "body", Address: "/body", Low: 20, High: 400, Scale: 1},
}

// kindsFor puts the unit of the person into the kinds.
func (r region) goalKinds() []goalKind {
	list := slices.Clone(goalKinds)
	m, k := r.metric("weight"), &list[len(list)-1]
	if m.Divide != 0 {
		k.Scale, k.Low, k.High = m.Divide, math.Ceil(k.Low/m.Divide), math.Floor(k.High/m.Divide)
	}
	k.Label, k.Hint, k.write = "Weight to reach, in "+m.Unit, "More or less than now, both work", m.format
	return list
}

type goalSet struct {
	Kind  string
	First int // the day it counts from
	Value *float64
}

// goals are all that were ever set, by kind, the oldest first.
type goals map[string][]goalSet

// on returns the goal of a day. Days before the first goal are measured with the first one,
// or there would be nothing to see for weeks.
func (g goals) on(kind string, day int) (float64, bool) {
	list := g[kind]
	if len(list) == 0 {
		return 0, false
	}
	now := list[0]
	for _, s := range list {
		if s.First <= day {
			now = s
		}
	}
	if now.Value == nil {
		return 0, false
	}
	return *now.Value, true
}

func (q query) goals() (goals, error) {
	rows, _ := q.tx.Query(q.ctx, "SELECT kind, first_day - $1::date, value FROM goal ORDER BY kind, first_day", q.today)
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[goalSet])
	if err != nil {
		return nil, err
	}
	g := goals{}
	for _, s := range list {
		g[s.Kind] = append(g[s.Kind], s)
	}
	// The insight about sleep has the same target, and the command line can change it. So
	// that one counts for today, and the table only knows about the past.
	var target *float64
	err = q.tx.QueryRow(q.ctx, "SELECT (SELECT sleep_target_minutes FROM insight_setting)::float8").Scan(&target)
	if err != nil {
		return nil, err
	}
	if v, ok := g.on("sleep", 0); ok != (target != nil) || ok && v != *target {
		g["sleep"] = append(g["sleep"], goalSet{Kind: "sleep", Value: target})
	}
	return g, nil
}

// goalMark is one day or week. Class is "yes", "no", "off" without data, or "open" while it goes on.
type goalMark struct{ Class string }

type goalCard struct {
	goalKind
	Set      bool
	Typed    string // what the field has
	Now, Of  string
	Text     string // what Now is about
	Share    string // width of the bar, as in "62%"
	Marks    []goalMark
	Since    string // of the first mark
	Lines    []string
	Problem  string
	Editable bool // the field is open

	Suggestion *suggestion // nil for none
}

type goalsView struct{ Cards, More []goalCard }

const (
	goalDays, goalWeeks = 28, 12
	goalPast            = 53 * 7 // days that are searched for the longest row
)

// goalData are the values that goals are measured with.
type goalData struct {
	daily    map[string]days
	workouts map[int]int // number by day
}

func (q query) goalData() (d goalData, err error) {
	if d.daily, err = q.daily(-goalPast-7, 0, "sleep_duration", "steps", "distance", "active_energy", "heart_rate", "workout_duration", "moderate_activity", "vigorous_activity", "weight"); err != nil {
		return d, err
	}
	d.workouts = map[int]int{}
	list, err := q.workouts(-goalPast-7, 0)
	for _, s := range list {
		d.workouts[s.Day]++
	}
	return d, err
}

// week adds up the days from..from+6, and reports whether a device was used on any of them.
func (d goalData) week(kind string, from int) (sum float64, some bool) {
	for day := from; day < from+7 && day <= 0; day++ {
		if kind == "workouts" {
			sum += float64(d.workouts[day])
			some = some || used(d.daily, day)
			continue
		}
		m, okM := d.daily["moderate_activity"][day]
		v, okV := d.daily["vigorous_activity"][day]
		sum += m.Value + 2*v.Value
		some = some || okM || okV
	}
	return sum, some
}

// goalCards returns those that are set, for Today.
func (q query) goalCards() ([]goalCard, error) {
	g, err := q.goals()
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(goalKinds, func(k goalKind) bool { _, ok := g.on(k.Name, 0); return ok }) {
		return nil, nil
	}
	cards, _, err := q.cardsOf(g)
	return cards, err
}

// cardsOf returns the goals that are set, and those that could be.
func (q query) cardsOf(g goals) (set, more []goalCard, err error) {
	d, err := q.goalData()
	if err != nil {
		return nil, nil, err
	}
	for _, k := range q.show.goalKinds() {
		c := goalCard{goalKind: k}
		goal, ok := g.on(k.Name, 0)
		if s, found := q.suggest(k, d); found && (!ok || s.Value != goal) {
			c.Suggestion = &s
		}
		if !ok {
			more = append(more, c)
			continue
		}
		c.Set, c.Typed = true, k.typed(goal)
		if k.Name == "weight" {
			q.weightGoal(&c, g, d, goal)
		} else {
			q.repeated(&c, g, d, goal)
		}
		set = append(set, c)
	}
	return set, more, nil
}

// typed writes a stored value as a person would type it.
func (k goalKind) typed(v float64) string {
	return strconv.FormatFloat(math.Round(v/k.Scale*100)/100, 'f', -1, 64)
}

// slotOf is a day or a week, counted back from the one that goes on.
type goalSlot struct {
	from  int // its first day
	value float64
	some  bool // there is data
	class string
}

// repeated fills in a goal for each day or each week.
func (q query) repeated(c *goalCard, g goals, d goalData, goal float64) {
	shown, n, step := goalDays, goalPast, 1
	if c.Weekly {
		shown, n, step = goalWeeks, goalPast/7, 7
	}
	slots := make([]goalSlot, n)
	for i := range slots {
		s := goalSlot{from: -i * step}
		if c.Weekly {
			s.from -= q.show.intoWeek(q.today)
			s.value, s.some = d.week(c.Name, s.from)
		} else {
			name := map[string]string{"sleep": "sleep_duration", "steps": "steps"}[c.Name]
			f, ok := d.daily[name][s.from]
			s.value, s.some = f.Value, ok
		}
		of, ok := g.on(c.Name, min(s.from+step-1, 0))
		switch {
		case !ok:
			s.class = "off"
		case s.some && s.value >= of:
			s.class = "yes"
		case i == 0 && (c.Name != "sleep" || !s.some):
			s.class = "open" // there is still time
		case s.some:
			s.class = "no"
		default:
			s.class = "off"
		}
		slots[i] = s
	}
	now := slots[0]
	c.Now, c.Of, c.Text = "None yet", c.write(goal)+" "+c.per, map[bool]string{false: "today", true: "this week"}[c.Weekly]
	if now.some {
		c.Now = c.write(now.value)
	}
	if c.Name == "sleep" {
		c.Text = "last night"
		if !now.some {
			c.Now = "No data"
		}
	}
	c.Share = percent(min(now.value/goal, 1))

	reached, known := 0, 0
	for i := shown - 1; i >= 0; i-- {
		c.Marks = append(c.Marks, goalMark{slots[i].class})
		switch slots[i].class {
		case "yes":
			reached++
			known++
		case "no":
			known++
		}
	}
	c.Since = q.show.day(q.date(slots[shown-1].from))
	one, many := "day", "days"
	if c.Weekly {
		one, many = "week", "weeks"
	} else if c.Name == "sleep" {
		one, many = "night", "nights"
	}
	if known > 0 {
		c.Lines = append(c.Lines, fmt.Sprintf("Reached in %d of the last %s with data.", reached, counted(known, one, many)))
	}
	if known == 0 {
		c.Lines = append(c.Lines, fmt.Sprintf("No data in the last %d %s.", shown-1, many))
	}
	row, longestRow, end := rows(slots)
	if longestRow > 0 {
		c.Lines = append(c.Lines, fmt.Sprintf("In a row now: %d. Longest in a year: %s.", row, counted(longestRow, one, many)))
	}
	if end >= 0 && longestRow > 0 {
		when := map[bool]string{false: "on ", true: "in the week from "}[c.Weekly] + q.show.day(q.date(slots[end].from))
		c.Lines = append(c.Lines, "The row before ended because there was no data "+stop(when))
	}
}

// rows counts what was reached without a break: up to now, and at most. What still goes on
// does not end a row. end is the slot without data that ended the row before the present one, -1 if it was not that.
func rows(slots []goalSlot) (now, most, end int) {
	end = -1
	n, first := 0, true
	for i, s := range slots {
		if s.class == "yes" {
			n++
			most = max(most, n)
			continue
		}
		if s.class == "open" {
			continue
		}
		if first {
			now, first = n, false
			if s.class == "off" && !s.some && i+1 < len(slots) && slots[i+1].class == "yes" {
				end = i
			}
		}
		n = 0
	}
	if first {
		now = n
	}
	return now, most, end
}

// weightGoal compares with the weight when the goal was set, so that it can lie on either side.
func (q query) weightGoal(c *goalCard, g goals, d goalData, goal float64) {
	c.Of, c.Now, c.Share = c.write(goal), "No data yet", "0%"
	set := g["weight"][len(g["weight"])-1].First
	begin, last := none, none
	from, at := 0, 0
	for day := -goalPast - 7; day <= 0; day++ {
		f, ok := d.daily["weight"][day]
		if !ok {
			continue
		}
		if missing(begin) || day <= set {
			begin, from = f.Value, day
		}
		last, at = f.Value, day
	}
	if missing(last) {
		return
	}
	c.Now, c.Text = c.write(last), q.dayName(at)
	total, done := goal-begin, last-begin
	there := total == 0 || done/total >= 1
	if there {
		c.Share = "100%"
		c.Lines = append(c.Lines, "You are there.")
	} else {
		c.Share = percent(max(done/total, 0))
		c.Lines = append(c.Lines, c.write(math.Abs(goal-last))+" to go.")
	}
	c.Lines = append(c.Lines, "It was "+c.write(begin)+" on "+stop(q.show.day(q.date(from))))
}

// goalsPage shows the goals. kind and typed are what was refused.
func (a *app) goalsPage(w http.ResponseWriter, r *http.Request, v visitor, kind, typed, problem string) error {
	var d goalsView
	err := a.in(r.Context(), v, func(tx pgx.Tx) (err error) {
		q := newQuery(r.Context(), tx, v)
		g, err := q.goals()
		if err != nil {
			return err
		}
		d.Cards, d.More, err = q.cardsOf(g)
		return err
	})
	if err != nil {
		return err
	}
	status := http.StatusOK
	if problem != "" {
		status = http.StatusUnprocessableEntity
	}
	for _, list := range [][]goalCard{d.Cards, d.More} {
		for i := range list {
			if problem != "" && list[i].Name == kind {
				list[i].Typed, list[i].Editable = typed, true
			}
		}
	}
	done := map[string]string{"saved": "Your goal is saved.", "off": "The goal is turned off."}[r.URL.Query().Get("done")]
	return a.render(w, status, view{Title: "Goals", Page: "goals", Visitor: &v, Notice: done, Error: problem, Data: d})
}

func (k goalKind) read(typed string) (float64, error) {
	s := strings.Join(strings.Fields(typed), "")
	if !k.Whole {
		s = strings.Replace(s, ",", ".", 1)
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || !(n >= k.Low && n <= k.High) || k.Whole && n != math.Trunc(n) {
		what := "a number"
		if k.Whole {
			what = "a whole number"
		}
		return 0, fmt.Errorf("%s: type %s from %s to %s", strings.ToLower(k.Title), what, number(k.Low, 0), number(k.High, 0))
	}
	v := n * k.Scale
	if k.Name == "sleep" {
		v = math.Round(v)
	}
	return v, nil
}

var errNoGoal = errors.New("choose one of the goals on this page")

func (a *app) saveGoal(w http.ResponseWriter, r *http.Request, v visitor) error {
	kind, typed := r.PostFormValue("kind"), r.PostFormValue("value")
	return a.changeGoal(w, r, v, kind, typed, "saved", func(k goalKind) (*float64, error) {
		n, err := k.read(typed)
		return &n, err
	})
}

func (a *app) stopGoal(w http.ResponseWriter, r *http.Request, v visitor) error {
	return a.changeGoal(w, r, v, r.PostFormValue("kind"), "", "off", func(goalKind) (*float64, error) { return nil, nil }) //nolint:nilnil // no value is a goal that is off
}

func (a *app) changeGoal(w http.ResponseWriter, r *http.Request, v visitor, kind, typed, done string, read func(goalKind) (*float64, error)) error {
	ctx := r.Context()
	err := a.in(ctx, v, func(tx pgx.Tx) error {
		q := newQuery(ctx, tx, v)
		list := q.show.goalKinds()
		i := slices.IndexFunc(list, func(k goalKind) bool { return k.Name == kind })
		if i < 0 {
			return errNoGoal
		}
		value, err := read(list[i])
		if err != nil {
			return err
		}
		if kind == "sleep" {
			// A target from before this table is part of the past as well.
			if err := q.keepSleepTarget(); err != nil {
				return err
			}
			var minutes *int
			if value != nil {
				minutes = new(int(*value))
			}
			if err := insights.SetSleepTarget(ctx, tx, v.Name, minutes); err != nil {
				return err
			}
		}
		return setGoal(q, kind, value)
	})
	if text, ok := problem(err); ok {
		return a.goalsPage(w, r, v, kind, typed, text)
	}
	if err != nil {
		return err
	}
	http.Redirect(w, r, goalsPath+"?"+url.Values{"done": {done}}.Encode()+"#"+kind, http.StatusSeeOther) //nolint:gosec // our own page, and only a kind from the list gets here
	return nil
}

// setGoal changes the goal from today on. A goal that was set and turned off on the same day leaves nothing behind.
func setGoal(q query, kind string, value *float64) error {
	_, err := q.tx.Exec(q.ctx, `INSERT INTO goal (tenant_id, kind, first_day, value) VALUES (current_tenant(), $1, $2, $3)
		ON CONFLICT (tenant_id, kind, first_day) DO UPDATE SET value = excluded.value`, kind, q.today, value)
	if err == nil && value == nil {
		_, err = q.tx.Exec(q.ctx, "DELETE FROM goal WHERE kind = $1 AND NOT EXISTS (SELECT FROM goal WHERE kind = $1 AND value IS NOT NULL)", kind)
	}
	return err
}

func (q query) keepSleepTarget() error {
	_, err := q.tx.Exec(q.ctx, `INSERT INTO goal (tenant_id, kind, first_day, value)
		SELECT current_tenant(), 'sleep', $1::date - 1, sleep_target_minutes FROM insight_setting
		WHERE sleep_target_minutes IS NOT NULL AND NOT EXISTS (SELECT FROM goal WHERE kind = 'sleep')`, q.today)
	return err
}

// ownSteps returns the goal for steps if it was the same on all days of the period.
func (l loaded) ownSteps() (float64, error) {
	g, err := l.goals()
	if err != nil {
		return 0, err
	}
	v, ok := g.on("steps", 0)
	if first, _ := g.on("steps", l.first()); !ok || first != v {
		return 0, nil
	}
	return v, nil
}
