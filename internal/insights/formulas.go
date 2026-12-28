package insights

import (
	"math"
	"math/bits"
	"slices"
)

// What each formula needs. The reasons are in docs/insights.md.
const (
	shortWindow, shortMin = 30, 14
	longWindow, longMin   = 90, 30
	unusualFrom           = 3.5

	trendWeeks, trendMin, weekMin = 12, 10, 3

	regularityWindow, regularityMin = 28, 14
	nightMinutes                    = 180

	targetWindow, targetMin = 7, 5

	linkWindow, linkMin = 180, 60

	significant = 0.05
)

type object map[string]any

// round keeps results readable. More digits would only look exact.
func round(v float64) float64 { return math.Round(v*1000) / 1000 }

// window returns the values of the days from..to that exist.
func (s series) window(from, to int) []float64 {
	var v []float64
	for d := from; d <= to; d++ {
		if x, ok := s[d]; ok {
			v = append(v, x)
		}
	}
	return v
}

// allMetrics hashes every metric.
func (in *input) allMetrics(h hasher, from, to int) bool {
	found := false
	for _, m := range in.metrics {
		found = h.series(m, in.series[m], from, to) || found
	}
	return found
}

// normalRanges gives each day the middle and the range of the days before it.
func normalRanges(in *input) []part {
	usual := func(before []float64, need int) object {
		if len(before) < need {
			return object{"days": len(before), "missing_days": need - len(before)}
		}
		slices.Sort(before)
		return object{"days": len(before), "median": round(quantile(before, 0.5)),
			"low": round(quantile(before, 0.1)), "high": round(quantile(before, 0.9))}
	}
	return in.months(longWindow, 0, in.allMetrics, func(from, to int) (out []row) {
		for _, m := range in.metrics {
			s := in.series[m]
			for d := from; d <= to; d++ {
				value, ok := s[d]
				long := s.window(d-longWindow, d-1)
				if !ok && (d != in.last || len(long) == 0) {
					continue
				}
				r := object{"days_30": usual(s.window(d-shortWindow, d-1), shortMin), "days_90": usual(long, longMin)}
				if ok {
					r["value"] = round(value)
				}
				out = append(out, row{m, d, r})
			}
		}
		return out
	})
}

// unusualDays compares each day with the 90 days before it, or 30 if 90 has too few.
func unusualDays(in *input) []part {
	return in.months(longWindow, 0, in.allMetrics, func(from, to int) (out []row) {
		for _, m := range in.metrics {
			s := in.series[m]
			for d := from; d <= to; d++ {
				value, ok := s[d]
				if !ok && d != in.last {
					continue
				}
				before, window := s.window(d-longWindow, d-1), longWindow
				if len(before) < longMin {
					short := s.window(d-shortWindow, d-1)
					if len(short) < shortMin {
						if d == in.last && (ok || len(before) > 0) {
							out = append(out, row{m, d, object{"missing_days": min(shortMin-len(short), longMin-len(before))}})
						}
						continue
					}
					before, window = short, shortWindow
				}
				if !ok {
					continue
				}
				slices.Sort(before)
				// Long runs twice a week are far from the middle but not unusual.
				if value >= quantile(before, 0.05) && value <= quantile(before, 0.95) {
					continue
				}
				if z, ok := modifiedZ(value, before); ok && math.Abs(z) > unusualFrom {
					direction := "high"
					if z < 0 {
						direction = "low"
					}
					out = append(out, row{m, d, object{"value": round(value), "median": round(median(before)),
						"score": round(z), "direction": direction, "days": len(before), "window": window}})
				}
			}
		}
		return out
	})
}

// trends looks for a steady direction in the medians of the last full weeks.
func trends(in *input) []part {
	end := monday(in.last+1) - 1 // the last Sunday that is over
	start := end - 7*trendWeeks + 1
	return in.latest(func(h hasher) bool { return in.allMetrics(h, start, end) }, func() (out []row) {
		var tested []object
		var p []float64
		for _, m := range in.metrics {
			var weeks, medians []float64
			some := false
			for w := range trendWeeks {
				v := in.series[m].window(start+7*w, start+7*w+6)
				some = some || len(v) > 0
				if len(v) >= weekMin {
					weeks, medians = append(weeks, float64(w)), append(medians, median(v))
				}
			}
			if !some {
				continue
			}
			r := object{"weeks": len(weeks)}
			if len(weeks) < trendMin {
				r["missing_weeks"] = trendMin - len(weeks)
			} else {
				r["direction"] = "none"
				r["per_week"] = theilSen(weeks, medians)
				tested, p = append(tested, r), append(p, mannKendall(medians))
			}
			out = append(out, row{m, in.last, r})
		}
		for i, corrected := range holm(p) {
			slope := tested[i]["per_week"].(float64)
			if corrected >= significant || slope == 0 {
				delete(tested[i], "per_week") // not told apart from chance, so no number
				continue
			}
			tested[i]["direction"] = "rising"
			if slope < 0 {
				tested[i]["direction"] = "falling"
			}
			tested[i]["per_week"] = round(slope)
			tested[i]["p"] = math.Max(round(corrected), 0.001)
		}
		return out
	})
}

// monday returns the Monday of a day's week. 1970-01-01 was a Thursday.
func monday(day int) int { return day - ((day+3)%7+7)%7 }

// night is the 24 hours from noon to noon, named after the day it ends on.
type night struct {
	asleep [23]uint64 // one bit per minute
}

func (n *night) minutes() (sum int) {
	for _, w := range n.asleep {
		sum += bits.OnesCount64(w)
	}
	return sum
}

