package web

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// period is what people choose above the charts: the last days or their own dates. It ends at
// day 0 of the query, which is moved back for a period that is over.
type period struct {
	Days           int
	Unit           string // what one mark in the charts stands for: day, week or month
	Slots          []slot
	Ticks          []tick
	Title, Range   string // head the charts, so that it is clear what the switch changes
	Name           string // for texts such as "the 30 days before"
	Correction     string // what was wrong with the dates in the address
	Hint           string // where to look if there is no data
	From, To, Last string // for the form. Last is today
	Own            bool   // chosen by dates
	Earlier, Later string // addresses of the periods beside this one
	Metric         string // only on the page that compares sources, kept in every address
	By             string // the chosen step of the charts, empty for automatic
	Sport          string // the chosen sport of the list of workouts, kept in every address

	chosen string // as in the address, such as "days=90"
	from   []int  // first day of each slot. The last one ends on day 0
}

const (
	usualPeriod = "days=30"
	// More marks than this would be thinner than a line on a phone.
	mostDays  = 92      // a quarter
	mostWeeks = 2 * 366 // days that are shown in weeks
	// mostMarks is the limit for a person who wants finer steps. A year of days fits.
	mostMarks = 400
	// longest is the limit of one page, about 20 years.
	longest = 7305
)

type quickPeriod struct {
	days int // 0 for all
	text string
}

var quickPeriods = []quickPeriod{{7, "7 days"}, {30, "30 days"}, {90, "90 days"}, {365, "1 year"}, {0, "All"}}

func quickAddress(days int) string {
	if days == 0 {
		return "days=all"
	}
	return "days=" + strconv.Itoa(days)
}

// dates are the first and last day of a period, counted from today.
type dates struct {
	from, to   int
	chosen     string // the quick choice, empty for own dates
	correction string
}

// readDates never fails, because an address can be typed or old. first is the first day with data.
func (q query) readDates(form url.Values, first int) dates {
	usual := dates{from: -29, chosen: usualPeriod}
	from, to := form.Get("from"), form.Get("to")
	if from == "" && to == "" {
		for _, p := range quickPeriods {
			if quickAddress(p.days) != "days="+form.Get("days") {
				continue
			}
			d := dates{from: 1 - p.days, chosen: quickAddress(p.days)}
			if p.days == 0 {
				d.from = min(first, 0)
				d.limit(q)
			}
			return d
		}
		return usual
	}
	instead := func(why string) dates {
		usual.correction = why + " These are the last 30 days."
		return usual
	}
	d := dates{}
	for _, x := range []struct {
		text string
		day  *int
	}{{from, &d.from}, {to, &d.to}} {
		if x.text == "" {
			continue
		}
		t, err := time.Parse(time.DateOnly, x.text)
		if err != nil {
			return instead("There is no such date.")
		}
		// Not Sub, which cannot count more than 292 years.
		*x.day = int((t.Unix() - q.today.Unix()) / 86400)
	}
	if from != "" && to != "" && d.from > d.to {
		d.from, d.to = d.to, d.from
		d.correction = "The first day was after the last one, so both were swapped."
	}
	if from != "" && d.from > 0 {
		return instead("This period has not begun yet.")
	}
	if q.date(d.to).Year() < 1970 {
		return instead("There is no data from before 1970.")
	}
	if d.to > 0 {
		d.to = 0
		d.correction = strings.TrimSpace(d.correction + " The period ends today, because later days have no data yet.")
	}
	if from == "" {
		d.from = d.to - 29
	}
	d.limit(q)
	return d
}

func (d *dates) limit(q query) {
	if d.to-d.from < longest {
		return
	}
	d.from = d.to - longest + 1
	d.correction = strings.TrimSpace(d.correction + " One page can show 20 years, so the period begins on " + stop(q.show.longDate(q.date(d.from))))
}

