package web

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// healthRoutes adds today, heart, sleep, activity and body.
func (a *app) healthRoutes() {
	a.healthPage("GET /{$}", "Today", "today", todayPage)
	a.healthPage("GET /heart", "Heart", "heart", heartPage)
	a.healthPage("GET /sleep", "Sleep", "sleep", sleepPage)
	a.healthPage("GET /activity", "Activity", "activity", activityPage)
	a.healthPage("GET /body", "Body", "body", bodyPage)
	a.page("GET /activity/{id}", a.workoutPage)
}

func (a *app) healthPage(pattern, title, page string, load func(query, url.Values) (any, error)) {
	a.page(pattern, func(w http.ResponseWriter, r *http.Request, v visitor) error {
		var data any
		err := a.in(r.Context(), v, func(tx pgx.Tx) (err error) {
			data, err = load(newQuery(r.Context(), tx, v), r.URL.Query())
			return err
		})
		if err != nil {
			return err
		}
		return a.render(w, http.StatusOK, view{Title: title, Page: page, Visitor: &v, Data: data})
	})
}

// period is what the switch above the charts selects. A year is shown in weeks, because
// single days would be thinner than a line on a phone.
type period struct {
	Days   int
	Weekly bool
	Slots  []slot
	Ticks  []tick
	from   []int // first day of each slot. The last one ends today
}

var periodNames = map[int]string{7: "7 days", 30: "30 days", 90: "90 days", 365: "1 year"}

func (q query) period(form url.Values) period {
	p := period{Days: 30}
	if n, err := strconv.Atoi(form.Get("days")); err == nil && periodNames[n] != "" {
		p.Days = n
	}
	if p.Weekly = p.Days > 90; p.Weekly {
		monday := -(int(q.today.Weekday()) + 6) % 7
		for k := range 53 {
			day := monday - 7*(52-k)
			p.from = append(p.from, day)
			p.Slots = append(p.Slots, slot{Label: "Week of " + q.date(day).Format("2 Jan 2006"), Today: k == 52})
			if d := q.date(day); d.Day() <= 7 && d.Month()%2 == 1 {
				p.Ticks = append(p.Ticks, tick{k, d.Format("Jan")})
			}
		}
		return p
	}
	for k := range p.Days {
		day := k - p.Days + 1
		d := q.date(day)
		p.from = append(p.from, day)
		p.Slots = append(p.Slots, slot{Label: d.Format("Mon 2 Jan"), Today: day == 0, Partial: day == 0})
		switch {
		case p.Days == 7:
			p.Ticks = append(p.Ticks, tick{k, d.Format("Mon")})
		case p.Days == 30 && -day%7 == 0, p.Days == 90 && -day%21 == 0:
			p.Ticks = append(p.Ticks, tick{k, d.Format("2 Jan")})
		}
	}
	return p
}

func (p period) first() int { return p.from[0] }

// Name is for texts such as "the 30 days before".
func (p period) Name() string {
	if p.Weekly {
		return "year"
	}
	return periodNames[p.Days]
}

// Choices are the links of the switch.
func (p period) Choices() []choice {
	var out []choice
	for _, n := range []int{7, 30, 90, 365} {
		out = append(out, choice{fmt.Sprintf("?days=%d", n), periodNames[n], n == p.Days})
	}
	return out
}

type choice struct {
	Address, Text string
	On            bool
}

// each calculates one figure per slot from the days in it.
func (p period) each(d days, today bool, f func([]figure) float64) []float64 {
	out := make([]float64, len(p.from))
	for i, first := range p.from {
		next := 1
		if i+1 < len(p.from) {
			next = p.from[i+1]
		}
		var in []figure
		for day := first; day < next; day++ {
			if v, ok := d[day]; ok && (today || day != 0) {
				in = append(in, v)
			}
		}
		out[i] = none
		if len(in) > 0 {
			out[i] = f(in)
		}
	}
	return out
}

func mean(in []figure) float64 {
	sum := 0.0
	for _, f := range in {
		sum += f.Value
	}
	return sum / float64(len(in))
}

func lowest(in []figure) float64 {
	return slices.MinFunc(in, func(a, b figure) int { return compare(a.Min, b.Min) }).Min
}

func highest(in []figure) float64 {
	return slices.MaxFunc(in, func(a, b figure) int { return compare(a.Max, b.Max) }).Max
}