func (in *input) addNights(sleep []session) {
	const day, noon = 1440, 720
	for _, s := range sleep {
		for i := range s.from {
			for m := max(int(math.Round(s.from[i]))+noon, 0); m < int(math.Round(s.to[i]))+noon; m++ {
				d := m / day
				if d > in.last {
					break
				}
				if in.nights[d] == nil {
					in.nights[d] = &night{}
				}
				in.nights[d].asleep[m%day/64] |= 1 << (m % day % 64)
			}
		}
	}
	for d, n := range in.nights {
		// Most likely the watch was off. Counting the rest as awake would be wrong.
		if n.minutes() < nightMinutes {
			delete(in.nights, d)
		}
	}
}

// sleepRegularity is the Sleep Regularity Index of the last four weeks.
func sleepRegularity(in *input) []part {
	equal := func(d int) (int, bool) {
		a, b := in.nights[d-1], in.nights[d]
		if a == nil || b == nil {
			return 0, false
		}
		n := 1440
		for i := range a.asleep {
			n -= bits.OnesCount64(a.asleep[i] ^ b.asleep[i])
		}
		return n, true
	}
	add := func(h hasher, from, to int) bool {
		found := false
		for d := from; d <= to; d++ {
			if n := in.nights[d]; n != nil {
				h.number(d)
				for _, w := range n.asleep {
					h.number(int(w)) //nolint:gosec // only hashed
				}
				found = true
			}
		}
		return found
	}
	return in.months(regularityWindow, 0, add, func(from, to int) (out []row) {
		for d := from; d <= to; d++ {
			if in.nights[d] == nil && d != in.last {
				continue
			}
			pairs, same, nights := 0, 0, 0
			for k := d - regularityWindow + 1; k <= d; k++ {
				if in.nights[k] != nil {
					nights++
				}
				if k == d-regularityWindow+1 {
					continue // its partner is outside the window
				}
				if n, ok := equal(k); ok {
					pairs++
					same += n
				}
			}
			if nights == 0 {
				continue
			}
			r := object{"pairs": pairs}
			if pairs < regularityMin {
				r["missing_days"] = regularityMin - pairs
			} else {
				r["index"] = math.Round(200*float64(same)/float64(1440*pairs) - 100)
			}
			out = append(out, row{"sleep", d, r})
		}
		return out
	})
}

// sleepTarget compares each night, and the average of a week, with the target.
func sleepTarget(in *input) []part {
	const metric = "sleep_duration"
	s, target := in.series[metric], float64(in.sleepTarget)
	add := func(h hasher, from, to int) bool {
		h.number(in.sleepTarget)
		return h.series(metric, s, from, to)
	}
	return in.months(targetWindow, 0, add, func(from, to int) (out []row) {
		for d := from; d <= to; d++ {
			value, ok := s[d]
			week := s.window(d-targetWindow+1, d)
			if !ok && (d != in.last || len(week) == 0) {
				continue
			}
			r := object{"target_min": in.sleepTarget, "nights": len(week)}
			if ok {
				r["sleep_min"], r["difference_min"] = math.Round(value), math.Round(value-target)
			}
			if len(week) < targetMin {
				r["missing_days"] = targetMin - len(week)
			} else {
				sum := 0.0
				for _, v := range week {
					sum += v
				}
				r["week_difference_min"] = math.Round(sum/float64(len(week)) - target)
			}
			out = append(out, row{"sleep", d, r})
		}
		return out
	})
}

// pairs is short and fixed, because every further pair makes a chance find more likely.
// later is how many days after the first metric the second is taken.
var pairs = []struct {
	first, second string
	later         int
}{
	{"sleep_duration", "resting_heart_rate", 0},
	{"sleep_duration", "hrv_rmssd", 0},
	{"sleep_duration", "stress", 0},
	{"sleep_duration", "steps", 0},
	{"steps", "sleep_duration", 1},
	{"active_energy", "resting_heart_rate", 1},
	{"active_energy", "hrv_rmssd", 1},
	{"active_energy", "sleep_duration", 1},
}

// links looks for metrics that rise and fall together.
func links(in *input) []part {
	start := in.last - linkWindow + 1
	add := func(h hasher) bool {
		found := false
		for _, p := range pairs {
			a := h.series(p.first, in.series[p.first], start, in.last)
			b := h.series(p.second, in.series[p.second], start, in.last)
			found = found || a && b
		}
		return found
	}
	return in.latest(add, func() (out []row) {
		var tested []object
		var rhos, p []float64
		for _, pair := range pairs {
			a, b, n := make([]float64, linkWindow), make([]float64, linkWindow), 0
			for i := range a {
				x, okX := in.series[pair.first][start+i-pair.later]
				y, okY := in.series[pair.second][start+i]
				if i < pair.later || !okX || !okY {
					x, y = math.NaN(), math.NaN()
				} else {
					n++
				}
				a[i], b[i] = x, y
			}
			if n == 0 {
				continue // the tenant does not measure both
			}
			r := object{"first": pair.first, "second": pair.second, "days_later": pair.later, "days": n}
			out = append(out, row{pair.first + "/" + pair.second, in.last, r})
			if n < linkMin {
				r["missing_days"] = linkMin - n
				continue
			}
			rho, _, chance := spearman(a, b)
			tested, rhos, p = append(tested, r), append(rhos, rho), append(p, chance)
		}
		for i, corrected := range holm(p) {
			tested[i]["link"] = corrected < significant
			if corrected < significant {
				tested[i]["rho"] = math.Round(rhos[i]*100) / 100
				tested[i]["p"] = math.Max(round(corrected), 0.001)
			}
		}
		return out
	})
}
