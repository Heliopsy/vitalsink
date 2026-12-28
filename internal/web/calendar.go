package web

import (
	"strconv"
	"time"
)

// calendar shows how much training there was on each day of the period.
type calendar struct {
	Headline headline
	Large    bool // one block of weeks with numbers, not a block for each month
	Weekdays []string
	Groups   []calendarGroup
}

type calendarGroup struct {
	Name   string
	Offset int // weekdays before the first day
	Days   []calendarDay
}

type calendarDay struct {
	Address, Label, Number string
	// "rest" without training, "off" without any data, or by length: "short", "middle", "long".
	// Each has a mark of its own size, so it can be read without color.
	Class string
	Today bool
}

// Day is where a day leads.
func dayAddress(day time.Time) string { return "/?day=" + day.Format(time.DateOnly) }

// calendar returns nil without training. A year of rest days would only reproach.
func (l loaded) calendar(list []session) *calendar {
	if len(list) == 0 {
		return nil
	}
	total, minutes := 0.0, map[int]float64{}
	for _, s := range list {
		total += s.minutes()
		minutes[s.Day] += s.minutes()
	}
	c := &calendar{Large: l.Days <= 30, Weekdays: l.show.weekdays(), Headline: headline{plural(len(minutes), "day"), "", "with training, " + duration(total) + " in all"}}
	last, first := -1, 1-l.Days
	if !c.Large { // months from before the first data would only be empty
		for first < 0 && minutes[first] == 0 && !l.known(first) {
			first++
		}
		first = max(1-l.Days, first+1-l.date(first).Day())
	}
	for day := first; day <= 0; day++ {
		d := l.date(day)
		if len(c.Groups) == 0 || !c.Large && int(d.Month()) != last {
			last = int(d.Month())
			name := month(d)
			if len(c.Groups) == 0 || last == 1 {
				name += " " + strconv.Itoa(d.Year())
			}
			c.Groups = append(c.Groups, calendarGroup{Name: name, Offset: l.show.intoWeek(d)})
		}
		cell := calendarDay{Address: dayAddress(d), Label: weekday(d) + ", " + l.show.longDate(d) + ": ", Number: strconv.Itoa(d.Day()), Today: day == 0}
		if day == 0 {
			cell.Address = "/"
		}
		m, trained := minutes[day]
		switch {
		case trained:
			cell.Label += duration(m) + " of training"
			cell.Class = "long"
			if m < 30 {
				cell.Class = "short"
			} else if m < 60 {
				cell.Class = "middle"
			}
		case l.known(day) || day == 0:
			cell.Label += "no training"
			cell.Class = "rest"
		default:
			cell.Label += "no data"
			cell.Class = "off"
		}
		g := &c.Groups[len(c.Groups)-1]
		g.Days = append(g.Days, cell)
	}
	return c
}

// known reports whether a device was used on a day, so that no workout means a day of rest.
func (l loaded) known(day int) bool { return used(l.daily, day) }

func used(daily map[string]days, day int) bool {
	for _, name := range []string{"steps", "distance", "active_energy", "heart_rate", "workout_duration"} {
		if _, ok := daily[name][day]; ok {
			return true
		}
	}
	return false
}
