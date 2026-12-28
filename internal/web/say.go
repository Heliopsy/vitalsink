package web

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// The sentence at the top of each page. Every rule is a fixed comparison of the person's own
// figures. It says nothing with too little data, and never what is good, bad or to be done.
// The rules are listed in docs/web-app.md.

// weekMin is how many of 7 days need data before a week is compared.
const weekMin = 4

// sayNight compares one night with the normal range of the 30 days before it.
func sayNight(asleep float64, u usual, when string) string {
	if u.Missing > 0 || missing(u.Median) || u.Median == 0 {
		return ""
	}
	if asleep >= u.Low && asleep <= u.High || math.Abs(asleep-u.Median) < 10 {
		return "You slept about as long as usual " + when + "."
	}
	return "You slept " + metrics["sleep_duration"].difference(asleep, u.Median) + " usual " + when + "."
}

// sayWalk stands in when there is no night.
func sayWalk(steps float64, u usual, when string) string {
	if u.Missing > 0 || missing(u.Median) || u.Median == 0 {
		return ""
	}
	if steps >= u.Low && steps <= u.High {
		return "You walked about as much as usual " + when + "."
	}
	return "You took " + aboutSteps(steps-u.Median) + " steps than usual " + when + "."
}

// aboutSteps writes a difference as "about 1,200 more".
func aboutSteps(difference float64) string {
	word := " more"
	if difference < 0 {
		word = " fewer"
	}
	return "about " + metrics["steps"].about(difference) + word
}

// sayTarget is about the average that the insight sleep_target stores from 5 nights on.
func sayTarget(difference *float64) string {
	switch {
	case difference == nil:
		return ""
	case math.Abs(*difference) < 10:
		return "You slept about as long as your target in the last 7 nights."
	case *difference < 0:
		return "You slept " + duration(*difference) + " a night less than your target in the last 7 nights."
	}
	return "You slept " + duration(*difference) + " a night more than your target in the last 7 nights."
}

var glued = strings.NewReplacer(" h ", "\u00a0h\u00a0", " min", "\u00a0min", " km", "\u00a0km", " mi ", "\u00a0mi ", " kg", "\u00a0kg", " lb", "\u00a0lb", " bpm", "\u00a0bpm")

// glue keeps a number and its unit on one line.
func glue(s string) string { return glued.Replace(s) }

// window returns the figures of the days from..to.
func (d days) window(from, to int) []figure {
	var out []figure
	for day := from; day <= to; day++ {
		if f, ok := d[day]; ok {
			out = append(out, f)
		}
	}
	return out
}

// sayNights stands in when the person has turned the target off.
func sayNights(d days) string {
	now, before := d.window(-7, -1), d.window(-14, -8)
	if len(now) < weekMin || len(before) < weekMin {
		return ""
	}
	a, b := mean(now), mean(before)
	if math.Abs(a-b) < 10 {
		return "You slept about as long as the week before."
	}
	word := " less"
	if a > b {
		word = " more"
	}
	return "You slept " + duration(a-b) + " a night" + word + " than the week before."
}

// sayPulse compares the last 7 days with the normal range from before them.
func sayPulse(d days, normal map[int]usual) string {
	now := d.window(-7, -1)
	if len(now) < weekMin {
		return ""
	}
	for day := -7; day < 0; day++ {
		u, ok := normal[day]
		if !ok || u.Missing > 0 {
			continue
		}
		// The middle, because one day of illness is listed as unusual and is not the week.
		slices.SortFunc(now, func(a, b figure) int { return compare(a.Value, b.Value) })
		v := now[len(now)/2].Value
		if v >= u.Low && v <= u.High || math.Abs(v-u.Median) < 2 {
			return "Your resting pulse was as usual in the last 7 days."
		}
		word := " higher"
		if v < u.Median {
			word = " lower"
		}
		return "Your resting pulse was " + metrics["resting_heart_rate"].gap(v, u.Median) + " bpm" + word + " than usual in the last 7 days."
	}
	return ""
}

func trainedDays(list []session, from, to int) int {
	found := map[int]bool{}
	for _, s := range list {
		if s.Day >= from && s.Day <= to {
			found[s.Day] = true
		}
	}
	return len(found)
}

// saySteps compares two weeks of steps and counts the days with a workout.
func saySteps(d days, trained int) string {
	training := ""
	if trained > 0 {
		training = fmt.Sprintf("You trained on %d of the last 7 days", trained)
	}
	now, before := d.window(-7, -1), d.window(-14, -8)
	if len(now) < weekMin || len(before) < weekMin || mean(before) == 0 {
		if training == "" {
			return ""
		}
		return training + "."
	}
	walk, a, b := "walked about as much as the week before", mean(now), mean(before)
	if math.Abs(a-b) >= 0.05*b {
		walk = "took " + aboutSteps(a-b) + " steps a day than the week before"
	}
	if training == "" {
		return "You " + walk + "."
	}
	return training + " and " + walk + "."
}

// sayWeight prefers the tested trend of 12 weeks to the ups and downs of single days.
func sayWeight(m metric, latest float64, normal map[int]usual, trend float64) string {
	if trend != 0 {
		word := "falling"
		if trend > 0 {
			word = "rising"
		}
		return "Your weight has been " + word + " by about " + m.about(trend) + " a week."
	}
	for day := range 7 {
		u, ok := normal[-day]
		if !ok || u.Missing > 0 {
			continue
		}
		if latest >= u.Low && latest <= u.High || math.Abs(latest-u.Median) < 0.5 {
			return "Your weight is about the same as in the last 30 days."
		}
		word := " higher"
		if latest < u.Median {
			word = " lower"
		}
		return "Your weight is " + number(m.size(math.Abs(latest-u.Median)), 1) + m.ending() + word + " than usual in the last 30 days."
	}
	return ""
}

// say describes the workout by its length and where most of its time was spent.
func (w workout) say(show region) string {
	text := "You trained for " + duration(w.minutes())
	if m := w.Totals["distance_m"]; m > 0 {
		value, unit := show.distance(m)
		text = "You covered " + value + " " + unit + " in " + duration(w.minutes())
	}
	if len(w.Zones) == 5 {
		// Below zone 1 is no zone, so "most" is of the whole workout.
		if most := slices.Max(w.Zones); 2*most > w.minutes() {
			return fmt.Sprintf("%s, most of it in pulse zone %d.", text, slices.Index(w.Zones, most)+1)
		}
	}
	return text + "."
}
