package web

import (
	"time"

	"github.com/heliopsy/vitalsink/internal/insights"
	"github.com/heliopsy/vitalsink/internal/picture"
)

// The summaries that people like to show. Each is a plain fact from their own data, with what
// it is based on, and there is none with too little data. None compares people.

var flexes = map[string]func(*app, query) (*shareable, error){
	"week": (*app).flexWeek, "best-day": (*app).flexBestDay, "sleep-streak": (*app).flexStreak, "record": (*app).flexRecord,
}

var flexOrder = []string{"week", "best-day", "sleep-streak", "record"}

const (
	recordDays  = 14 // so many days with steps before one of them is called the best
	streakLeast = 3
)

type flexOffer struct {
	Address, Hue, Icon, Title, Value, Unit, Text string
	Rows                                         []picture.Row
}

func (a *app) flexOffers(q query) ([]flexOffer, error) {
	var out []flexOffer
	for _, name := range flexOrder {
		s, err := flexes[name](a, q)
		if err != nil {
			return nil, err
		}
		if s != nil {
			out = append(out, flexOffer{sharePath + "?of=" + name, s.Area, s.Area, s.Title, s.Value, s.Unit, s.Text, s.Rows})
		}
	}
	return out, nil
}

func (q query) between(from, to int) string {
	return q.show.between(q.date(from).Format(time.DateOnly), q.date(to).Format(time.DateOnly))
}

// flexWeek has the averages of the last 7 full days.
func (a *app) flexWeek(q query) (*shareable, error) {
	daily, err := q.daily(-7, -1, "sleep_duration", "steps")
	if err != nil {
		return nil, err
	}
	s := &shareable{When: q.between(-7, -1), Card: picture.Card{Icon: a.pictures.icons["activity"], Area: "activity", Title: "My last 7 days"}}
	row := func(icon, area, name, value string) {
		s.Rows = append(s.Rows, picture.Row{Icon: a.pictures.icons[icon], Area: area, Name: name, Value: value})
	}
	for _, x := range []struct{ name, metric, each string }{{"Sleep", "sleep_duration", " a night"}, {"Steps", "steps", " a day"}} {
		m := metrics[x.metric]
		if in := daily[x.metric].window(-7, -1); len(in) >= weekMin {
			row(m.Icon, m.Page, x.name, m.plain(mean(in))+x.each)
		}
	}
	list, err := q.workouts(-7, -1)
	if err != nil {
		return nil, err
	}
	if len(list) > 0 {
		total := 0.0
		for _, w := range list {
			total += w.minutes()
		}
		row("weights", "activity", plural(len(list), "workout"), duration(total))
	}
	if len(s.Rows) < 2 {
		return nil, nil
	}
	return s, nil
}

// stepsAround draws the days beside one that stands out.
func (q query) stepsAround(steps days, from, to, best int) *picture.Chart {
	m := metrics["steps"]
	p := plot{Kind: "bars", Hue: m.Page, Format: m.format, Axis: m.axis, Series: []series{{m.Name, "s1", nil}}}
	var bars []int // a day without steps has none
	for day := from; day <= to; day++ {
		v := steps.value(day)
		if !missing(v) && v > 0 {
			bars = append(bars, day)
		}
		p.Slots = append(p.Slots, slot{})
		p.Series[0].Values = append(p.Series[0].Values, v)
		if to-from < 7 {
			p.Ticks = append(p.Ticks, tick{day - from, shortWeekday(q.date(day))})
		}
	}
	out := pictureChart(p.draw())
	out.Values = nil // the large figure says it
	for i, day := range bars {
		if day != best {
			out.Bars[i].Class = "pale"
		}
	}
	return out
}

// most returns the day with the highest value, the later one of two that are equal.
func (d days) most() (best int, value float64) {
	for day, f := range d {
		if f.Value > value || f.Value == value && day > best {
			best, value = day, f.Value
		}
	}
	return best, value
}

func (a *app) flexBestDay(q query) (*shareable, error) {
	daily, err := q.daily(-7, -1, "steps")
	steps := daily["steps"]
	best, value := steps.most()
	if err != nil || len(steps) < weekMin || value <= 0 {
		return nil, err
	}
	return &shareable{When: q.show.longDate(q.date(best)), Card: picture.Card{Icon: a.pictures.icons["activity"], Area: "activity", Title: "Best day of my week",
		Value: number(value, 0), Unit: "steps", Text: "on " + weekday(q.date(best)), Chart: q.stepsAround(steps, -7, -1, best)}}, nil
}

// flexRecord looks at all days there are. More steps today can only make it larger.
func (a *app) flexRecord(q query) (*shareable, error) {
	daily, err := q.daily(-100*365, 0, "steps")
	steps := daily["steps"]
	best, value := steps.most()
	if err != nil || len(steps) < recordDays || value <= 0 {
		return nil, err
	}
	return &shareable{When: q.show.longDate(q.date(best)), Card: picture.Card{Icon: a.pictures.icons["run"], Area: "activity", Title: "My personal best",
		Value: number(value, 0), Unit: "steps", Text: "in one day, the most of " + number(float64(len(steps)), 0) + " days",
		Chart: q.stepsAround(steps, best-10, min(best+10, 0), best)}}, nil
}

// longestStreak finds the longest row of nights with enough sleep, up to today. A night
// without data ends it, because nobody knows how it was. Of two that are equal, the later
// one counts.
func longestStreak(nights days, from int, target float64) (first, nightCount int) {
	start := from
	for day := from; day <= 1; day++ {
		if f, ok := nights[day]; ok && day <= 0 && f.Value >= target {
			continue
		}
		if n := day - start; n > 0 && n >= nightCount {
			first, nightCount = start, n
		}
		start = day + 1
	}
	return first, nightCount
}

func (a *app) flexStreak(q query) (*shareable, error) {
	const from = -364
	daily, err := q.daily(from, 0, "sleep_duration")
	if err != nil {
		return nil, err
	}
	var target float64
	if err := q.tx.QueryRow(q.ctx, "SELECT coalesce((SELECT sleep_target_minutes FROM insight_setting), $1::int)::float8", insights.DefaultSleepTarget).Scan(&target); err != nil {
		return nil, err
	}
	first, n := longestStreak(daily["sleep_duration"], from, target)
	if n < streakLeast {
		return nil, nil
	}
	m, last := metrics["sleep_duration"], first+n-1
	s := &shareable{When: q.between(first, last), Card: picture.Card{Icon: a.pictures.icons["sleep"], Area: "sleep", Title: "My sleep streak",
		Value: number(float64(n), 0), Unit: "nights", Text: "in a row with " + duration(target) + " or more, my longest in a year"}}
	p := plot{Kind: "bars", Hue: m.Page, Format: m.format, Axis: m.axis, Steps: m.Steps, Target: target, TargetName: "At least", Series: []series{{m.Name, "s1", nil}}}
	for day := max(first, last-59); day <= last; day++ {
		p.Slots = append(p.Slots, slot{})
		p.Series[0].Values = append(p.Series[0].Values, daily["sleep_duration"].value(day))
	}
	s.Chart = pictureChart(p.draw())
	s.Chart.Values = nil
	return s, nil
}
