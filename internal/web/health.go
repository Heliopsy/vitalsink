package web

import (
	"cmp"
	"fmt"
	"maps"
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
	a.page("GET "+mapPath, a.mapPage)
	a.page("GET "+streetPath, a.streetFile)
	a.page("GET "+everPath, a.everPage)
	a.page("GET "+weekPath, a.weekPage)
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
		offerShare(page, r.URL.Query(), data)
		name, keep := title, ""
		if d, ok := data.(todayView); ok && d.Past {
			name = d.Date
		}
		if d, ok := data.(*details); ok {
			keep = d.Period.Keep()
		}
		return a.render(w, http.StatusOK, view{Title: name, Page: page, Visitor: &v, Keep: keep, Data: data})
	})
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
func (q query) part(m metric, d days, from, to int) []figure {
	var out []figure
	for day := from; day <= to; day++ {
		if f, ok := d[day]; ok && !q.unfinished(m, day) {
			out = append(out, f)
		}
	}
	return out
}

// growing reports whether the figure of today is not final. The sleep of today is over.
func (m metric) growing() bool { return m.Total && m.Page != "sleep" }

// details is a page with a period switch.
type details struct {
	Say    string // the sentence at the top, empty with too little data
	Period period
	Past   bool   // the period is over
	Main   *chart // the one that matters most
	Charts []*chart
	Cards  []card
	Table  *cardTable
	Any    bool   // data exists, maybe outside of the period
	Hint   string // why something that people look for is not here

	Night    *nightView // sleep
	Regular  string
	Calendar *calendar // activity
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
	any    bool // data exists, maybe outside of the period
}