func compare(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// part returns the figures of some days. Today is left out for totals, it would pull the
// average down.
func (m metric) part(d days, from, to int) []figure {
	var out []figure
	for day := from; day <= to; day++ {
		if f, ok := d[day]; ok && (day != 0 || !m.growing()) {
			out = append(out, f)
		}
	}
	return out
}

// growing reports whether the figure of today is not final. The sleep of today is over.
func (m metric) growing() bool { return m.Total && m.Page != "sleep" }

// details is a page with a period switch.
type details struct {
	Period  period
	Charts  []*chart
	Figures []headline
	Cards   []card
	Table   *cardTable
	Any     bool // data exists, maybe outside of the period

	Night    *nightView // sleep
	Day      *chart     // heart
	Workouts *workoutList
}

// loaded is what most charts of a page are made from: the period and the one before it.
type loaded struct {
	query
	period
	daily  map[string]days
	normal map[string]map[int]usual
	trends map[string]float64
	latest map[string]int
}

func (q query) load(form url.Values, names ...string) (l loaded, err error) {
	l.query, l.period = q, q.period(form)
	from := l.first()
	if l.daily, err = q.daily(2*from-1, 0, names...); err != nil {
		return l, err
	}
	if l.normal, err = q.normal(from, 0, names...); err != nil {
		return l, err
	}
	if l.latest, err = q.latest(names...); err != nil {
		return l, err
	}
	l.trends, err = q.trends()
	return l, err
}

// summary is the average of the period and how it differs from the period before.
func (l loaded) summary(name string) *headline {
	m, from := metrics[name], l.first()
	now, before := m.part(l.daily[name], from, 0), m.part(l.daily[name], 2*from-1, from-1)
	if len(now) == 0 {
		return nil
	}
	h := &headline{Value: m.plain(mean(now)), Unit: m.Unit, Text: "on average"}
	if m.Total {
		h.Text = "a day on average"
		if m.Page == "sleep" {
			h.Text = "a night on average"
		}
	}
	// Half a period against a full one would say more about the gaps than about the person.
	if len(before) >= 3 && 2*len(before) >= len(now) && 2*len(now) >= len(before) {
		h.Text += ", " + m.difference(mean(now), mean(before)) + " the " + l.Name() + " before"
	}
	return h
}

func (m metric) difference(now, before float64) string {
	if m.plain(now) == m.plain(before) {
		return "the same as"
	}
	word := "higher than"
	switch {
	case m.Total && m.Unit == "" && !m.minutes() && now < before:
		word = "fewer than"
	case m.Total && now < before:
		word = "less than"
	case m.Total:
		word = "more than"
	case now < before:
		word = "lower than"
	}
	// From the rounded values, so that the sum is right for who checks it.
	p := math.Pow10(m.Digits)
	diff := math.Abs(math.Round(m.shown(now)*p)-math.Round(m.shown(before)*p)) / p
	if m.minutes() {
		return duration(diff) + " " + word
	}
	return number(diff, m.Digits) + " " + word
}

// plot fills in what all charts of the page have in common.
func (l loaded) plot(m metric, kind string) plot {
	p := plot{Title: m.Name, Hue: m.Page, Kind: kind, Slots: l.Slots, Ticks: l.Ticks, Format: m.format, Unit: m.ending(), Axis: m.axis, Steps: m.Steps, Span: m.Span}
	if !m.growing() {
		p.Slots = slices.Clone(p.Slots)
		for i := range p.Slots {
			p.Slots[i].Partial = false
		}
	}
	if l.Weekly {
		p.First = "Week"
	}
	return p
}

func (l loaded) values(name string) []float64 {
	m := metrics[name]
	out := l.each(l.daily[name], !l.Weekly || !m.growing(), mean)
	if m.Divide != 0 {
		for i := range out {
			out[i] /= m.Divide
		}
	}
	return out
}

// raw is for charts whose values were already divided.
func (m metric) raw() metric {
	m.Divide = 0
	return m
}

func (l loaded) notes(name string) []string {
	if t, ok := l.trends[name]; ok {
		return []string{metrics[name].trend(t)}
	}
	return nil
}

func (l loaded) finish(p plot, name string) *chart {
	c := p.draw()
	if c == nil {
		return nil
	}
	c.Headline = l.summary(name)
	c.Notes = append(c.Notes, l.notes(name)...)
	return c
}

func (l loaded) bars(name string) *chart {
	m := metrics[name].raw()
	p := l.plot(m, "bars")
	p.Series = []series{{l.column(m.Name), "s1", l.values(name)}}
	return l.finish(p, name)
}

// column names a figure in the table. In a year it is an average.
func (l loaded) column(name string) string {
	if l.Weekly {
		return name + ", average a day"
	}
	return name
}

func (l loaded) line(name string) *chart {
	m := metrics[name].raw()
	if m.Sparse && !l.Weekly {
		return l.dots(name)
	}
	p := l.plot(m, "line")
	p.Series = []series{{m.Name, "s1", l.values(name)}}
	if m.Sparse {
		p.Gap = max(2, l.usualGap(name)/7)
		// A line would be in pieces.
		if n := len(slices.DeleteFunc(l.values(name), missing)); 5*n < 4*len(l.from) {
			p.Kind = "dots"
			return l.finish(p, name)
		}
	}
	p.Low, p.High = l.band(name)
	p.RangeName = "Normal range"
	return l.finish(p, name)
}

// band is the normal range behind a line, nil if there is none in this period.
func (l loaded) band(name string) (low, high []float64) {
	lows, highs := days{}, days{}
	for day, u := range l.normal[name] {
		if !missing(u.Low) {
			lows[day], highs[day] = figure{Value: u.Low}, figure{Value: u.High}
		}
	}
	if len(lows) == 0 {
		return nil, nil
	}
	return l.each(lows, true, mean), l.each(highs, true, mean)
}

// dots is for what is not measured every day. The line is the average of the last seven
// days, so it only claims to know something where there was a measurement shortly before.
func (l loaded) dots(name string) *chart {
	p := l.plot(metrics[name].raw(), "dots")
	p.Gap, p.Series = l.usualGap(name), l.smoothed(name)
	return l.finish(p, name)
}

func (l loaded) smoothed(name string) []series {
	m, values := metrics[name], l.values(name)
	smooth := make([]float64, len(l.from))
	for i, day := range l.from {
		smooth[i] = none
		var in []figure
		for d := day - 6; d <= day; d++ {
			if f, ok := l.daily[name][d]; ok {
				in = append(in, f)
			}
		}
		if len(in) >= 2 {
			smooth[i] = m.shown(mean(in))
		}
	}
	// One measurement in a while needs no second series.
	if all(smooth, missing) {
		return []series{{m.Name, "s1", values}}
	}
	return []series{{m.Name, "pale", values}, {"7-day average", "s2", smooth}}
}

// usualGap is how many days without a measurement are worth a mark: three times what is
// usual for this metric.
func (l loaded) usualGap(name string) int {
	n, first, last := 0, 1, 1
	for day := range l.daily[name] {
		if day < l.from[0] {
			continue
		}
		n++
		if first > day {
			first = day
		}
		if last == 1 || last < day {
			last = day
		}
	}
	if n < 2 {
		return len(l.from)
	}
	return max(3, 3*(last-first)/(n-1))
}

func all(v []float64, is func(float64) bool) bool {
	return !slices.ContainsFunc(v, func(x float64) bool { return !is(x) })
}

func (l loaded) page(charts ...*chart) *details {
	return &details{Period: l.period, Charts: slices.DeleteFunc(charts, func(c *chart) bool { return c == nil }), Any: len(l.latest) > 0}
}

// hrv returns the kind of heart rate variability that this person has. Apple measures
// another one than the others, and the two cannot be compared.
func hrv(latest map[string]int) string {
	a, okA := latest["hrv_rmssd"]
	b, okB := latest["hrv_sdnn"]
	if okB && (!okA || b > a) {
		return "hrv_sdnn"
	}
	return "hrv_rmssd"
}

// heart

func heartPage(q query, form url.Values) (any, error) {
	l, err := q.load(form, "resting_heart_rate", "heart_rate", "hrv_rmssd", "hrv_sdnn", "vo2_max", "blood_pressure_systolic", "blood_pressure_diastolic")
	if err != nil {
		return nil, err
	}
	variability := l.line(hrv(l.latest))
	if variability != nil {
		variability.Title = "Heart rate variability"
	}
	d := l.page(l.line("resting_heart_rate"), variability, l.heartRange(), l.bloodPressure(), l.line("vo2_max"))
	d.Day, err = q.lastHours()
	return d, err
}

func (l loaded) heartRange() *chart {
	const name = "heart_rate"
	p := l.plot(metrics[name], "range")
	p.Title, p.RangeName = "Lowest and highest pulse", "Lowest to highest"
	p.Low, p.High = l.each(l.daily[name], true, lowest), l.each(l.daily[name], true, highest)
	p.Series = []series{{"Average", "mark", l.values(name)}}
	return l.finish(p, name)
}

func (l loaded) bloodPressure() *chart {
	upper, lower := l.values("blood_pressure_systolic"), l.values("blood_pressure_diastolic")
	for i := range upper {
		if missing(upper[i]) || missing(lower[i]) {
			upper[i], lower[i] = none, none
		}
	}
	m := metrics["blood_pressure_systolic"]
	p := l.plot(m, "range")
	p.Title, p.RangeName, p.Low, p.High = "Blood pressure", "Lower to upper value", lower, upper
	p.Gap = l.usualGap("blood_pressure_systolic")
	if l.Weekly {
		p.Gap = max(2, p.Gap/7)
	}
	c := p.draw()
	if c == nil {
		return nil
	}
	from := l.first()
	c.Headline = &headline{m.plain(mean(m.part(l.daily["blood_pressure_systolic"], from, 0))) + " / " +
		m.plain(mean(m.part(l.daily["blood_pressure_diastolic"], from, 0))), m.Unit, "on average"}
	return c
}

// lastHours is the pulse of the last 24 hours. It returns nil without data.
func (q query) lastHours() (*chart, error) {
	rows, _ := q.tx.Query(q.ctx, `SELECT 23 - extract(epoch FROM date_trunc('hour', now()) - date_trunc('hour', c.hour_at))::int / 3600, c.avg, c.min, c.max
		FROM combined_hour c WHERE c.metric = 'heart_rate' AND c.hour_at > date_trunc('hour', now()) - interval '23 hours 59 minutes' AND c.hour_at <= now()`)
	p := plot{Title: "Pulse in the last 24 hours", Hue: "heart", Kind: "range", RangeName: "Lowest to highest", First: "Hour",
		Format: metrics["heart_rate"].format, Unit: " bpm", Axis: short, Span: 40, Series: []series{{"Average", "mark", nil}}}
	now := time.Now().Truncate(time.Hour).In(q.zone)
	average := make([]float64, 24)
	p.Low, p.High = make([]float64, 24), make([]float64, 24)
	for i := range 24 {
		average[i], p.Low[i], p.High[i] = none, none, none
		at := now.Add(time.Duration(i-23) * time.Hour)
		p.Slots = append(p.Slots, slot{Label: at.Format("Mon 15:04")})
		if at.Hour()%6 == 0 {
			p.Ticks = append(p.Ticks, tick{i, at.Format("15:04")})
		}
	}
	var i int
	var avg, low, high float64
	if _, err := pgx.ForEachRow(rows, []any{&i, &avg, &low, &high}, func() error {
		if i >= 0 && i < 24 {
			average[i], p.Low[i], p.High[i] = avg, low, high
		}
		return nil
	}); err != nil {
		return nil, err
	}
	p.Series[0].Values = average
	c := p.draw()
	if c == nil {
		return nil, nil
	}
	least, most := math.Inf(1), math.Inf(-1)
	for i := range 24 {
		if !missing(p.Low[i]) {
			least, most = min(least, p.Low[i]), max(most, p.High[i])
		}
	}
	c.Headline = &headline{number(least, 0) + " to " + number(most, 0), "bpm", "lowest and highest"}
	return c, nil
}

// sleep

type nightView struct {
	When, Asleep, From, To string
	Lanes                  []box
	Legend                 []legendTime
	Shares                 []box
	Text                   string
}

type legendTime struct{ Class, Text, Time string }

// The kinds of sleep from the bottom of a stack to its top. "sleeping" is sleep of an unknown kind.
var stageNames = []legend{{"deep", "Deep"}, {"light", "Light"}, {"sleeping", "Asleep"}, {"rem", "REM"}, {"awake", "Awake"}}

func stageClass(stage string) string {
	switch stage {
	case "awake_in_bed", "out_of_bed":
		return "awake"
	case "deep", "light", "rem", "sleeping", "awake":
		return stage
	}
	return ""
}

// night describes the longest sleep that ended on a day.
func (q query) night(list []session, day int) (*nightView, error) {
	var s *session
	for i := range list {
		if list[i].Day == day && (s == nil || list[i].minutes() > s.minutes()) {
			s = &list[i]
		}
	}
	if s == nil {
		return nil, nil
	}
	n := &nightView{When: q.nightName(day), From: s.From.Format("15:04"), To: s.To.Format("15:04")}
	sum, asleep := map[string]float64{}, 0.0
	total := 0.0
	for name, m := range s.Stages {
		if c := stageClass(name); c != "" {
			sum[c] += m
			total += m
			if c != "awake" {
				asleep += m
			}
		}
	}
	if asleep == 0 {
		asleep = s.minutes()
		if v, ok := s.Totals["asleep_s"]; ok {
			asleep = v / 60
		}
	}
	n.Asleep = duration(asleep)
	var words []string
	at := 0.0
	for _, l := range stageNames {
		if m := sum[l.Class]; m > 0 {
			n.Legend = append(n.Legend, legendTime{l.Class, l.Text, duration(m)})
			n.Shares = append(n.Shares, box{X: percent(at / total), Width: percent(m / total), Class: l.Class})
			at += m
			words = append(words, l.Text+" "+duration(m))
		}
	}
	n.Text = "Sleep from " + n.From + " to " + n.To + ". " + strings.Join(words, ", ") + "."
	parts, err := q.stages(s.ID)
	if err != nil {
		return nil, err
	}
	lane := map[string]string{"awake": "0", "rem": "26", "light": "52", "sleeping": "52", "deep": "78"}
	for _, p := range parts {
		if c := stageClass(p.Stage); c != "" && s.minutes() > 0 {
			n.Lanes = append(n.Lanes, box{X: percent(p.From / s.minutes()), Width: percent(p.Minutes / s.minutes()), Y: lane[c], Class: c})
		}
	}
	return n, nil
}

func (q query) nightName(day int) string {
	if day == 0 {
		return "Last night"
	}
	return "Night to " + q.date(day).Format("Monday, 2 January")
}

func sleepPage(q query, form url.Values) (any, error) {
	l, err := q.load(form, "sleep_duration", "sleep_score")
	if err != nil {
		return nil, err
	}
	nights, err := q.nights(l.first(), 0)
	if err != nil {
		return nil, err
	}
	target := 0.0
	var regular, week *float64
	err = q.tx.QueryRow(q.ctx, `SELECT coalesce((SELECT (result->>'target_min')::float8 FROM insight WHERE name = 'sleep_target' ORDER BY day DESC LIMIT 1), 0),
		(SELECT (result->>'index')::float8 FROM insight WHERE name = 'sleep_regularity' AND subject = 'sleep' AND day > $1::date - 4 ORDER BY day DESC LIMIT 1),
		(SELECT (result->>'week_difference_min')::float8 FROM insight WHERE name = 'sleep_target' AND subject = 'sleep' AND day > $1::date - 4 ORDER BY day DESC LIMIT 1)`,
		q.today).Scan(&target, &regular, &week)
	if err != nil {
		return nil, err
	}
	d := l.page(l.asleep(nights, target), l.bedtimes(nights), l.line("sleep_score"))
	if day, ok := l.latest["sleep_duration"]; ok {
		last := nights
		if day < l.first() {
			if last, err = q.nights(day, day); err != nil {
				return nil, err
			}
		}
		if d.Night, err = q.night(last, day); err != nil {
			return nil, err
		}
	}
	if week != nil {
		text := "less than your target of "
		if *week >= 0 {
			text = "more than your target of "
		}
		d.Figures = append(d.Figures, headline{duration(*week), "", text + duration(target) + ", on average over 7 nights"})
	}
	if regular != nil {
		d.Figures = append(d.Figures, headline{number(max(*regular, 0), 0), "of 100", "regularity: how alike your sleep times were in the last 4 weeks"})
	}
	return d, nil
}

// asleep stacks the stages of each night. Nights without stages have one plain part.
func (l loaded) asleep(nights []session, target float64) *chart {
	const name = "sleep_duration"
	parts := map[string]days{"deep": {}, "light": {}, "rem": {}, "sleeping": {}}
	for day, total := range l.daily[name] {
		sum, sums := 0.0, map[string]float64{}
		for _, s := range nights {
			if s.Day != day {
				continue
			}
			for stage, m := range s.Stages {
				if c := stageClass(stage); c != "" && c != "awake" {
					sums[c] += m
					sum += m
				}
			}
		}
		for class := range parts {
			// Every day needs a value for the average of a week. The parts always add up to
			// the time that the summary shows, whatever a source counts twice.
			v := 0.0
			if sum > 0 {
				v = sums[class] / sum * total.Value
			} else if class == "sleeping" {
				v = total.Value
			}
			parts[class][day] = figure{Value: v}
		}
	}
	p := l.plot(metrics[name], "bars")
	p.Target, p.TargetName = target, "Target"
	for _, s := range stageNames {
		if s.Class == "awake" {
			continue
		}
		values := l.each(parts[s.Class], true, mean)
		if all(values, func(v float64) bool { return missing(v) || v == 0 }) {
			continue
		}
		p.Series = append(p.Series, series{s.Text, s.Class, values})
	}
	if len(p.Series) == 0 {
		return nil
	}
	if len(p.Series) == 1 {
		p.Series[0].Name = l.column(metrics[name].Name)
		p.Series[0].Class = "s1"
	}
	return l.finish(p, name)
}

// bedtimes shows when each main sleep began and ended, in minutes from midnight.
func (l loaded) bedtimes(nights []session) *chart {
	times := days{}
	longest := map[int]float64{}
	for _, s := range nights {
		if s.minutes() < 180 || s.minutes() <= longest[s.Day] {
			continue // a nap is no night
		}
		longest[s.Day] = s.minutes()
		midnight := time.Date(s.To.Year(), s.To.Month(), s.To.Day(), 0, 0, 0, 0, time.UTC)
		times[s.Day] = figure{Min: s.From.Sub(midnight).Minutes(), Max: s.To.Sub(midnight).Minutes()}
	}
	// The average of a week, not its earliest and latest time.
	from := l.each(times, true, func(f []figure) float64 { return average(f, func(x figure) float64 { return x.Min }) })
	to := l.each(times, true, func(f []figure) float64 { return average(f, func(x figure) float64 { return x.Max }) })
	p := l.plot(metrics["sleep_duration"], "range")
	p.Title, p.Low, p.High, p.RangeName, p.Down = "Bed and wake times", from, to, "Asleep between", true
	p.Format, p.Axis, p.Steps = clock, func(v, _ float64) string { return clock(v) }, []float64{60, 120, 180, 240, 360}
	c := p.draw()
	if c == nil {
		return nil
	}
	var in []figure
	for _, f := range times {
		in = append(in, f)
	}
	c.Headline = &headline{clock(average(in, func(x figure) float64 { return x.Min })) + " to " +
		clock(average(in, func(x figure) float64 { return x.Max })), "", "on average"}
	return c
}

func average(in []figure, f func(figure) float64) float64 {
	sum := 0.0
	for _, x := range in {
		sum += f(x)
	}
	return sum / float64(len(in))
}

// activity

type workoutList struct {
	Rows         []workoutRow
	Total        int
	Newer, Older string
	First, Last  int
}

type workoutRow struct {
	Address, Icon, Name, When, Time, Distance, Pulse string
}

const workoutsPerPage = 15

func activityPage(q query, form url.Values) (any, error) {
	l, err := q.load(form, "steps", "distance", "active_energy", "moderate_activity", "vigorous_activity", "workout_duration", "floors")
	if err != nil {
		return nil, err
	}
	load, err := l.trainingLoad()
	if err != nil {
		return nil, err
	}
	charts := []*chart{l.bars("steps"), l.active(), l.workoutTime(), load, l.bars("active_energy")}
	// Distance says the same as steps, so it only stands in for them.
	if charts[0] == nil {
		charts[0] = l.bars("distance")
	}
	d := l.page(charts...)
	list, err := q.workouts(l.first(), 0)
	if err != nil {
		return nil, err
	}
	d.Any = d.Any || len(list) > 0
	skip, err := strconv.Atoi(form.Get("skip"))
	if err != nil || skip < 0 || skip >= len(list) {
		skip = 0
	}
	shown := list[skip:min(skip+workoutsPerPage, len(list))]
	if err := q.addTotals(shown); err != nil {
		return nil, err
	}
	d.Workouts = &workoutList{Total: len(list), First: skip + 1, Last: skip + len(shown)}
	link := func(skip int) string { return fmt.Sprintf("?days=%d&skip=%d#workouts", l.Days, skip) }
	if skip > 0 {
		d.Workouts.Newer = link(max(skip-workoutsPerPage, 0))
	}
	if skip+len(shown) < len(list) {
		d.Workouts.Older = link(skip + workoutsPerPage)
	}
	for _, s := range shown {
		r := workoutRow{Address: fmt.Sprintf("/activity/%d", s.ID), Icon: activityIcon(s.Activity), Name: activityName(s.Activity),
			When: s.From.Format("Mon 2 Jan, 15:04"), Time: duration(s.minutes())}
		if l.Weekly {
			r.When = s.From.Format("Mon 2 Jan 2006")
		}
		if v := s.Totals["distance_m"]; v > 0 {
			r.Distance = kilometres(v)
		}
		if v := s.Totals["avg_hr"]; v > 0 {
			r.Pulse = number(v, 0) + " bpm"
		}
		d.Workouts.Rows = append(d.Workouts.Rows, r)
	}
	return d, nil
}

func (l loaded) active() *chart {
	moderate, vigorous := l.values("moderate_activity"), l.values("vigorous_activity")
	if all(moderate, missing) && all(vigorous, missing) {
		return nil
	}
	p := l.plot(metrics["moderate_activity"], "bars")
	p.Title = "Active minutes"
	p.Axis = short
	p.Series = []series{{"Moderate", "s2", moderate}, {"Vigorous", "s1", vigorous}}
	c := p.draw()
	if c == nil {
		return nil
	}
	sum := days{}
	for _, name := range []string{"moderate_activity", "vigorous_activity"} {
		for day, f := range l.daily[name] {
			sum[day] = figure{Value: sum[day].Value + f.Value}
		}
	}
	if in := metrics["moderate_activity"].part(sum, l.first(), 0); len(in) > 0 {
		c.Headline = &headline{duration(mean(in)), "", "a day on average"}
	}
	return c
}

// workoutTime is a sum, because a day without a workout is a day of rest and not missing.
func (l loaded) workoutTime() *chart {
	const name = "workout_duration"
	sum, n := 0.0, 0
	for _, f := range metrics[name].part(l.daily[name], l.first(), 0) {
		sum += f.Value
		n++
	}
	if today, ok := l.daily[name][0]; ok {
		sum += today.Value
		n++
	}
	if n == 0 {
		return nil
	}
	p := l.plot(metrics[name], "bars")
	values := l.each(l.daily[name], true, func(in []figure) float64 { return mean(in) * float64(len(in)) })
	for i, v := range values {
		if missing(v) {
			values[i] = 0
		}
	}
	p.Series = []series{{"Workout time", "s1", values}}
	p.Steps = append(slices.Clone(p.Steps), 240, 480)
	c := p.draw()
	c.Headline = &headline{duration(sum), "", "on " + plural(n, "day") + " with a workout"}
	return c
}

// trainingLoad has one bar per full week. Without a maximum heart rate there is none.
func (l loaded) trainingLoad() (*chart, error) {
	if l.Days < 30 {
		return nil, nil
	}
	rows, _ := l.tx.Query(l.ctx, `SELECT day - $1::date, (result->>'load')::float8 FROM insight
		WHERE name = 'training_load' AND subject = 'week' AND day > $2::date - 7 AND result ? 'load' ORDER BY day`, l.today, l.date(l.first()))
	loads := map[int]float64{}
	var day int
	var v float64
	if _, err := pgx.ForEachRow(rows, []any{&day, &v}, func() error {
		loads[day] = v
		return nil
	}); err != nil || len(loads) == 0 {
		return nil, err
	}
	monday := -(int(l.today.Weekday())+6)%7 - 7 // of the last full week
	p := plot{Title: "Training load", Hue: "activity", Kind: "bars", First: "Week", Axis: short, Format: func(v float64) string { return number(v, 0) }}
	weeks := (-l.first()-1)/7 + 1
	values := []float64{}
	last := none
	for k := range weeks {
		day := monday - 7*(weeks-1-k)
		p.Slots = append(p.Slots, slot{Label: "Week of " + l.date(day).Format("2 Jan 2006")})
		v, ok := loads[day]
		if !ok {
			v = none
		}
		last = v
		values = append(values, v)
		if d := l.date(day); weeks <= 5 || weeks <= 13 && (weeks-1-k)%4 == 0 || weeks > 13 && d.Day() <= 7 && d.Month()%2 == 1 {
			text := d.Format("2 Jan")
			if weeks > 13 {
				text = d.Format("Jan")
			}
			p.Ticks = append(p.Ticks, tick{k, text})
		}
	}
	p.Series = []series{{"Training load", "s1", values}}
	c := p.draw()
	if c == nil {
		return nil, nil
	}
	if !missing(last) {
		c.Headline = &headline{number(last, 0), "points", "in the last full week"}
	}
	c.Notes = []string{"Minutes in each pulse zone, where harder zones count more. Compare your own weeks, not people."}
	return c, nil
}

func kilometres(m float64) string {
	if m < 10000 {
		return number(m/1000, 2) + " km"
	}
	return number(m/1000, 1) + " km"
}

func activityName(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "_", " "))
	if s == "" || s == "unknown" {
		return "Workout"
	}
	return capital(strings.ToLower(s))
}

