package web

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/summary"
)

const (
	comparePath = "/compare"
	// More lines than this cannot be told apart. The table has all of them.
	maxLines = 4
	// Fewer common days say more about the days than about the devices.
	minCommon = 3
)

func (a *app) compareRoutes() {
	a.page("GET "+comparePath, func(w http.ResponseWriter, r *http.Request, v visitor) error {
		var d compareView
		if err := a.in(r.Context(), v, func(tx pgx.Tx) (err error) {
			d, err = loadCompare(newQuery(r.Context(), tx, v), v.Name, r.URL.Query())
			return err
		}); err != nil {
			return err
		}
		return a.render(w, http.StatusOK, view{Title: "Compare devices", Page: "compare", Visitor: &v, Data: d})
	})
}

type compareView struct {
	Say     string
	Metrics []choice
	Metric  string // as in the address
	Title   string
	Period  comparePeriod
	Main    *chart // one line per source
	Gaps    *chart // how far the others are from the first
	First   string
	Rows    []compared
	Notes   []string
}

// comparePeriod keeps the metric in the links of the switch.
type comparePeriod struct {
	period
	metric string
}

func (p comparePeriod) Choices() []choice {
	out := p.period.Choices()
	for i := range out {
		out[i].Address = "?metric=" + url.QueryEscape(p.metric) + "&" + out[i].Address[1:]
	}
	return out
}

// compared is one source beside the first one.
type compared struct {
	Class, Name string
	Days        string // with data
	Common      int    // days on which the first source has data too
	Average     string // of the common days
	FirstOne    string // average of the first source on the same days
	Difference  string
	Most        string // the largest difference
	MostDay     string
	Address     string
}

// measured is one source with its days.
type measured struct {
	Name, Class string
	days
}

// compareTitle names a metric where no page around it helps.
func compareTitle(name string) string {
	switch name {
	case "hrv_rmssd", "hrv_sdnn", "moderate_activity", "vigorous_activity":
		return metricTitle(name)
	}
	return metrics[name].Name
}

// severalSources lists the metrics that more than one source measured.
func severalSources(ctx context.Context, tx pgx.Tx) ([]string, error) {
	rows, _ := tx.Query(ctx, `SELECT m.name FROM metric m JOIN source s ON EXISTS (
			SELECT FROM summary y WHERE y.tenant_id = s.tenant_id AND y.metric_id = m.id AND y.source_id = s.id AND y.hour_at IS NULL)
		GROUP BY m.name HAVING count(*) > 1`)
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	names = slices.DeleteFunc(names, func(n string) bool { return metrics[n].Name == "" })
	pages := []string{"activity", "sleep", "heart", "body"}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(slices.Index(pages, metrics[a].Page), slices.Index(pages, metrics[b].Page)), cmp.Compare(compareTitle(a), compareTitle(b)))
	})
	return names, err
}

