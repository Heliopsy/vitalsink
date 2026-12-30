// Package demo invents health data in the generic upload format, to try dashboards and
// insights with. The same dates always give the same data.
//
// Some things are in there to be found:
//   - Resting heart rate and weight fall slowly, HRV rises.
//   - The day after a workout, resting heart rate is higher and HRV lower.
//   - Short nights lower HRV.
//   - Six days of illness, from day 78 on: high resting heart rate, low HRV, few steps, no workouts.
//   - The watch is missing on days 40 and 41, the phone on day 60. On all others both count steps.
package demo

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"time"
)

const (
	// Days is how many days the data covers.
	Days = 120

	// Watch is the name of the first source. Nobody should take it for a real one.
	Watch = "Demo watch (synthetic)"
	// Phone is the name of the second source.
	Phone = "Demo phone (synthetic)"
)

// Message is one upload of one source.
type Message struct {
	Source string
	Body   []byte
}

type upload struct {
	Format   string    `json:"format"`
	Source   string    `json:"source"`
	Readings []reading `json:"readings,omitempty"`
	Sleep    []session `json:"sleep,omitempty"`
	Workouts []session `json:"workouts,omitempty"`
}

type reading struct {
	Metric string     `json:"metric"`
	Value  float64    `json:"value"`
	Unit   string     `json:"unit"`
	Start  time.Time  `json:"start"`
	End    *time.Time `json:"end,omitempty"`
}