func capital(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[size:]
}

func activityIcon(s string) string {
	for _, i := range []struct{ part, icon string }{{"run", "run"}, {"walk", "run"}, {"hik", "run"}, {"cycl", "bike"}, {"bik", "bike"}, {"strength", "weights"}, {"weight", "weights"}, {"swim", "wave"}} {
		if strings.Contains(strings.ToLower(s), i.part) {
			return i.icon
		}
	}
	return "activity"
}

type workoutView struct {
	Name, Icon, When, Device string
	Figures                  []headline
	Charts                   []*chart
	Zones                    []zone
	MaxHR                    int
	HasPulse                 bool
}

type zone struct{ Name, Range, Time, Width string }

func (a *app) workoutPage(w http.ResponseWriter, r *http.Request, v visitor) error {
	var found workout
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	ok := err == nil
	if ok {
		err := a.in(r.Context(), v, func(tx pgx.Tx) (err error) {
			found, ok, err = newQuery(r.Context(), tx, v).workout(id)
			return err
		})
		if err != nil {
			return err
		}
	}
	if !ok {
		return a.render(w, http.StatusNotFound, view{Title: "Not found", Page: "error", Visitor: &v, Error: "There is no such workout."})
	}
	d := found.view()
	return a.render(w, http.StatusOK, view{Title: d.Name, Page: "workout", Visitor: &v, Data: d})
}

