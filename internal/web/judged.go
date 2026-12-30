package web

import (
	"fmt"
	"math"
	"slices"
)

// Charts of what the device itself judged: scores, goals and ranges. The texts say whose
// opinion it is, because vitalsink has not calculated any of it.

// weekHRV shows the 7-night average in the range that Garmin has set for the person.
func (l loaded) weekHRV() *chart {
	m := metrics["hrv_week"]
	p := l.plot(m, "line")
	p.Series = []series{{m.Name, "s1", l.values("hrv_week")}}
	p.Low, p.High = l.values("hrv_range_low"), l.values("hrv_range_high")
	p.RangeName = "Garmin's range for you"
	if all(p.Low, missing) {
		p.Low, p.High = nil, nil
	}
	c := p.draw()
	day, ok := l.latest["hrv_week"]
	if c == nil || !ok || day < l.first() {
		return c
	}
	v := l.daily["hrv_week"].value(day)
	on := " on " + l.show.date(l.date(day))
	// A shared picture keeps only what is before the comma, so the date comes after it.
	c.Headline = &headline{m.plain(v), m.Unit, "the latest value," + on}
	low, high := l.daily["hrv_range_low"].value(day), l.daily["hrv_range_high"].value(day)
	switch {
	case missing(low) || missing(high):
		c.Notes = append(c.Notes, "Garmin has not set a range for you yet.")
	case v < low:
		c.Headline.Text = "the latest value, below the range" + on
	case v > high:
		c.Headline.Text = "the latest value, above the range" + on
	default:
		c.Headline.Text = "the latest value, in the range" + on
	}
	return c
}

func (l loaded) fitnessAge() *chart {
	c := l.line("fitness_age")
	if c != nil {
		c.Notes = append(c.Notes, "Garmin's own estimate, from your hard training, your resting pulse, and your BMI or body fat.")
	}
	return c
}

// noted is a line with a word about where its figure comes from.
func (l loaded) noted(name, note string) *chart {
	c := l.line(name)
	if c != nil {
		c.Notes = append(c.Notes, note)
	}
	return c
}

func (l loaded) readiness() *chart {
	return l.noted("readiness_score", "The estimate of your watch or its app, from 0 to 100. How it is made is not public.")
}

func (l loaded) acuteLoad() *chart {
	return l.noted("training_load", "How much your workouts of about the last week add up to, as Garmin counts it.")
}

func (l loaded) endurance() *chart {
	return l.noted("endurance_score", "Garmin's own estimate of how long you can keep going.")
}

// sleepNeed puts the time asleep beside what Garmin thought necessary for that night.
func (l loaded) sleepNeed() *chart {
	got, need := days{}, days{}
	var slept, needed []figure
	for day, f := range l.daily["sleep_duration"] {
		if n, ok := l.daily["sleep_need"][day]; ok && day >= l.first() {
			got[day], need[day] = f, n
			slept, needed = append(slept, f), append(needed, n)
		}
	}
	p := l.plot(metrics["sleep_duration"], "line")
	p.Title, p.Span = "Sleep and sleep need", 120
	p.Series = []series{{"Asleep", "s1", l.each(got, true, mean)}, {"Needed, according to Garmin", "goal", l.each(need, true, mean)}}
	c := p.draw()
	if c == nil {
		return nil
	}
	gap := math.Round(mean(slept)) - math.Round(mean(needed))
	switch {
	case gap == 0:
		c.Headline = &headline{"As much", "", "as needed on average"}
	case gap < 0:
		c.Headline = &headline{duration(gap), "", "a night less than needed on average"}
	default:
		c.Headline = &headline{duration(gap), "", "a night more than needed on average"}
	}
	return c
}

// steps has the goal as a line only if it stayed the same. Garmin can move it every day.
// An own goal comes before it, 0 for none.
func (l loaded) steps(own float64) *chart {
	m := metrics["steps"]
	p := l.plot(m, "bars")
	p.Series = []series{{l.column(m.Name), "s1", l.values("steps")}}
	reached, over := 0, 0
	var goals []float64
	for day, g := range l.daily["step_goal"] {
		steps, ok := l.daily["steps"][day]
		if day < l.first() || !ok {
			continue
		}
		goals = append(goals, g.Value)
		if steps.Value >= g.Value {
			reached++
		} else if l.unfinished(m, day) {
			continue // there is still time
		}
		over++
	}
	if len(goals) > 0 && slices.Min(goals) == slices.Max(goals) {
		p.Target, p.TargetName = goals[0], "Goal"
	}
	if own > 0 {
		p.Target, p.TargetName = own, "Your goal"
	}
	c := l.finish(p, "steps")
	if c != nil && over > 0 {
		name := "Step goal"
		if own > 0 {
			name = "Step goal of the watch"
		}
		c.Notes = append(c.Notes, fmt.Sprintf("%s reached on %d of %s.", name, reached, dayCount(over)))
	}
	return c
}