type session struct {
	Activity string    `json:"activity,omitempty"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Stages   []stage   `json:"stages,omitempty"`
	Details  *details  `json:"details,omitempty"`
}

type stage struct {
	Stage string    `json:"stage"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

type details struct {
	Totals map[string]float64   `json:"totals"`
	Curve  []map[string]float64 `json:"curve"`
}

// day holds what the readings of one day are made from.
type day struct {
	number       int
	midnight     time.Time
	ill          bool
	restingHeart float64
	hrv          float64
	night        session // the one that ends on this day
	workout      *session
}

// Messages returns one message per source and day, oldest first. The last day is the one
// that last falls on, in its own time zone.
func Messages(last time.Time) ([]Message, error) {
	var out []Message
	for n := range Days {
		d, next := newDay(n, last), newDay(n+1, last)
		var bodies []upload
		if n != 40 && n != 41 {
			bodies = append(bodies, d.watch(next))
		}
		if n != 60 {
			bodies = append(bodies, d.phone())
		}
		for _, u := range bodies {
			u.Format = "vitalsink-generic-1"
			b, err := json.Marshal(u)
			if err != nil {
				return nil, err
			}
			out = append(out, Message{u.Source, b})
		}
	}
	return out, nil
}

// random gives each day and purpose its own sequence, so that no part depends on another.
func random(midnight time.Time, purpose uint64) *rand.Rand {
	return rand.New(rand.NewPCG(uint64(midnight.Unix()), purpose)) //nolint:gosec // must be repeatable, not secret
}

func newDay(n int, last time.Time) day {
	date := func(n, hour, minute int) time.Time {
		return time.Date(last.Year(), last.Month(), last.Day()-(Days-1-n), hour, minute, 0, 0, last.Location())
	}
	d := day{number: n, midnight: date(n, 0, 0), ill: ill(n)}
	rnd := random(d.midnight, 1)

	asleep := 7.3 + 0.6*rnd.NormFloat64()
	if weekday := d.midnight.Weekday(); weekday == time.Saturday || weekday == time.Sunday {
		asleep += 0.7
	}
	asleep = min(max(asleep, 5), 9.5)
	bed := date(n-1, 23, 0).Add(time.Duration(rnd.IntN(60)-20) * time.Minute)
	d.night = night(bed, bed.Add(time.Duration(asleep*60)*time.Minute), rnd)

	progress := float64(n) / Days
	d.restingHeart = 58 - 4*progress + 0.8*rnd.NormFloat64()
	d.hrv = 46 + 6*progress + 4*(asleep-7.3) + 2.5*rnd.NormFloat64()
	if d.ill {
		d.restingHeart += 9
		d.hrv -= 16
	}
	if activity(date(n-1, 0, 0), n-1) != "" {
		d.restingHeart += 2
		d.hrv -= 5
	}
	d.workout = workout(activity(d.midnight, n), date(n, 18, 10), date(n, 10, 0), progress, random(d.midnight, 2))
	return d
}

func ill(n int) bool { return n >= 78 && n < 84 }

func activity(midnight time.Time, n int) string {
	if ill(n) {
		return ""
	}
	switch midnight.Weekday() {
	case time.Tuesday, time.Friday:
		return "running"
	case time.Wednesday:
		return "strength_training"
	case time.Saturday:
		return "cycling"
	}
	return ""
}

// night repeats cycles of about 95 minutes, with more deep sleep early and more REM late.
func night(start, end time.Time, rnd *rand.Rand) session {
	s := session{Start: start, End: end}
	at := start
	add := func(name string, minutes float64) {
		to := at.Add(time.Duration(max(minutes, 1)) * time.Minute)
		if to.After(end) {
			to = end
		}
		if to.After(at) {
			s.Stages = append(s.Stages, stage{name, at, to})
			at = to
		}
	}
	add("awake", 4+rnd.Float64()*10)
	for cycle := 0.0; at.Before(end); cycle++ {
		add("light", 30+rnd.Float64()*15)
		add("deep", 32-9*cycle+rnd.Float64()*8)
		add("light", 12+rnd.Float64()*10)
		add("rem", 10+6*cycle+rnd.Float64()*8)
		if rnd.Float64() < 0.4 {
			add("awake", 2+rnd.Float64()*6)
		}
	}
	return s
}

const curveStep = 10 // seconds

func workout(activity string, evening, morning time.Time, progress float64, rnd *rand.Rand) *session {
	if activity == "" {
		return nil
	}
	s := session{Activity: activity, Start: evening}
	minutes, effort, speed := 0, 0.0, 0.0
	switch activity {
	case "running":
		minutes, effort, speed = 32+rnd.IntN(20), 152, 2.7+0.3*progress
	case "cycling":
		s.Start = morning
		minutes, effort, speed = 70+rnd.IntN(40), 138, 6.6+0.6*progress
	case "strength_training":
		minutes, effort = 40+rnd.IntN(15), 112
	}
	s.End = s.Start.Add(time.Duration(minutes) * time.Minute)

	var curve []map[string]float64
	var distance, climbed, heartSum, heartMax, altitude, wobble float64
	for t := 0; t <= minutes*60; t += curveStep {
		at := float64(t)
		wobble = 0.9*wobble + rnd.NormFloat64()
		// The heart needs some minutes to speed up and drifts upwards later.
		heart := 92 + (effort-92)*(1-math.Exp(-at/150)) + at/600 + 5*math.Sin(at/240) + wobble
		point := map[string]float64{"t": at, "hr": math.Round(heart)}
		heartSum += point["hr"]
		heartMax = max(heartMax, point["hr"])
		if speed > 0 {
			height := 40 + 12*math.Sin(at/500)
			if t > 0 {
				climbed += max(height-altitude, 0)
			}
			altitude = height
			now := speed * (1 - 0.08*math.Cos(at/500)) * (1 + 0.01*wobble)
			point["speed"], point["alt"] = round(now, 2), round(height, 1)
			if t > 0 {
				distance += now * curveStep
			}
			if activity == "running" {
				point["cadence"] = math.Round(166 + wobble)
			} else {
				point["cadence"], point["power"] = math.Round(82+wobble), math.Round(max(145+30*progress+6*wobble, 0))
			}
		}
		curve = append(curve, point)
	}
	average := heartSum / float64(len(curve))
	totals := map[string]float64{
		"avg_hr": math.Round(average), "max_hr": heartMax,
		"energy_kcal": math.Round(float64(minutes) * (average - 60) * 0.115),
	}
	if speed > 0 {
		totals["distance_m"], totals["elevation_gain_m"] = math.Round(distance), math.Round(climbed)
	}
	s.Details = &details{totals, curve}
	return &s
}

func (d day) watch(next day) upload {
	u := upload{Source: Watch, Sleep: []session{d.night}}
	at := func(metric, unit string, value float64, start time.Time) {
		u.Readings = append(u.Readings, reading{Metric: metric, Value: value, Unit: unit, Start: start})
	}
	at("resting_heart_rate", "bpm", math.Round(d.restingHeart), d.night.End)
	at("hrv_rmssd", "ms", math.Round(max(d.hrv, 12)), d.night.End)

	rnd := random(d.midnight, 3)
	wobble := 0.0
	for t := d.midnight; t.Before(next.midnight); t = t.Add(5 * time.Minute) {
		wobble = 0.7*wobble + 2.5*rnd.NormFloat64()
		value := d.restingHeart + 20 + 7*math.Sin(float64(t.Hour()-8)/14*math.Pi) + wobble
		switch {
		case within(d.night, t), within(next.night, t):
			value = d.restingHeart + 3 + 0.4*wobble
		case d.workout != nil && within(*d.workout, t):
			curve := d.workout.Details.Curve
			value = curve[int(t.Sub(d.workout.Start).Seconds())/curveStep]["hr"]
		}
		at("heart_rate", "bpm", math.Round(max(value, 38)), t)
	}
	for start, steps := range d.steps(next.midnight) {
		end := start.Add(time.Hour)
		active := steps * 0.038
		if d.workout != nil && d.workout.Activity != "running" && within(*d.workout, start.Add(30*time.Minute)) {
			active += 250
		}
		if steps > 0 {
			u.Readings = append(u.Readings, reading{"steps", steps, "count", start, &end})
		}
		u.Readings = append(u.Readings,
			reading{"active_energy", round(active, 1), "kcal", start, &end},
			reading{"resting_energy", 70, "kcal", start, &end})
	}
	d.judged(&u, next)
	if d.workout != nil {
		u.Workouts = []session{*d.workout}
	}
	return u
}

// judged adds the scores and goals that some watches give, made up from the same day.
func (d day) judged(u *upload, next day) {
	rnd := random(d.midnight, 6)
	asleep := d.night.End.Sub(d.night.Start).Minutes()
	progress := float64(d.number) / Days
	wake := min(max(math.Round(80+(asleep-440)/8+3*rnd.NormFloat64()), 30), 100)
	if d.ill {
		wake -= 25
	}
	strain := 0.8 + 0.4*rnd.Float64()
	end := next.midnight
	add := func(metric, unit string, value float64, start time.Time, end *time.Time) {
		u.Readings = append(u.Readings, reading{metric, value, unit, start, end})
	}
	for _, x := range []struct {
		metric, unit string
		value        float64
	}{
		{"body_battery_wake", "points", wake}, {"body_battery_highest", "points", min(wake+2, 100)}, {"body_battery_lowest", "points", math.Round(max(wake-58*strain, 5))},
		{"stress_rest", "min", math.Round(520 - 90*strain)}, {"stress_low", "min", math.Round(240 * strain)},
		{"stress_medium", "min", math.Round(90 * strain)}, {"stress_high", "min", math.Round(26 * strain)},
		{"sedentary_time", "min", math.Round(620 - 60*strain)}, {"step_goal", "count", 8000}, {"intensity_goal", "min", 150},
	} {
		add(x.metric, x.unit, x.value, d.midnight, &end)
	}
	add("readiness_score", "points", math.Round(min(max(88-34*(strain-0.6)+5*rnd.NormFloat64(), 5), 98)), d.night.End, nil)
	add("training_load", "points", math.Round(260+90*progress+70*strain+12*rnd.NormFloat64()), d.night.End, nil)
	add("endurance_score", "points", math.Round(5200+500*progress+25*rnd.NormFloat64()), d.night.End, nil)
	add("recovery_time", "min", math.Round(max(strain-0.7, 0)*2400), d.night.End, nil)
	for _, r := range []struct {
		metric  string
		minutes float64
	}{{"race_time_5k", 25.6}, {"race_time_10k", 53.4}, {"race_time_half_marathon", 119}, {"race_time_marathon", 252}} {
		add(r.metric, "min", round(r.minutes*(1-0.05*progress)+0.05*rnd.NormFloat64(), 2), d.night.End, nil)
	}
	add("sleep_need", "min", math.Round(470+12*rnd.NormFloat64()), d.night.End, nil)
	add("hrv_week", "ms", math.Round(46+6*progress+rnd.NormFloat64()), d.night.End, nil)
	add("hrv_range_low", "ms", math.Round(41+6*progress), d.night.End, nil)
	add("hrv_range_high", "ms", math.Round(53+6*progress), d.night.End, nil)
	if d.workout != nil && d.workout.Activity != "strength_training" {
		metric, base := "vo2_max", 45.0
		if d.workout.Activity == "cycling" {
			metric, base = "vo2_max_cycling", 47.5
		}
		add(metric, "mL/kg/min", round(base+2*progress+0.2*rnd.NormFloat64(), 1), d.workout.End, nil)
	}
	if d.number%7 == 3 {
		add("fitness_age", "years", round(37-2*progress, 1), d.night.End, nil)
	}
}

// phone misses the steps of every hour in which it lies on a table.
func (d day) phone() upload {
	u := upload{Source: Phone}
	rnd := random(d.midnight, 4)
	for start, steps := range d.steps(d.midnight.AddDate(0, 0, 1)) {
		steps = math.Round(steps * (0.6 + 0.35*rnd.Float64()))
		if steps == 0 || rnd.Float64() < 0.1 {
			continue
		}
		end := start.Add(time.Hour)
		u.Readings = append(u.Readings,
			reading{"steps", steps, "count", start, &end},
			reading{"distance", math.Round(steps * 0.74), "m", start, &end})
	}
	if d.number%2 == 0 {
		weight := 79 - 2.2*float64(d.number)/Days + 0.25*rnd.NormFloat64()
		u.Readings = append(u.Readings, reading{Metric: "weight", Value: round(weight, 1), Unit: "kg", Start: d.night.End.Add(15 * time.Minute)},
			reading{Metric: "bmi", Value: round(weight/(1.8*1.8), 1), Unit: "kg/m2", Start: d.night.End.Add(15 * time.Minute)})
	}
	return u
}

// steps yields each full hour of the day and what the person really walked in it.
func (d day) steps(end time.Time) func(func(time.Time, float64) bool) {
	return func(yield func(time.Time, float64) bool) {
		rnd := random(d.midnight, 5)
		for start := d.midnight; start.Before(end); start = start.Add(time.Hour) {
			steps := 0.0
			switch hour := start.Hour(); {
			case hour == 8, hour == 12, hour == 17:
				steps = 1300
			case hour >= 7 && hour < 22:
				steps = 380
			}
			steps *= 0.4 + 1.2*rnd.Float64()
			if d.ill {
				steps *= 0.25
			}
			if w := d.workout; w != nil && w.Activity == "running" && start.Hour() == w.Start.Hour() {
				// All in the hour of the start. The run may last some minutes longer.
				steps += w.End.Sub(w.Start).Minutes() * 166
			}
			if !yield(start, math.Round(steps)) {
				return
			}
		}
	}
}

func within(s session, t time.Time) bool { return !t.Before(s.Start) && t.Before(s.End) }

func round(f float64, digits int) float64 {
	p := math.Pow10(digits)
	return math.Round(f*p) / p
}