func (w workout) view() workoutView {
	v := workoutView{Name: activityName(w.Activity), Icon: activityIcon(w.Activity), Device: w.Device, MaxHR: w.MaxHR,
		When: w.From.Format("Monday, 2 January 2006, 15:04") + " to " + w.To.Format("15:04")}
	v.Figures = []headline{{duration(w.minutes()), "", "Time"}}
	add := func(value, unit, text string) { v.Figures = append(v.Figures, headline{value, unit, text}) }
	if m := w.Totals["distance_m"]; m > 0 {
		add(strings.TrimSuffix(kilometres(m), " km"), "km", "Distance")
		if w.minutes() > 0 {
			if activityIcon(w.Activity) == "run" {
				seconds := int(math.Round(w.minutes() * 60 / (m / 1000)))
				add(fmt.Sprintf("%d:%02d", seconds/60, seconds%60), "min/km", "Average pace")
			} else {
				add(number(m/1000/(w.minutes()/60), 1), "km/h", "Average speed")
			}
		}
	}
	for _, t := range []struct{ key, unit, text string }{{"avg_hr", "bpm", "Average pulse"}, {"max_hr", "bpm", "Highest pulse"},
		{"energy_kcal", "kcal", "Energy"}, {"elevation_gain_m", "m", "Climbed"}} {
		if n := w.Totals[t.key]; n > 0 {
			add(number(n, 0), t.unit, t.text)
		}
	}
	pulse := w.curve("Pulse", "bpm", 0, 40, func(p moment) *float64 {
		if p.HR != nil && (*p.HR < 25 || *p.HR > 250) {
			return nil // a loose strap, left out of the insights as well
		}
		return p.HR
	}, 1)
	v.HasPulse = pulse != nil
	v.Charts = slices.DeleteFunc([]*chart{pulse, w.curve("Speed", "km/h", 1, 6, func(p moment) *float64 { return p.Speed }, 3.6),
		w.curve("Height", "m", 0, 30, func(p moment) *float64 { return p.Alt }, 1)}, func(c *chart) bool { return c == nil })
	most := slices.Max(append([]float64{0.1}, w.Zones...))
	for i, m := range w.Zones {
		z := zone{Name: fmt.Sprintf("Zone %d", i+1), Time: duration(m), Width: percent(m / most),
			Range: fmt.Sprintf("%d to %d bpm", ceilPart(w.MaxHR, 50+10*i), ceilPart(w.MaxHR, 60+10*i)-1)}
		if i == 4 {
			z.Range = fmt.Sprintf("from %d bpm", ceilPart(w.MaxHR, 90))
		}
		v.Zones = append(v.Zones, z)
	}
	slices.Reverse(v.Zones)
	return v
}