// period reads the period from the address, and moves the query so that it ends on day 0.
// The names are the metrics of the page. It also reports whether they have any data.
func (q query) period(form url.Values, names ...string) (query, period, bool, error) {
	first, found, err := q.earliest(names...)
	if err != nil {
		return q, period{}, false, err
	}
	if !found {
		first = -29
	}
	d := q.readDates(form, first)
	n := d.to - d.from + 1
	p := period{Days: n, By: form.Get("by"), Own: d.chosen == "", Correction: d.correction, chosen: d.chosen, Last: q.date(0).Format(time.DateOnly),
		From: q.date(d.from).Format(time.DateOnly), To: q.date(d.to).Format(time.DateOnly)}
	if p.Own {
		p.chosen = ownDates(q.date(d.from), q.date(d.to))
	}
	if found && first < d.from {
		p.Earlier = ownDates(q.date(d.from-n), q.date(d.to-n))
	}
	if d.to < 0 {
		to := min(d.to+n, 0)
		p.Later = ownDates(q.date(to-n+1), q.date(to))
		if to == 0 && slices.ContainsFunc(quickPeriods, func(x quickPeriod) bool { return x.days == n }) {
			p.Later = quickAddress(n)
		}
	}
	p.Hint = "Try a longer one."
	if found && first > d.to {
		p.Hint = "The first data for this page is from " + stop(q.show.longDate(q.date(first)))
	} else if p.Own {
		p.Hint = "Try other dates."
	}
	q.today, q.past = q.date(d.to), d.to < 0
	if !slices.Contains(stepNames, p.By) {
		p.By = ""
	}
	p.slots(q, d.from-d.to)
	if err := q.noteSlots(p); err != nil {
		return q, p, found, err
	}
	p.name(q)
	return q, p, found, nil
}

func ownDates(from, to time.Time) string {
	return "from=" + from.Format(time.DateOnly) + "&to=" + to.Format(time.DateOnly)
}

// slots divides the days into marks. The first and the last week or month can be cut off,
// because own dates count exactly.
func (p *period) slots(q query, from int) {
	p.Unit = "day"
	if p.Days > mostWeeks {
		p.Unit = "month"
	} else if p.Days > mostDays {
		p.Unit = "week"
	}
	if slices.Contains(p.steps(), p.By) {
		p.Unit = p.By
	}
	if p.chosen == quickAddress(365) && p.Unit == "week" {
		from = -q.show.intoWeek(q.today) - 52*7
	}
	labelled := time.Month(0) // two first weeks can be in the same month, if one is cut off
	for day, next := from, 0; day <= 0; day = next {
		d := q.date(day)
		s := slot{Label: q.weekdayAndDay(day)}
		next = day + 1
		full := true
		switch p.Unit {
		case "day":
			if p.Days > mostDays {
				s.Label = q.show.date(d) // the same day can be there twice
			}
		case "week":
			next = day + 7 - q.show.intoWeek(d)
			full = next-day == 7
			s.Label = "Week of " + q.show.date(d)
		case "month":
			next = day + int((time.Date(d.Year(), d.Month()+1, 1, 0, 0, 0, 0, time.UTC).Unix()-d.Unix())/86400)
			full = d.Day() == 1
			s.Label = month(d) + " " + strconv.Itoa(d.Year())
		}
		if !full || next > 1 && q.past {
			s.Label = q.show.date(d)
			if last := min(next-1, 0); last > day {
				s.Label += " to " + q.show.date(q.date(last))
			}
		}
		s.Today = next > 0 && !q.past
		s.Partial = s.Today && p.Unit == "day"
		if text := p.tick(q, day); text != "" && (p.Unit != "week" || p.Days <= mostDays || d.Month() != labelled) {
			p.Ticks = append(p.Ticks, tick{len(p.Slots), text})
			labelled = d.Month()
		}
		p.from, p.Slots = append(p.from, day), append(p.Slots, s)
	}
}