func loadCompare(q query, person string, form url.Values) (d compareView, err error) {
	names, err := severalSources(q.ctx, q.tx)
	if err != nil || len(names) == 0 {
		return d, err
	}
	d.Metric = names[0]
	if slices.Contains(names, "steps") {
		d.Metric = "steps"
	}
	if n := form.Get("metric"); slices.Contains(names, n) {
		d.Metric = n
	}
	p := q.period(form)
	d.Period, d.Title = comparePeriod{p, d.Metric}, compareTitle(d.Metric)
	for _, n := range names {
		d.Metrics = append(d.Metrics, choice{fmt.Sprintf("?metric=%s&days=%d", url.QueryEscape(n), p.Days), compareTitle(n), n == d.Metric})
	}

	list, err := q.perSource(person, d.Metric, p.first())
	if err != nil {
		return d, err
	}
	m := q.show.metric(d.Metric)
	d.Notes = compareNotes(d.Metric, m)
	if len(list) == 0 {
		return d, nil
	}
	l := loaded{query: q, period: p}
	lines := list[:min(len(list), maxLines)]
	main := l.plot(m.raw(), "line")
	main.Title = d.Title
	for _, s := range lines {
		main.Series = append(main.Series, series{s.Name, s.Class, l.shown(s.days, m.shown)})
	}
	d.Main = main.draw()
	if len(list) > maxLines {
		d.Notes = append(d.Notes, fmt.Sprintf("The chart shows the first %d of %d sources. The table has all of them.", maxLines, len(list)))
	}

	first := list[0]
	d.First = first.Name
	gaps := l.plot(m.raw(), "line")
	gaps.Title, gaps.Zero, gaps.Unit = "Difference to "+first.Name, true, ""
	gaps.Format = func(v float64) string { return signed(m.raw(), v) }
	for i, s := range list {
		row := compared{Class: s.Class, Name: s.Name, Days: fmt.Sprintf("%d of %d", len(s.days), q.complete(p.first(), m))}
		if i > 0 {
			between := s.compare(first, &row, q, m)
			if i < maxLines && len(between) > 0 {
				gaps.Series = append(gaps.Series, series{s.Name, s.Class, l.shown(between, m.size)})
			}
			if copies(s.days, first.days, m) {
				d.Notes = append(d.Notes, s.Name+" and "+first.Name+" have exactly the same values on almost every day. Probably one app hands them on to the other, so this is one measurement and not two.")
			}
			if d.Say == "" {
				d.Say = sayCompared(m, s, first)
			}
		}
		d.Rows = append(d.Rows, row)
	}
	if len(gaps.Series) > 0 {
		// The scale also goes below zero, so its longest number can be at either end.
		low, high, _ := gaps.limits()
		gaps.Axis = func(v, _ float64) string { return m.axis(v, max(high, -low)) }
		d.Gaps = gaps.draw()
	}
	return d, nil
}

// complete is how many days of the period can have data.
func (q query) complete(first int, m metric) int {
	if m.growing() {
		return -first
	}
	return 1 - first
}

// perSource returns the days of each source that measured something in the period, in the
// order in which they count. The first one is the one that the other pages show. Today is
// left out if it still grows: a phone and a watch rarely sent at the same minute.
func (q query) perSource(person, name string, from int) ([]measured, error) {
	to := 0
	if metrics[name].growing() {
		to = -1
	}
	rows, _ := q.tx.Query(q.ctx, `SELECT s.source_id, s.day - $1::date, CASE WHEN m.kind = 'total' THEN s.sum ELSE s.avg END
		FROM summary s JOIN metric m ON m.id = s.metric_id
		WHERE m.name = $2 AND s.hour_at IS NULL AND s.day BETWEEN $3::date AND $4::date`, q.today, name, q.date(from), q.date(to))
	found := map[int64]days{}
	var source int64
	var day int
	var v float64
	if _, err := pgx.ForEachRow(rows, []any{&source, &day, &v}, func() error {
		if found[source] == nil {
			found[source] = days{}
		}
		found[source][day] = figure{Value: v, Min: v, Max: v}
		return nil
	}); err != nil {
		return nil, err
	}
	order, err := summary.Order(q.ctx, q.tx, person, name)
	if err != nil {
		return nil, err
	}
	var out []measured
	for _, s := range order {
		if d := found[s.ID]; d != nil {
			class := ""
			if len(out) < maxLines {
				class = fmt.Sprintf("a%d", len(out)+1)
			}
			out = append(out, measured{sourceTitle(s), class, d})
		}
	}
	return out, nil
}

// shown calculates the figure of each slot and converts it for the person.
func (l loaded) shown(d days, convert func(float64) float64) []float64 {
	out := l.each(d, true, mean)
	for i := range out {
		out[i] = convert(out[i])
	}
	return out
}

// common returns the figures of both on the days on which both have one.
func (s measured) common(first measured) (own, other []figure) {
	for day, f := range s.days {
		if o, ok := first.days[day]; ok {
			own, other = append(own, f), append(other, o)
		}
	}
	return own, other
}