// ceilPart is the first whole pulse in a zone.
func ceilPart(limit, part int) int { return (limit*part + 99) / 100 }

// curve averages the points of a workout to a few hundred. Pauses stay gaps.
func (w workout) curve(title, unit string, digits int, span float64, get func(moment) *float64, factor float64) *chart {
	length := w.End.Sub(w.Start).Seconds()
	if length <= 0 {
		return nil
	}
	step := 300.0
	for _, s := range []float64{5, 10, 15, 30, 60, 120} {
		if length/s <= 200 {
			step = s
			break
		}
	}
	n := int(math.Ceil(length / step))
	if n > 2000 {
		return nil // days long, so more likely a mistake than a workout
	}
	sum, count := make([]float64, n), make([]float64, n)
	last := -1
	for _, p := range w.Points {
		v, i := get(p), int(*p.T/step)
		if v == nil || i >= n {
			continue
		}
		sum[i] += *v * factor
		count[i]++
		// Watches that record only changes leave slots empty in between. Up to two minutes
		// the value still counts, as in the insights.
		if last >= 0 && float64(i-last)*step <= 120 {
			for k := last + 1; k < i; k++ {
				sum[k], count[k] = sum[last]/count[last], 1
			}
		}
		last = i
	}
	p := plot{Title: title, Hue: "activity", Kind: "line", First: "Time", Span: span, Axis: short,
		Format: func(v float64) string { return number(v, digits) + " " + unit }}
	values := make([]float64, n)
	for i := range n {
		values[i] = none
		if count[i] > 0 {
			values[i] = sum[i] / count[i]
		}
		at := int(float64(i) * step)
		label := fmt.Sprintf("%d:%02d min", at/60, at%60)
		if length >= 3600 {
			label = fmt.Sprintf("%d:%02d:%02d", at/3600, at/60%60, at%60)
		}
		p.Slots = append(p.Slots, slot{Label: label})
	}
	if title == "Pulse" {
		p.Hue = "heart"
	}
	// Four to six labels, whatever the length.
	every := 5.0
	for _, m := range []float64{5, 10, 15, 20, 30, 60, 120, 240} {
		if every = m; length/60/m <= 6 {
			break
		}
	}
	for m := 0.0; m*60 < length*0.95; m += every {
		p.Ticks = append(p.Ticks, tick{int(m * 60 / step), number(m, 0)})
	}
	p.Ticks[len(p.Ticks)-1].Text += " min"
	p.Series = []series{{title, "s1", values}}
	return p.draw()
}