// activityGoal counts the full weeks in which the goal for active minutes was reached. It is
// one for the whole week, and Garmin counts vigorous minutes twice.
func (l loaded) activityGoal() []string {
	weeks, reached := 0, 0
	end := -l.show.intoWeek(l.today) - 1 // the last day of the last full week
	if l.past && end == -7 {
		end = 0
	}
	for ; end-6 >= l.first(); end -= 7 {
		goal, sum, seen := none, 0.0, 0
		for day := end - 6; day <= end; day++ {
			if g, ok := l.daily["intensity_goal"][day]; ok {
				goal = g.Value // the last one counts
			}
			if f, ok := l.daily["moderate_activity"][day]; ok {
				seen++
				sum += f.Value
			}
			sum += 2 * l.daily["vigorous_activity"][day].Value
		}
		if missing(goal) || seen < weekMin {
			continue
		}
		weeks++
		if sum >= goal {
			reached++
		}
	}
	if weeks == 0 {
		return nil
	}
	return []string{fmt.Sprintf("Garmin's weekly goal reached in %d of %s. Vigorous minutes count twice for it.", reached, counted(weeks, "full week", "full weeks"))}
}

func (l loaded) sitting() *chart {
	c := l.bars("sedentary_time")
	if c != nil {
		c.Notes = append(c.Notes, "How long the watch saw you awake with hardly any movement.")
	}
	return c
}

func (l loaded) bodyBattery() *chart {
	p := l.plot(metrics["body_battery_wake"], "range")
	p.Title, p.RangeName = "Body Battery", "Lowest to highest"
	p.Low, p.High = l.values("body_battery_lowest"), l.values("body_battery_highest")
	for i := range p.Low {
		if missing(p.Low[i]) || missing(p.High[i]) {
			p.Low[i], p.High[i] = none, none
		}
	}
	if all(p.Low, missing) {
		return nil
	}
	p.Series = []series{{"After waking up", "mark", l.values("body_battery_wake")}}
	c := l.finish(p, "body_battery_wake")
	if c == nil {
		return nil
	}
	if c.Headline != nil {
		c.Headline.Text = "after waking up " + c.Headline.Text
	}
	c.Notes = append(c.Notes, "Garmin's own score from 0 to 100 for how much energy you have left. Each bar goes from the lowest to the highest of the day.")
	return c
}

// stressParts stacks how long the stress score was in each of Garmin's ranges.
func (l loaded) stressParts() *chart {
	p := l.plot(metrics["stress_rest"], "bars")
	p.Title = "Stress over the day"
	stressed := days{}
	for _, x := range []struct{ metric, name, class string }{
		{"stress_rest", "Rest", "calm"}, {"stress_low", "Low", "low"}, {"stress_medium", "Medium", "medium"}, {"stress_high", "High", "high"},
	} {
		values := l.values(x.metric)
		if all(values, missing) {
			continue
		}
		p.Series = append(p.Series, series{x.name, x.class, values})
		if x.metric != "stress_rest" {
			for day, f := range l.daily[x.metric] {
				stressed[day] = figure{Value: stressed[day].Value + f.Value}
			}
		}
	}
	if len(p.Series) == 0 {
		return nil
	}
	c := p.draw()
	if c == nil {
		return nil
	}
	if in := l.part(metrics["stress_low"], stressed, l.first(), 0); len(in) > 0 {
		c.Headline = &headline{duration(mean(in)), "", "of stress a day on average"}
	}
	c.Notes = append(c.Notes, "Garmin's own estimate. Times in motion or without a measurement are in none of the parts.")
	return c
}

// battery turns the value after waking up into the card of the whole day.
func (c *card) battery(l loaded, day int) {
	c.Name, c.When = "Body Battery", "After waking up"
	if day != 0 {
		c.When += ", " + l.dayName(day)
	}
	low, high := l.daily["body_battery_lowest"].value(day), l.daily["body_battery_highest"].value(day)
	if !missing(low) && !missing(high) {
		c.Lines = slices.Insert(c.Lines, 0, "Between "+number(low, 0)+" and "+number(high, 0)+" that day")
		if day == 0 && !l.past {
			c.Lines[0] = "Between " + number(low, 0) + " and " + number(high, 0) + " so far"
		}
	}
}