// tick returns the label below a slot, empty for most of them.
func (p period) tick(q query, day int) string {
	d := q.date(day)
	switch p.Unit {
	case "week":
		if p.Days <= mostDays {
			if -day/7%((p.Days+34)/35) == 0 {
				return q.show.day(d)
			}
			return ""
		}
		if p.Days > mostWeeks && d.Month() != time.January {
			return ""
		}
		return monthTick(d, p.Days)
	case "month":
		if p.Days <= mostWeeks {
			return monthTick(d, p.Days)
		}
		if every := (p.Days + 6*365) / (6 * 365); d.Month() == time.January && d.Year()%every == 0 {
			return strconv.Itoa(d.Year())
		}
		return ""
	}
	if p.Days > mostDays {
		if d.Day() > 1 {
			return ""
		}
		return monthTick(d, p.Days)
	}
	every := 21
	switch {
	case p.Days <= 7:
		return shortWeekday(d)
	case p.Days <= 15:
		every = 3
	case p.Days <= 35:
		every = 7
	case p.Days <= 63:
		every = 14
	}
	if -day%every == 0 {
		return q.show.day(d)
	}
	return ""
}

// monthTick names the month in its first week, not every one in a long period.
func monthTick(d time.Time, days int) string {
	every := 1
	if days > 400 {
		every = 4
	} else if days > 190 {
		every = 2
	}
	switch {
	case d.Day() > 7 || (int(d.Month())-1)%every != 0:
		return ""
	case days > 400 && d.Month() == time.January:
		return strconv.Itoa(d.Year())
	}
	return shortMonth(d)
}

func (p *period) name(q query) {
	first := q.date(1 - p.Days)
	p.Name = number(float64(p.Days), 0) + " days"
	if p.Days == 1 {
		p.Name = "1 day"
	}
	p.Title, p.Range = "The last "+p.Name, q.show.longDay(first)+" to "+q.show.longDay(q.today)
	switch {
	case p.Own:
		p.Title, p.Range = q.show.span(first, q.today), p.Name
	case p.chosen == quickAddress(0):
		p.Title, p.Range = "All data", q.show.span(first, q.today)
	case p.chosen == quickAddress(365):
		p.Name = "year"
		p.Title, p.Range = "The last year", ""
	}
	if p.grouped() || p.Days > mostDays {
		if p.Range != "" {
			p.Range = stop(p.Range) + " "
		}
		p.Range += "In the charts, one mark stands for a " + p.Unit
	}
}

func (p period) grouped() bool { return p.Unit == "week" || p.Unit == "month" }

// first is the first day in the charts.
func (p period) first() int { return p.from[0] }

// Keep is what the addresses of the other chart pages need to show the same period.
func (p period) Keep() string {
	keep := ""
	if p.chosen != usualPeriod {
		keep = p.chosen
	}
	if p.By != "" {
		keep = strings.TrimPrefix(keep+"&by="+p.By, "&")
	}
	return keep
}

// Address writes the link to a period on the same page.
func (p period) Address(chosen string) string {
	if p.Metric != "" {
		chosen = "metric=" + url.QueryEscape(p.Metric) + "&" + chosen
	}
	if p.By != "" {
		chosen += "&by=" + p.By
	}
	if p.Sport != "" {
		chosen += "&sport=" + url.QueryEscape(p.Sport)
	}
	return "?" + chosen
}

// Choices are the links of the switch.
func (p period) Choices() []choice {
	var out []choice
	for _, x := range quickPeriods {
		a := quickAddress(x.days)
		out = append(out, choice{p.Address(a) + "#period", x.text, a == p.chosen})
	}
	return out
}

var stepNames = []string{"day", "week", "month"}

// steps are the ones that make sense for this many days.
func (p period) steps() []string {
	var out []string
	for i, days := range []int{1, 7, 30} {
		if p.Days > days && p.Days <= days*mostMarks {
			out = append(out, stepNames[i])
		}
	}
	return out
}

// Steps are the links for what one mark in the charts stands for. A step that is chosen but
// does not fit this period stays in the address for the next one.
func (p period) Steps() []choice {
	names := p.steps()
	if len(names) < 2 {
		return nil
	}
	by := p.By
	if !slices.Contains(names, by) {
		by = ""
	}
	p.By = ""
	out := []choice{{p.Address(p.chosen) + "#period", "Auto", by == ""}}
	for _, n := range names {
		p.By = n
		out = append(out, choice{p.Address(p.chosen) + "#period", strings.ToUpper(n[:1]) + n[1:], by == n})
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