// body

func bodyPage(q query, form url.Values) (any, error) {
	big := []string{"weight", "body_fat", "muscle_mass", "lean_mass"}
	small := []string{"body_water", "oxygen_saturation", "respiratory_rate", "stress", "body_battery", "hydration", "body_temperature", "skin_temperature_change", "blood_glucose"}
	l, err := q.load(form, slices.Concat(big, small)...)
	if err != nil {
		return nil, err
	}
	d := l.page(l.line("weight"), l.line("body_fat"))
	// Both say nearly the same.
	if c := l.line("muscle_mass"); c != nil {
		d.Charts = append(d.Charts, c)
	} else if c := l.line("lean_mass"); c != nil {
		d.Charts = append(d.Charts, c)
	}
	for _, name := range small {
		if day, ok := l.latest[name]; ok && day >= l.first() {
			d.Cards = append(d.Cards, l.card(name, day))
		}
	}
	if len(d.Cards) > 0 {
		t := cardTable{Title: "These values as a table", First: "Day"}
		if l.Weekly {
			t.First = "Week"
		}
		d.Table = t.fill(l.Slots, d.Cards)
	}
	return d, nil
}

// card is a small view of one metric: the latest value and how it compares.
type card struct {
	Name, Icon, Hue, Address string
	Value, Unit, When        string
	Lines                    []string
	Direction                string // "up" or "down" outside of the normal range
	Spark                    *chart
	Since, Until             string // the days at the ends of the small chart
	Night                    *nightView

	values []float64
	m      metric
}

