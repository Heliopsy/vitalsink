package insights

import (
	"math"
	"math/rand/v2"
	"testing"
)

func near(t *testing.T, what string, got, want, tolerance float64) {
	t.Helper()
	if math.IsNaN(got) || math.Abs(got-want) > tolerance {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func TestStatistics(t *testing.T) {
	near(t, "quantile", quantile([]float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}, 0.1), 2, 1e-12)
	near(t, "quantile between two values", quantile([]float64{1, 2, 3, 4}, 0.5), 2.5, 1e-12)
	// Median 3, deviations 2 1 0 1 97, so the MAD is 1.
	z, ok := modifiedZ(10, []float64{1, 2, 3, 4, 100})
	near(t, "modified z", z, 0.6745*7, 1e-12)
	if !ok {
		t.Error("no modified z")
	}
	if _, ok := modifiedZ(9, []float64{5, 5, 5, 5, 6}); ok {
		t.Error("equal values cannot judge a day")
	}
	// The wild last value does not change the slope of 2.
	near(t, "slope", theilSen([]float64{0, 1, 2, 3, 4, 5, 6}, []float64{1, 3, 5, 7, 9, 11, 900}), 2, 1e-12)
	// S = 45 and Var(S) = 10*9*25/18 = 125.
	near(t, "Mann-Kendall", mannKendall([]float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}), math.Erfc(44/math.Sqrt(125)/math.Sqrt2), 1e-12)
	near(t, "Mann-Kendall without change", mannKendall([]float64{4, 4, 4, 4}), 1, 0)
	// The worked example of the Wikipedia article on Spearman's correlation: -29/165.
	rho, _, _ := spearman([]float64{106, 100, 86, 101, 99, 103, 97, 113, 112, 110}, []float64{7, 27, 2, 50, 28, 29, 20, 12, 6, 17})
	near(t, "rho", rho, -29.0/165, 1e-12)
	for i, want := range []float64{0.03, 0.06, 0.06, 0.02} {
		near(t, "Holm", holm([]float64{0.01, 0.04, 0.03, 0.005})[i], want, 1e-12)
	}
}

// Neighbouring days and weekdays resemble each other in real data. That alone must not
// look like a link between two series that have nothing to do with each other.
// spec: insights/Links between metrics
func TestUnrelatedSeriesRarelyLink(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // must be repeatable, not secret
	for _, c := range []struct {
		name         string
		memory, week float64
	}{{"independent days", 0, 0}, {"days with memory", 0.7, 0}, {"days with memory and weekdays", 0.5, 1}} {
		const runs = 1000
		found := 0
		for range runs {
			make1 := func() []float64 {
				v, state, phase := make([]float64, linkWindow), 0.0, r.IntN(7)
				for i := range v {
					state = c.memory*state + r.NormFloat64()
					v[i] = state
					if (i+phase)%7 < 2 {
						v[i] += c.week
					}
					if r.IntN(10) == 0 {
						v[i] = math.NaN()
					}
				}
				return v
			}
			a, b := make1(), make1()
			for i := range a {
				if math.IsNaN(a[i] + b[i]) {
					a[i], b[i] = math.NaN(), math.NaN()
				}
			}
			if _, _, p := spearman(a, b); p < significant {
				found++
			}
		}
		t.Logf("%s: %d of %d", c.name, found, runs)
		if found > runs*8/100 {
			t.Errorf("%s: %d of %d unrelated pairs look linked, 5 %% are expected", c.name, found, runs)
		}
	}
}

func TestSecondsPerRate(t *testing.T) {
	s := secondsPerRate([]byte(`[{"t":60,"hr":120},{"t":0,"hr":100},{"t":10,"speed":3},{"t":20,"hr":0},
		{"t":30,"hr":110},{"t":400,"hr":130},{"t":410,"hr":131}]`))
	for rate, want := range map[int]float32{100: 30, 110: 30, 120: 0, 130: 10, 131: 0} {
		if s[rate-1] != want {
			t.Errorf("%d bpm: got %v s, want %v", rate, s[rate-1], want)
		}
	}
	for _, body := range []string{"", "null", "{}", `[{"t":"x","hr":1}]`, `[{"t":1,"hr":100}]`, `[{"t":0,"speed":1},{"t":5,"speed":1}]`} {
		if got := secondsPerRate([]byte(body)); got == nil || len(got) != 0 {
			t.Errorf("%q: got %v", body, got)
		}
	}
}
