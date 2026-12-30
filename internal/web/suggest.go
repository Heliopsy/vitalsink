package web

import (
	"fmt"
	"math"
	"slices"
)

// Goals that people can accept with one button. They start from what the person usually does,
// so that they are within reach. There is none for weight: what is healthy depends on more
// than the figures here.

type suggestion struct {
	Value       float64 // as stored
	Typed, Text string  // for the form and the button
	Why         string
}

const (
	suggestDays, suggestWeeks = 28, 12 // full ones that count
	enoughDays, enoughWeeks   = 14, 4  // with data
	whoMinutes                = 150    // a week, for adults, docs/insights.md
	enoughSleep               = 7 * 60 // for adults from 18 to 60, the same place
)

// usually is the median of the last full days or weeks.
func (q query) usually(k goalKind, d goalData) (float64, bool) {
	var list []float64
	if !k.Weekly {
		name := map[string]string{"sleep": "sleep_duration", "steps": "steps"}[k.Name]
		for day := -suggestDays; day < 0; day++ {
			if f, ok := d.daily[name][day]; ok {
				list = append(list, f.Value)
			}
		}
		return middle(list), len(list) >= enoughDays
	}
	for w := 1; w <= suggestWeeks; w++ {
		if sum, some := d.week(k.Name, -q.show.intoWeek(q.today)-7*w); some {
			list = append(list, sum)
		}
	}
	return middle(list), len(list) >= enoughWeeks
}

func middle(list []float64) float64 {
	if len(list) == 0 {
		return 0
	}
	slices.Sort(list)
	n := len(list)
	return (list[(n-1)/2] + list[n/2]) / 2
}

func (q query) suggest(k goalKind, d goalData) (s suggestion, ok bool) {
	if k.Name == "weight" {
		return s, false
	}
	usual, ok := q.usually(k, d)
	if !ok {
		return s, false
	}
	s.Value, s.Why = suggested(k.Name, usual)
	s.Typed, s.Text = k.typed(s.Value), k.write(s.Value)+" "+k.per
	s.Why = "You usually have " + k.write(usual) + " " + k.per + ". " + s.Why
	return s, true
}

// suggested returns a goal for what somebody usually does, and the reason for the difference.
func suggested(kind string, usual float64) (float64, string) {
	to := func(step, v float64) float64 { return math.Round(v/step) * step }
	switch kind {
	case "sleep":
		if usual < enoughSleep {
			return enoughSleep, "At least 7 hours are recommended for adults."
		}
		return min(to(15, usual), 9*60), "This keeps it there."
	case "steps":
		if usual >= 10000 {
			return to(500, usual), "This keeps it there."
		}
		return max(to(500, usual*1.1), 1000), "This is a little more."
	case "active":
		if usual < whoMinutes {
			return min(to(10, usual)+30, whoMinutes), fmt.Sprintf("The World Health Organization recommends at least %d for adults, and this is a step there.", whoMinutes)
		}
		return to(10, usual), "This keeps it there."
	default: // workouts
		usual = math.Floor(usual)
		if usual >= 4 {
			return usual, "This keeps it there."
		}
		return usual + 1, "This is one more."
	}
}
