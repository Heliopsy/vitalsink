package insights

import (
	"cmp"
	"math"
	"slices"
)

// The statistics in this file and their sources are described in docs/insights.md.

// quantile interpolates between the two nearest values of a sorted list.
func quantile(sorted []float64, q float64) float64 {
	at := q * float64(len(sorted)-1)
	i := int(at)
	if i+1 >= len(sorted) {
		return sorted[len(sorted)-1]
	}
	return sorted[i] + (at-float64(i))*(sorted[i+1]-sorted[i])
}

func median(v []float64) float64 {
	return quantile(slices.Sorted(slices.Values(v)), 0.5)
}

// modifiedZ compares x with earlier values by median and median absolute deviation,
// which a few outliers cannot shift. It is false when at least half the values are equal.
func modifiedZ(x float64, earlier []float64) (float64, bool) {
	mid := median(earlier)
	off := make([]float64, len(earlier))
	for i, v := range earlier {
		off[i] = math.Abs(v - mid)
	}
	mad := median(off)
	// Sums of the same numbers can differ in the last digits.
	if mad <= 1e-9*math.Abs(mid) {
		return 0, false
	}
	return 0.6745 * (x - mid) / mad, true
}

// theilSen is the median slope of all pairs of points.
func theilSen(x, y []float64) float64 {
	var slopes []float64
	for i := range x {
		for j := i + 1; j < len(x); j++ {
			slopes = append(slopes, (y[j]-y[i])/(x[j]-x[i]))
		}
	}
	return median(slopes)
}

// mannKendall returns the two-sided p-value for "y neither rises nor falls".
func mannKendall(y []float64) float64 {
	s := 0
	for i := range y {
		for _, later := range y[i+1:] {
			s += cmp.Compare(later, y[i])
		}
	}
	spread := func(n float64) float64 { return n * (n - 1) * (2*n + 5) / 18 }
	variance := spread(float64(len(y)))
	for _, same := range ties(y) {
		variance -= spread(float64(same))
	}
	if s == 0 || variance <= 0 {
		return 1
	}
	return twoSided((math.Abs(float64(s)) - 1) / math.Sqrt(variance))
}

func ties(v []float64) map[float64]int {
	n := make(map[float64]int, len(v))
	for _, x := range v {
		n[x]++
	}
	return n
}

func twoSided(z float64) float64 { return math.Erfc(math.Abs(z) / math.Sqrt2) }

// ranks gives equal values their average rank. Missing values (NaN) stay missing.
func ranks(v []float64) []float64 {
	var order []int
	for i, x := range v {
		if !math.IsNaN(x) {
			order = append(order, i)
		}
	}
	slices.SortFunc(order, func(a, b int) int { return cmp.Compare(v[a], v[b]) })
	r := make([]float64, len(v))
	for i := range r {
		r[i] = math.NaN()
	}
	for from := 0; from < len(order); {
		to := from
		for to < len(order) && v[order[to]] == v[order[from]] {
			to++
		}
		for _, i := range order[from:to] {
			r[i] = float64(from+to+1) / 2
		}
		from = to
	}
	return r
}

// spearman compares two series, day by day. Days where one is missing are NaN in both.
// Neighbouring days resemble each other, so they are worth fewer independent days. The
// p-value uses that smaller number.
func spearman(a, b []float64) (rho, effective, p float64) {
	x, y := standard(ranks(a)), standard(ranks(b))
	n := 0.0
	for _, v := range x {
		if !math.IsNaN(v) {
			n++
		}
	}
	rho = lagged(x, y, 0)
	if math.IsNaN(rho) { // one series never changes
		return 0, 0, 1
	}
	inflate := 1.0
	for k := 1; k <= int(n)/5; k++ {
		if both := lagged(x, x, k) * lagged(y, y, k); !math.IsNaN(both) {
			inflate += 2 * (1 - float64(k)/n) * both
		}
	}
	effective = n / math.Max(inflate, 1)
	if effective <= 4 {
		return rho, effective, 1
	}
	r := math.Min(math.Abs(rho), 0.999999)
	return rho, effective, twoSided(math.Atanh(r) * math.Sqrt((effective-3)/1.06))
}

// standard shifts and scales to mean 0 and variance 1.
func standard(v []float64) []float64 {
	var n, sum, squares float64
	for _, x := range v {
		if !math.IsNaN(x) {
			n++
			sum += x
		}
	}
	for _, x := range v {
		if !math.IsNaN(x) {
			squares += (x - sum/n) * (x - sum/n)
		}
	}
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = (x - sum/n) / math.Sqrt(squares/n)
	}
	return out
}

// lagged is the mean product of x and the y that follows k days later.
func lagged(x, y []float64, k int) float64 {
	var n, sum float64
	for i := 0; i+k < len(x); i++ {
		if v := x[i] * y[i+k]; !math.IsNaN(v) {
			n++
			sum += v
		}
	}
	return sum / n
}

// holm corrects p-values for the number of tests.
func holm(p []float64) []float64 {
	order := make([]int, len(p))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int { return cmp.Compare(p[a], p[b]) })
	out, highest := make([]float64, len(p)), 0.0
	for i, k := range order {
		highest = math.Max(highest, math.Min(1, float64(len(p)-i)*p[k]))
		out[k] = highest
	}
	return out
}