// compare fills in the row and returns the difference of each common day.
func (s measured) compare(first measured, row *compared, q query, m metric) days {
	own, other := s.common(first)
	row.Common = len(own)
	if len(own) == 0 {
		return nil
	}
	a, b := mean(own), mean(other)
	row.Average, row.FirstOne = m.format(a), m.format(b)
	row.Difference = signed(m, a-b)
	if m.Total && b > 0 && m.plain(a) != m.plain(b) {
		row.Difference += fmt.Sprintf(" (%s%%)", number(math.Abs(a-b)/b*100, 0))
	}
	out, most := days{}, 0
	for day, f := range s.days {
		o, ok := first.days[day]
		if !ok {
			continue
		}
		v := f.Value - o.Value
		out[day] = figure{Value: v, Min: v, Max: v}
		// The later one of two equal days, so that the page does not change by itself.
		if len(out) == 1 || math.Abs(v) > math.Abs(out[most].Value) || math.Abs(v) == math.Abs(out[most].Value) && day > most {
			most = day
		}
	}
	if m.plainSize(out[most].Value) != m.plainSize(0) {
		row.Most, row.MostDay, row.Address = signed(m, out[most].Value), q.show.day(q.date(most)), dayAddress(q.date(most))
	}
	return out
}

// plainSize writes the size of a difference without its unit.
func (m metric) plainSize(v float64) string {
	if m.minutes() {
		return duration(v)
	}
	return number(math.Abs(m.size(v)), m.Digits)
}

// signed writes a difference with its sign.
func signed(m metric, v float64) string {
	text := m.plainSize(v)
	if text == m.plainSize(0) {
		return text + m.ending()
	}
	if v < 0 {
		return "−" + text + m.ending()
	}
	return "+" + text + m.ending()
}

// copies reports whether two sources hold the same measurement. Only for totals: two watches
// can well agree on a pulse of 57, but not on 8,413 steps day after day.
func copies(a, b days, m metric) bool {
	common, same := 0, 0
	for day, f := range a {
		if o, ok := b[day]; ok && m.Total && f.Value > 0 {
			common++
			if math.Abs(f.Value-o.Value) < 1e-6 {
				same++
			}
		}
	}
	return common >= minCommon && 10*same >= 9*common
}

// sayCompared puts the average difference of two sources into words. It does not say which
// one is right, because nobody knows.
func sayCompared(m metric, s, first measured) string {
	own, other := s.common(first)
	if len(own) < minCommon {
		return ""
	}
	a, b := mean(own), mean(other)
	if m.plainSize(a-b) == m.plainSize(0) {
		return s.Name + " and " + first.Name + " measure the same on average."
	}
	word := "more"
	if a < b {
		word = "less"
	}
	amount, when := m.plainSize(a-b)+m.ending()+" "+word, ""
	if m.Total && m.Unit == "" && !m.minutes() {
		if a < b {
			word = "fewer"
		}
		amount = m.plainSize(a-b) + " " + word + " " + strings.ToLower(m.Name)
	}
	if m.Total {
		when = " a day"
		if m.Page == "sleep" {
			when = " a night"
		}
	}
	return fmt.Sprintf("%s measures %s%s than %s.", s.Name, amount, when, first.Name)
}

func compareNotes(name string, m metric) []string {
	switch name {
	case "hrv_rmssd", "hrv_sdnn":
		return []string{"HRV is measured in two ways. Apple uses SDNN, most others RMSSD. Their numbers cannot be compared, so each has a page of its own."}
	case "sleep_score", "stress", "body_battery":
		return []string{"Every maker calculates this figure with a formula of its own. A difference does not mean that one device measures worse."}
	}
	if m.Total {
		return []string{"A device that you wore for a part of the day only counts what it saw, so a difference can also mean that it lay on the table."}
	}
	return nil
}