type cardTable struct {
	Title   string
	First   string
	Columns []string
	Rows    []tableRow
}

// fill puts the values behind the small lines of all cards into one table.
func (t cardTable) fill(slots []slot, cards []card) *cardTable {
	for _, c := range cards {
		t.Columns = append(t.Columns, c.Name)
	}
	for i := len(slots) - 1; i >= 0; i-- {
		r := tableRow{Label: slots[i].Label}
		for _, c := range cards {
			text := "–"
			if v := c.values[i]; !missing(v) {
				text = c.m.format(v)
			}
			r.Cells = append(r.Cells, text)
		}
		t.Rows = append(t.Rows, r)
	}
	return &t
}

func (l loaded) card(name string, day int) card {
	m := metrics[name]
	f := l.daily[name][day]
	c := card{Name: m.Name, Icon: m.Icon, Hue: m.Page, Address: "/" + m.Page, Value: m.plain(f.Value), Unit: m.Unit, m: m.raw()}
	c.Since, c.Until = l.Slots[0].Label, l.Slots[len(l.Slots)-1].Label
	c.When = capital(l.dayName(day))
	c.values = l.values(name)
	u, ok := l.normal[name][day]
	if !ok {
		u, ok = l.normal[name][day-1] // today has no range of its own yet
	}
	switch {
	case !ok:
	case u.Missing > 0:
		c.Lines = append(c.Lines, "Your normal range needs "+plural(u.Missing, "more day")+".")
	case name == "weight":
		if m.plain(f.Value) == m.plain(u.Median) {
			c.Lines = append(c.Lines, "As usual in the last 30 days")
		} else {
			c.Lines = append(c.Lines, m.difference(f.Value, u.Median)+" the usual "+m.format(u.Median))
		}
	case day == 0 && m.growing():
		c.Lines = append(c.Lines, "Usually "+m.plain(u.Low)+" to "+m.format(u.High)+" a day")
	default:
		c.Lines = append(c.Lines, "Usually "+m.plain(u.Low)+" to "+m.format(u.High))
		if f.Value > u.High {
			c.Direction = "up"
		} else if f.Value < u.Low {
			c.Direction = "down"
		}
	}
	if day == 0 && m.growing() {
		c.When = "Today so far"
	}
	kind := "line"
	if m.Total {
		kind = "bars"
	}
	p := l.plot(m.raw(), kind)
	p.Height, p.Ticks = sparkHeight, nil
	p.Series = []series{{m.Name, "s1", c.values}}
	if m.Sparse {
		p.Kind, p.Gap, p.Series = "dots", l.usualGap(name), l.smoothed(name)
	} else if kind == "line" && ok && u.Missing == 0 {
		p.Low, p.High = l.band(name)
	}
	c.Spark = p.draw()
	return c
}