func (q query) load(form url.Values, names ...string) (l loaded, err error) {
	if l.query, l.period, l.any, err = q.period(form, names...); err != nil {
		return l, err
	}
	q = l.query // from here on, day 0 is the last one of the period
	from := l.first()
	// The sentence at the top is about the last two weeks, whatever the period is.
	if l.daily, err = q.daily(min(2*from-1, -14), 0, names...); err != nil {
		return l, err
	}
	if l.normal, err = q.normal(min(from, -14), 0, names...); err != nil {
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
	m, from := l.show.metric(name), l.first()
	now, before := l.part(m, l.daily[name], from, 0), l.part(m, l.daily[name], 2*from-1, from-1)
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
		h.Text += ", " + m.difference(mean(now), mean(before)) + " the " + l.Name + " before"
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
	return m.gap(now, before) + " " + word
}

// gap is the size of a difference. It comes from the rounded values, so that the sum is right
// for who checks it.
func (m metric) gap(now, before float64) string {
	p := math.Pow10(m.Digits)
	diff := math.Abs(math.Round(m.shown(now)*p)-math.Round(m.shown(before)*p)) / p
	if m.minutes() {
		return duration(diff)
	}
	return number(diff, m.Digits)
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
	if l.grouped() {
		p.First = capital(l.Unit)
	}
	return p
}

func (l loaded) values(name string) []float64 {
	m := l.show.metric(name)
	out := l.each(l.daily[name], !l.grouped() || !l.unfinished(m, 0), mean)
	for i := range out {
		out[i] = m.shown(out[i]) // no data stays no data
	}
	return out
}

// raw is for charts whose values were already converted.
func (m metric) raw() metric {
	m.Divide, m.Add = 0, 0
	return m
}

func (l loaded) notes(name string) []string {
	if t, ok := l.trends[name]; ok {
		return []string{l.show.metric(name).trend(t)}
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
	m := l.show.metric(name).raw()
	p := l.plot(m, "bars")
	p.Series = []series{{l.column(m.Name), "s1", l.values(name)}}
	return l.finish(p, name)
}

// column names a figure in the table. In a long period it is an average.
func (l loaded) column(name string) string {
	if l.grouped() {
		return name + ", average a day"
	}
	return name
}

func (l loaded) line(name string) *chart {
	m := l.show.metric(name).raw()
	if m.Sparse && !l.grouped() {
		return l.dots(name)
	}
	p := l.plot(m, "line")
	p.Series = []series{{m.Name, "s1", l.values(name)}}
	if m.Sparse {
		p.Gap = l.usualGap(name)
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
	m, lows, highs := l.show.metric(name), days{}, days{}
	for day, u := range l.normal[name] {
		if !missing(u.Low) {
			lows[day], highs[day] = figure{Value: m.shown(u.Low)}, figure{Value: m.shown(u.High)}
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
	p := l.plot(l.show.metric(name).raw(), "dots")
	p.Gap, p.Series = l.usualGap(name), l.smoothed(name)
	return l.finish(p, name)
}

func (l loaded) smoothed(name string) []series {
	m, values := l.show.metric(name), l.values(name)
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
	// With a value every few days the average would be a row of loose dashes.
	// A break about every two weeks is fine, that can be a holiday.
	pieces := 0
	for i, v := range smooth {
		if !missing(v) && (i == 0 || missing(smooth[i-1])) {
			pieces++
		}
	}
	if pieces == 0 || pieces > 1+len(smooth)/14 {
		return []series{{m.Name, "s1", values}}
	}
	return []series{{m.Name, "pale", values}, {"7-day average", "s2", smooth}}
}

// usualGap is how many slots without a measurement are worth a mark: three times what is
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
	gap := 3 * (last - first) / (n - 1)
	switch l.Unit {
	case "week":
		return max(2, gap/7)
	case "month":
		return max(2, gap/30)
	}
	return max(3, gap)
}

func all(v []float64, is func(float64) bool) bool {
	return !slices.ContainsFunc(v, func(x float64) bool { return !is(x) })
}

func (l loaded) page(charts ...*chart) *details {
	return &details{Period: l.period, Past: l.past, Charts: slices.DeleteFunc(charts, func(c *chart) bool { return c == nil }), Any: l.any}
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
	l, err := q.load(form, "resting_heart_rate", "heart_rate", "hrv_rmssd", "hrv_sdnn", "vo2_max", "vo2_max_cycling", "vo2_max_rowing", "blood_pressure_systolic", "blood_pressure_diastolic",
		"fitness_age", "hrv_week", "hrv_range_low", "hrv_range_high")
	if err != nil {
		return nil, err
	}
	variability := l.line(hrv(l.latest))
	if variability != nil {
		variability.Title = "Heart rate variability"
	}
	d := l.page(l.line("resting_heart_rate"), variability, l.weekHRV(), l.heartRange(), l.bloodPressure(),
		l.line("vo2_max"), l.line("vo2_max_cycling"), l.line("vo2_max_rowing"), l.fitnessAge())
	if l.past {
		return d, nil // the rest is about the present
	}
	d.Say = glue(sayPulse(l.daily["resting_heart_rate"], l.normal["resting_heart_rate"]))
	if d.Hint, err = l.noVO2Max(); err != nil {
		return nil, err
	}
	d.Main, err = l.lastHours()
	return d, err
}

// noVO2Max says why there is no VO2 max in the period, for people whose Garmin was asked for it.
func (l loaded) noVO2Max() (string, error) {
	last, ok := 0, false
	for _, name := range []string{"vo2_max", "vo2_max_cycling", "vo2_max_rowing"} {
		if day, found := l.latest[name]; found && (!ok || day > last) {
			last, ok = day, true
		}
	}
	if ok && last >= l.first() {
		return "", nil
	}
	if ok {
		return "VO2 max: the last value is from " + l.show.date(l.date(last)) + ", before this period.", nil
	}
	var asked bool
	err := l.tx.QueryRow(l.ctx, "SELECT EXISTS (SELECT FROM garmin_kind WHERE kind = 'vo2-max' AND (asked_at IS NOT NULL OR problem IS NOT NULL))").Scan(&asked)
	if err != nil || !asked {
		return "", err
	}
	return "No VO2 max yet. Garmin has none for you so far. It needs a run or brisk walk outdoors, or a ride with a power meter, of at least 15 minutes with a pulse of 70% or more of your maximum. Not every watch estimates it.", nil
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
	c := p.draw()
	if c == nil {
		return nil
	}
	from := l.first()
	c.Headline = &headline{m.plain(mean(l.part(m, l.daily["blood_pressure_systolic"], from, 0))) + " / " +
		m.plain(mean(l.part(m, l.daily["blood_pressure_diastolic"], from, 0))), m.Unit, "on average"}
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
		p.Slots = append(p.Slots, slot{Label: shortWeekday(at) + " " + q.show.time(at)})
		if at.Hour()%6 == 0 {
			p.Ticks = append(p.Ticks, tick{i, q.show.hour(at)})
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
	Lanes                  []lane // from awake down to deep
	Timed                  bool   // the lanes show when, not only how much
	Hours                  []axisLabel
	Date                   string // for a shared picture
	Share                  *offer
}

type lane struct {
	Class, Name, Time string
	Parts             []box
}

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
	n := &nightView{When: q.nightName(day), From: q.show.time(s.From), To: q.show.time(s.To), Date: q.show.longDate(q.date(day))}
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
	parts, err := q.stages(s.ID)
	if err != nil {
		return nil, err
	}
	length := s.minutes()
	n.Timed = len(parts) > 0 && length > 0
	for _, l := range slices.Backward(stageNames) {
		if sum[l.Class] <= 0 {
			continue
		}
		row := lane{Class: l.Class, Name: l.Text, Time: duration(sum[l.Class])}
		if !n.Timed {
			row.Parts = []box{{X: "0", Width: percent(sum[l.Class] / total)}}
		}
		for _, p := range parts {
			if n.Timed && stageClass(p.Stage) == l.Class {
				row.Parts = append(row.Parts, box{X: percent(p.From / length), Width: percent(p.Minutes / length)})
			}
		}
		n.Lanes = append(n.Lanes, row)
	}
	if n.Timed {
		// Whole hours of the clock, only a few.
		every := 1
		if length > 240 {
			every = 2
		}
		for at := s.From.Truncate(time.Hour).Add(time.Hour); at.Before(s.To); at = at.Add(time.Hour) {
			if x := at.Sub(s.From).Minutes() / length; at.Hour()%every == 0 && x > 0.05 && x < 0.95 {
				n.Hours = append(n.Hours, axisLabel{percent(x), "middle", q.show.hour(at)})
			}
		}
	}
	return n, nil
}

func (q query) nightName(day int) string {
	if day == 0 && !q.past {
		return "Last night"
	}
	return "Night to " + weekday(q.date(day)) + ", " + q.show.longDay(q.date(day))
}

func sleepPage(q query, form url.Values) (any, error) {
	l, err := q.load(form, "sleep_duration", "sleep_score", "sleep_need")
	if err != nil {
		return nil, err
	}
	q = l.query
	nights, err := q.nights(l.first(), 0)
	if err != nil {
		return nil, err
	}
	target := 0.0 // stays so if the insight is off
	var regular, week *float64
	err = q.tx.QueryRow(q.ctx, `SELECT coalesce((SELECT (result->>'target_min')::float8 FROM insight WHERE name = 'sleep_target' ORDER BY day DESC LIMIT 1), 0),
		(SELECT (result->>'index')::float8 FROM insight WHERE name = 'sleep_regularity' AND subject = 'sleep' AND day BETWEEN $1::date - 3 AND $1 ORDER BY day DESC LIMIT 1),
		(SELECT (result->>'week_difference_min')::float8 FROM insight WHERE name = 'sleep_target' AND subject = 'sleep' AND day > $1::date - 4 ORDER BY day DESC LIMIT 1)`,
		q.today).Scan(&target, &regular, &week)
	if err != nil {
		return nil, err
	}
	d := l.page(l.asleep(nights, target), l.sleepNeed(), l.bedtimes(nights), l.line("sleep_score"))
	// The last night, but for a period that is over only one that belongs to it.
	if day, ok := l.latest["sleep_duration"]; ok && (!l.past || day >= l.first()) {
		last := nights
		if day < l.first() {
			if last, err = q.nights(day, day); err != nil {
				return nil, err
			}
		}
		if d.Night, err = q.night(last, day); err != nil {
			return nil, err
		}
		if d.Night != nil && l.past {
			d.Night.When = "Night to " + weekday(l.date(day)) + ", " + l.show.longDate(l.date(day))
		}
	}
	if !l.past {
		d.Say = glue(sayTarget(week))
		if d.Say == "" {
			d.Say = glue(sayNights(l.daily["sleep_duration"]))
		}
	}
	if regular != nil {
		d.Regular = number(max(*regular, 0), 0)
	}
	return d, nil
}

// asleep stacks the stages of each night. Nights without stages have one plain part.
func (l loaded) asleep(nights []session, target float64) *chart {
	const name = "sleep_duration"
	ended := map[int][]session{}
	for _, s := range nights {
		ended[s.Day] = append(ended[s.Day], s)
	}
	parts := map[string]days{"deep": {}, "light": {}, "rem": {}, "sleeping": {}}
	for day, total := range l.daily[name] {
		sum, sums := 0.0, map[string]float64{}
		for _, s := range ended[day] {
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
	p.Format, p.Axis, p.Steps = l.show.clock, func(v, _ float64) string { return l.show.hour(sinceMidnight(v)) }, []float64{60, 120, 180, 240, 360}
	c := p.draw()
	if c == nil {
		return nil
	}
	var in []figure
	for _, f := range times {
		in = append(in, f)
	}
	c.Headline = &headline{l.show.clock(average(in, func(x figure) float64 { return x.Min })) + " to " +
		l.show.clock(average(in, func(x figure) float64 { return x.Max })), "", "on average"}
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
	Sports       []sportChoice // empty if there is nothing to choose
	Name, Sum    string        // of the chosen sport
	Rows         []workoutRow
	Total        int
	Newer, Older string
	First, Last  int
}

type workoutRow struct {
	Address, Icon, Name, When, Time, Distance, Pulse string
}

type sportChoice struct {
	choice
	Count int
}

const workoutsPerPage = 15

func activityPage(q query, form url.Values) (any, error) {
	small := []string{"recovery_time", "race_time_5k", "race_time_10k", "race_time_half_marathon", "race_time_marathon", "heat_acclimation", "resting_energy", "total_energy"}
	l, err := q.load(form, slices.Concat(small, []string{"steps", "distance", "active_energy", "moderate_activity", "vigorous_activity", "workout_duration", "floors",
		"step_goal", "intensity_goal", "sedentary_time", "readiness_score", "training_load", "endurance_score"})...)
	if err != nil {
		return nil, err
	}
	q = l.query
	load, err := l.trainingLoad()
	if err != nil {
		return nil, err
	}
	own, err := l.ownSteps()
	if err != nil {
		return nil, err
	}
	charts := []*chart{l.steps(own), l.active(), load, l.readiness(), l.acuteLoad(), l.endurance(), l.bars("active_energy"), l.sitting()}
	// Distance says the same as steps, so it only stands in for them.
	if charts[0] == nil {
		charts[0] = l.bars("distance")
	}
	d := l.page(charts...)
	l.also(d, small)
	all, err := q.workouts(min(l.first(), -7), 0)
	if err != nil {
		return nil, err
	}
	if !l.past {
		d.Say = glue(saySteps(l.daily["steps"], trainedDays(all, -7, -1)))
	}
	list := slices.DeleteFunc(all, func(s session) bool { return s.Day < l.first() })
	d.Any = d.Any || len(list) > 0
	d.Calendar = l.calendar(list)
	d.Workouts = &workoutList{}
	list = l.chooseSport(d.Workouts, list, form.Get("sport"))
	d.Period = l.period // its addresses keep the sport
	skip, err := strconv.Atoi(form.Get("skip"))
	if err != nil || skip < 0 || skip >= len(list) {
		skip = 0
	}
	shown := list[skip:min(skip+workoutsPerPage, len(list))]
	d.Workouts.Total, d.Workouts.First, d.Workouts.Last = len(list), skip+1, skip+len(shown)
	link := func(skip int) string { return l.Address(l.chosen) + fmt.Sprintf("&skip=%d#workouts", skip) }
	if skip > 0 {
		d.Workouts.Newer = link(max(skip-workoutsPerPage, 0))
	}
	if skip+len(shown) < len(list) {
		d.Workouts.Older = link(skip + workoutsPerPage)
	}
	when := func(t time.Time) string { return shortWeekday(t) + " " + l.show.day(t) + ", " + l.show.time(t) }
	if l.grouped() || l.past {
		when = func(t time.Time) string { return shortWeekday(t) + " " + l.show.date(t) }
	}
	d.Workouts.Rows, err = q.workoutRows(shown, when)
	return d, err
}

// chooseSport offers the sports of the period, the most frequent first, and returns the
// workouts of the chosen one. A sport that nobody did in the period stays chosen, so that the
// choice survives a look at another period.
func (l *loaded) chooseSport(w *workoutList, list []session, chosen string) []session {
	count := map[string]int{}
	for _, s := range list {
		count[activityName(s.Activity)]++
	}
	names := slices.SortedFunc(maps.Keys(count), func(a, b string) int {
		return cmp.Or(cmp.Compare(count[b], count[a]), cmp.Compare(a, b))
	})
	if chosen != "" && len(chosen) <= 60 {
		chosen = activityName(chosen)
		if count[chosen] == 0 {
			names = append(names, chosen)
		}
		l.Sport, w.Name = strings.ToLower(chosen), chosen
	}
	if len(names) < 2 && w.Name == "" {
		return list
	}
	address := func(sport string) string {
		p := l.period
		p.Sport = strings.ToLower(sport)
		return p.Address(p.chosen) + "#workouts"
	}
	w.Sports = []sportChoice{{choice{address(""), "All", w.Name == ""}, len(list)}}
	for _, n := range names {
		w.Sports = append(w.Sports, sportChoice{choice{address(n), n, n == w.Name}, count[n]})
	}
	if w.Name == "" {
		return list
	}
	list = slices.DeleteFunc(list, func(s session) bool { return activityName(s.Activity) != w.Name })
	if len(list) > 0 {
		sum := 0.0
		for _, s := range list {
			sum += s.minutes()
		}
		w.Sum = plural(len(list), "workout") + ", " + duration(sum) + " in all"
	}
	return list
}

// workoutRows reads the totals of a few workouts and describes them.
func (q query) workoutRows(list []session, when func(time.Time) string) ([]workoutRow, error) {
	if len(list) == 0 {
		return nil, nil
	}
	if err := q.addTotals(list); err != nil {
		return nil, err
	}
	var out []workoutRow
	for _, s := range list {
		r := workoutRow{Address: fmt.Sprintf("/activity/%d", s.ID), Icon: activityIcon(s.Activity), Name: activityName(s.Activity),
			When: when(s.From), Time: duration(s.minutes())}
		if v := s.Totals["distance_m"]; v > 0 {
			value, unit := q.show.distance(v)
			r.Distance = value + " " + unit
		}
		if v := s.Totals["avg_hr"]; v > 0 {
			r.Pulse = number(v, 0) + " bpm"
		}
		out = append(out, r)
	}
	return out, nil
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
	if in := l.part(metrics["moderate_activity"], sum, l.first(), 0); len(in) > 0 {
		c.Headline = &headline{duration(mean(in)), "", "a day on average"}
	}
	c.Notes = append(c.Notes, l.activityGoal()...)
	return c
}

// trainingLoad has one bar per full week that ended in the period. Without a maximum heart
// rate there is none.
func (l loaded) trainingLoad() (*chart, error) {
	if l.Days < 28 {
		return nil, nil
	}
	rows, _ := l.tx.Query(l.ctx, `SELECT day - $1::date + 6, (result->>'load')::float8 FROM insight
		WHERE name = 'training_load' AND subject = 'week' AND day BETWEEN $2::date - 6 AND $1::date - 6 AND result ? 'load'`, l.today, l.date(l.first()))
	loads := days{} // by the Sunday on which the week ends
	var day int
	var v float64
	if _, err := pgx.ForEachRow(rows, []any{&day, &v}, func() error {
		loads[day] = figure{Value: v}
		return nil
	}); err != nil || len(loads) == 0 {
		return nil, err
	}
	// These weeks are stored and always start on Monday. The one of today is not over.
	last := -sinceMonday(l.today) - 1
	if l.past {
		last = -sinceMonday(l.date(1))
	}
	p := plot{Title: "Training load", Hue: "activity", Kind: "bars", Axis: short, Format: func(v float64) string { return number(v, 0) }}
	name, values := p.Title, []float64{}
	if l.Unit == "month" {
		p.Slots, p.Ticks, p.First = l.Slots, l.Ticks, "Month"
		name, values = name+", average a week", l.each(loads, true, mean)
	} else {
		p.First = "Week"
		weeks := (last-l.first())/7 + 1
		for k := range weeks {
			sunday := last - 7*(weeks-1-k)
			d := l.date(sunday - 6)
			p.Slots = append(p.Slots, slot{Label: "Week of " + l.show.date(d)})
			values = append(values, loads.value(sunday))
			text := ""
			if weeks > 13 {
				text = monthTick(d, l.Days)
			} else if weeks <= 5 || (weeks-1-k)%4 == 0 {
				text = l.show.day(d)
			}
			if text != "" {
				p.Ticks = append(p.Ticks, tick{k, text})
			}
		}
	}
	p.Series = []series{{name, "s1", values}}
	c := p.draw()
	if c == nil {
		return nil, nil
	}
	if v := loads.value(last); !missing(v) {
		c.Headline = &headline{number(v, 0), "points", "in the last full week"}
		if l.past {
			c.Headline.Text = "in the week of " + l.show.longDate(l.date(last-6))
		}
	}
	c.Notes = []string{"Minutes in each pulse zone, where harder zones count more. Compare your own weeks, not people."}
	return c, nil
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
	Say, Day                 string // the sentence, and the address of its day
	Figures                  []headline
	Main                     *chart
	Charts                   []*chart
	Zones                    []zone
	MaxHR                    int
	HasPulse                 bool
	PulseFrom                string // another device that measured it
	Track                    *trackView
	Share                    *offer
}

type zone struct{ Name, Range, Time, Width string }

func (a *app) workoutPage(w http.ResponseWriter, r *http.Request, v visitor) error {
	var found workout
	var rest []place
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	ok := err == nil
	if ok {
		err := a.in(r.Context(), v, func(tx pgx.Tx) (err error) {
			q := newQuery(r.Context(), tx, v)
			if found, ok, err = q.workout(id); err == nil && ok {
				rest, err = q.places(id)
			}
			return err
		})
		if err != nil {
			return err
		}
	}
	if !ok {
		return a.render(w, http.StatusNotFound, view{Title: "Not found", Page: "error", Visitor: &v, Error: "There is no such workout."})
	}
	d := found.view(v.show)
	d.Track = found.track(v.show, r.URL.Query().Get("colour"), rest, a.streets())
	offerShare("workout", url.Values{"id": {r.PathValue("id")}}, &d)
	d.Day = "/?day=" + found.From.Format(time.DateOnly)
	return a.render(w, http.StatusOK, view{Title: d.Name, Page: "workout", Visitor: &v, Data: d})
}

func (w workout) view(show region) workoutView {
	unit, unitName := show.long()
	up, upName := show.height()
	v := workoutView{Name: activityName(w.Activity), Icon: activityIcon(w.Activity), Device: w.Device, PulseFrom: w.Pulse, MaxHR: w.MaxHR,
		When: weekday(w.From) + ", " + show.longDate(w.From) + ", " + show.time(w.From) + " to " + show.time(w.To)}
	v.Figures = []headline{{duration(w.minutes()), "", "Time"}}
	add := func(value, unit, text string) { v.Figures = append(v.Figures, headline{value, unit, text}) }
	if m := w.Totals["distance_m"]; m > 0 {
		value, name := show.distance(m)
		add(value, name, "Distance")
		if w.minutes() > 0 {
			if activityIcon(w.Activity) == "run" {
				seconds := int(math.Round(w.minutes() * 60 / (m / unit)))
				add(fmt.Sprintf("%d:%02d", seconds/60, seconds%60), "min/"+unitName, "Average pace")
			} else {
				add(number(m/unit/(w.minutes()/60), 1), show.speed(), "Average speed")
			}
		}
	}
	for _, t := range []struct {
		key, unit, text string
		divide          float64
	}{{"avg_hr", "bpm", "Average pulse", 1}, {"max_hr", "bpm", "Highest pulse", 1},
		{"energy_kcal", "kcal", "Energy", 1}, {"elevation_gain_m", upName, "Climbed", up}} {
		if n := w.Totals[t.key]; n > 0 {
			add(number(n/t.divide, 0), t.unit, t.text)
		}
	}
	pulse := w.curve("Pulse", "bpm", 0, 40, func(p moment) *float64 {
		if p.HR != nil && (*p.HR < 25 || *p.HR > 250) {
			return nil // a loose strap, left out of the insights as well
		}
		return p.HR
	}, 1)
	v.HasPulse = pulse != nil
	v.Charts = slices.DeleteFunc([]*chart{w.curve("Speed", show.speed(), 1, 6000/unit, func(p moment) *float64 { return p.Speed }, 3600/unit),
		w.curve("Height", upName, 0, 30/up, func(p moment) *float64 { return p.Alt }, 1/up)}, func(c *chart) bool { return c == nil })
	v.Say = glue(w.say(show))
	if v.Main = pulse; pulse == nil && len(v.Charts) > 0 {
		v.Main, v.Charts = v.Charts[0], v.Charts[1:]
	}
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
	p := plot{Title: title, Hue: "activity", Kind: "line", First: "Time", Span: span, Unit: " " + unit, Axis: short,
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
	small := []string{"body_water", "oxygen_saturation", "respiratory_rate", "stress", "body_battery", "hydration", "body_temperature", "skin_temperature_change", "blood_glucose", "bmi", "bone_mass", "height"}
	garmin := []string{"body_battery_highest", "body_battery_lowest", "body_battery_wake", "stress_rest", "stress_low", "stress_medium", "stress_high"}
	l, err := q.load(form, slices.Concat(big, small, garmin)...)
	if err != nil {
		return nil, err
	}
	d := l.page(l.line("weight"), l.bodyBattery(), l.stressParts(), l.line("body_fat"))
	// Both say nearly the same.
	if c := l.line("muscle_mass"); c != nil {
		d.Charts = append(d.Charts, c)
	} else if c := l.line("lean_mass"); c != nil {
		d.Charts = append(d.Charts, c)
	}
	l.also(d, small)
	day, ok := l.latest["weight"]
	if ok && day > -7 && !l.past {
		d.Say = glue(sayWeight(l.show.metric("weight"), l.daily["weight"][day].Value, l.normal["weight"], l.trends["weight"]))
	}
	if len(d.Charts) > 0 {
		d.Main, d.Charts = d.Charts[0], d.Charts[1:]
	}
	if d.Main != nil && ok && l.trends["weight"] != 0 && day > -7 {
		d.Main.Notes = nil // the sentence says the same
	}
	return d, nil
}

// also adds small cards below the charts, for what was measured in the period.
func (l loaded) also(d *details, names []string) {
	for _, name := range names {
		if day, ok := l.latest[name]; ok && day >= l.first() {
			d.Cards = append(d.Cards, l.card(name, day))
		}
	}
	if len(d.Cards) > 0 {
		t := cardTable{Title: "These values as a table", First: capital(l.Unit)}
		d.Table = t.fill(l.Slots, d.Cards)
	}
}

const soFar = "Today so far"

// card is a small view of one metric: the latest value and how it compares.
type card struct {
	Name, Icon, Hue, Address string
	Value, Unit, When        string
	Lines                    []string
	Direction                string // "up" or "down" outside of the normal range
	Spark                    *chart
	Night                    *nightView
	Date                     string // for a shared picture
	Share                    *offer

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
	m := l.show.metric(name)
	f := l.daily[name][day]
	c := card{Name: m.Name, Icon: m.Icon, Hue: m.Page, Address: "/" + m.Page, Value: m.plain(f.Value), Unit: m.Unit, m: m.raw()}
	c.When, c.Date = capital(l.dayName(day)), l.show.longDate(l.date(day))
	c.values = l.values(name)
	u, ok := l.normal[name][day]
	if !ok && day == 0 && !l.past {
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
	case l.unfinished(m, day):
		c.Lines = append(c.Lines, "Usually "+m.plain(u.Low)+" to "+m.format(u.High)+" a day")
	default:
		c.Lines = append(c.Lines, "Usually "+m.plain(u.Low)+" to "+m.format(u.High))
		if f.Value > u.High {
			c.Direction = "up"
		} else if f.Value < u.Low {
			c.Direction = "down"
		}
	}
	if l.unfinished(m, day) {
		c.When = soFar
	} else if day == 0 && l.Days == 0 {
		c.When = "" // the page of a day says which one it is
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
	case q.past && day > -7:
		return weekday(q.date(day)) + ", " + q.show.longDay(q.date(day))
	case day == 0:
		return "today"
	case day == -1:
		return "yesterday"
	case q.date(day).Year() != q.today.Year() && day < -180, q.past:
		return q.show.longDate(q.date(day))
	case day > -7:
		return weekday(q.date(day))
	}
	return shortWeekday(q.date(day)) + " " + q.show.longDay(q.date(day))
}