func (q query) dayName(day int) string {
	switch {
	case day == 0:
		return "today"
	case day == -1:
		return "yesterday"
	case q.date(day).Year() != q.today.Year() && day < -180:
		return q.date(day).Format("2 January 2006")
	case day > -7:
		return q.date(day).Format("Monday")
	}
	return q.date(day).Format("Mon 2 January")
}

// today

type todayView struct {
	Date     string
	Problems []string
	Cards    []card
	Table    *cardTable
	Worth    []hint
	Compared bool // enough data to find something unusual
	Empty    bool
	Waiting  bool
}

type hint struct{ Hue, Icon, Address, Title, Text string }

const todayDays = 14

func todayPage(q query, _ url.Values) (any, error) {
	d := todayView{Date: q.today.Format("Monday, 2 January")}
	some, waiting, err := q.state()
	if err != nil {
		return nil, err
	}
	if d.Problems, err = q.problems(); err != nil {
		return nil, err
	}
	if !some {
		d.Empty, d.Waiting = true, waiting
		return d, nil
	}
	latest, err := q.latest("sleep_duration", "resting_heart_rate", "hrv_rmssd", "hrv_sdnn", "steps", "weight")
	if err != nil {
		return nil, err
	}
	names := []string{"sleep_duration", "resting_heart_rate", hrv(latest), "steps", "weight"}
	l := loaded{query: q, latest: latest}
	for k := range todayDays {
		day := k - todayDays + 1
		l.from = append(l.from, day)
		l.Slots = append(l.Slots, slot{Label: q.date(day).Format("Mon 2 Jan"), Today: day == 0, Partial: day == 0})
	}
	if l.daily, err = q.daily(1-todayDays, 0, names...); err != nil {
		return nil, err
	}
	if l.normal, err = q.normal(-todayDays, 0, names...); err != nil {
		return nil, err
	}
	for _, name := range names {
		day, ok := latest[name]
		if !ok {
			continue
		}
		if day < 1-todayDays { // older than the small line
			old, err := q.daily(day, day, name)
			if err != nil {
				return nil, err
			}
			l.daily[name][day] = old[name][day]
		}
		c := l.card(name, day)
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
		case name == "steps" && day == 0:
			if v := l.daily[name].value(-1); !missing(v) {
				c.Lines = append([]string{"Yesterday " + metrics[name].plain(v)}, c.Lines...)
			}
		}
		d.Cards = append(d.Cards, c)
	}
	if len(d.Cards) > 0 {
		d.Table = cardTable{Title: "The last 14 days as a table", First: "Day"}.fill(l.Slots, d.Cards)
	}
	d.Worth, d.Compared, err = q.worth()
	return d, err
}

// What to mention, the most telling first. Of the metrics that move together, such as steps
// and distance, one is enough.
var worthOrder = [][]string{
	{"sleep_duration"}, {"resting_heart_rate"}, {"hrv_rmssd", "hrv_sdnn"},
	{"steps", "active_energy", "distance"}, {"respiratory_rate"}, {"oxygen_saturation"}, {"body_temperature", "skin_temperature_change"},
	{"stress", "body_battery"}, {"weight", "body_fat", "muscle_mass", "lean_mass"}, {"blood_pressure_systolic", "blood_pressure_diastolic"},
}

const worthDays, worthMost = 7, 5

func (q query) worth() ([]hint, bool, error) {
	days, err := q.unusual(-worthDays)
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
				m := metrics[name]
				word := " lower than usual"
				if u.High {
					word = " higher than usual"
				}
				when := q.dayName(u.Day)
				if u.Day < -1 {
					when = "on " + when
				}
				out = append(out, hint{m.Page, m.Icon, "/" + m.Page, m.Name + word,
					m.format(u.Value) + " " + when + ". On most days it is around " + m.format(u.Median) + "."})
				break metric
			}
		}
	}
	for _, group := range worthOrder {
		for _, name := range group {
			if t, ok := trends[name]; ok {
				m := metrics[name]
				out = append(out, hint{m.Page, m.Icon, "/" + m.Page + "?days=90", m.Name, m.trend(t)})
				break
			}
		}
	}
	var compared bool
	err = q.tx.QueryRow(q.ctx, `SELECT EXISTS (SELECT FROM insight WHERE name = 'normal_range' AND day > $1::date - 14 AND result->'days_30' ? 'low')`, q.today).Scan(&compared)
	return out[:min(len(out), worthMost)], compared, err
}
