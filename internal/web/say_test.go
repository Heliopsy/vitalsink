package web

import (
	"regexp"
	"testing"
	"time"
)

// week fills the days from..to with one value.
func filled(from, to int, v float64) days {
	d := days{}
	for day := from; day <= to; day++ {
		d[day] = figure{Value: v}
	}
	return d
}

func both(a, b days) days {
	out := days{}
	for _, d := range []days{a, b} {
		for k, v := range d {
			out[k] = v
		}
	}
	return out
}

// spec: web-app/Today and details
func TestSentences(t *testing.T) {
	t.Parallel()
	night := usual{Low: 390, Median: 430, High: 470}
	unknown := usual{Low: none, Median: none, High: none, Missing: 3}
	steps := usual{Low: 5000, Median: 8000, High: 11000}
	pulse := map[int]usual{-7: {Low: 53, Median: 54, High: 56}}
	weight := map[int]usual{-1: {Low: 76, Median: 77, High: 77.5}}
	of := func(v float64) *float64 { return &v }
	ill := filled(-7, -1, 54)
	ill[-2] = figure{Value: 90}
	for _, x := range []struct{ got, want string }{
		{sayNight(430, night, "last night"), "You slept about as long as usual last night."},
		{sayNight(360, night, "last night"), "You slept 1 h 10 min less than usual last night."},
		{sayNight(490, night, "that night"), "You slept 1 h more than usual that night."},
		{sayNight(425, usual{Low: 428, Median: 430, High: 432}, "last night"), "You slept about as long as usual last night."},
		{sayNight(430, unknown, "last night"), ""},
		{sayNight(430, usual{Median: none}, "last night"), ""},
		{sayWalk(8100, steps, "yesterday"), "You walked about as much as usual yesterday."},
		{sayWalk(2000, steps, "yesterday"), "You took about 6,000 fewer steps than usual yesterday."},
		{sayWalk(2000, unknown, "yesterday"), ""},
		{sayTarget(of(-40)), "You slept 40 min a night less than your target in the last 7 nights."},
		{sayTarget(of(25)), "You slept 25 min a night more than your target in the last 7 nights."},
		{sayTarget(of(9)), "You slept about as long as your target in the last 7 nights."},
		{sayTarget(nil), ""},
		{sayNights(both(filled(-7, -1, 400), filled(-14, -8, 430))), "You slept 30 min a night less than the week before."},
		{sayNights(both(filled(-7, -1, 435), filled(-14, -8, 430))), "You slept about as long as the week before."},
		{sayNights(both(filled(-7, -5, 400), filled(-14, -8, 430))), ""},
		{sayPulse(filled(-7, -1, 55), pulse), "Your resting pulse was as usual in the last 7 days."},
		{sayPulse(filled(-7, -1, 60), pulse), "Your resting pulse was 6 bpm higher than usual in the last 7 days."},
		{sayPulse(ill, pulse), "Your resting pulse was as usual in the last 7 days."},
		{sayPulse(filled(-3, -1, 60), pulse), ""},
		{sayPulse(filled(-7, -1, 60), nil), ""},
		{saySteps(both(filled(-7, -1, 9200), filled(-14, -8, 8000)), 3), "You trained on 3 of the last 7 days and took about 1,200 more steps a day than the week before."},
		{saySteps(both(filled(-7, -1, 8100), filled(-14, -8, 8000)), 0), "You walked about as much as the week before."},
		{saySteps(filled(-7, -1, 8100), 2), "You trained on 2 of the last 7 days."},
		{saySteps(filled(-7, -1, 8100), 0), ""},
		{sayWeight(metrics["weight"], 76.4, weight, -0.21), "Your weight has been falling by about 0.21 kg a week."},
		{sayWeight(metrics["weight"], 76.8, weight, 0), "Your weight is about the same as in the last 30 days."},
		{sayWeight(metrics["weight"], 78.4, weight, 0), "Your weight is 1.4 kg higher than usual in the last 30 days."},
		{sayWeight(metrics["weight"], 78.4, nil, 0), ""},
	} {
		if x.got != x.want {
			t.Errorf("got %q, want %q", x.got, x.want)
		}
		// Nothing that judges, alarms or advises.
		if m := regexp.MustCompile(`(?i)should|must|only|too |bad|good|well|healthy|danger|risk|worr|warning|!`).FindString(x.got); m != "" {
			t.Errorf("%q says %q", x.got, m)
		}
	}
	start := time.Date(2026, 5, 1, 18, 0, 0, 0, time.UTC)
	w := workout{session: session{Start: start, End: start.Add(42 * time.Minute), Totals: map[string]float64{"distance_m": 7310}}}
	if got := w.say(region{}); got != "You covered 7.31 km in 42 min." {
		t.Error(got)
	}
	if w.Zones = []float64{2, 4, 6, 28, 2}; w.say(region{}) != "You covered 7.31 km in 42 min, most of it in pulse zone 4." {
		t.Error(w.say(region{}))
	}
	w.Totals = nil
	if w.Zones = []float64{10, 11, 12, 9, 0}; w.say(region{}) != "You trained for 42 min." {
		t.Error(w.say(region{}))
	}
}

// spec: web-app/The week at a glance
func TestCompareWeeks(t *testing.T) {
	t.Parallel()
	in := func(n int, v float64) []figure { return filled(1, n, v).window(1, n) }
	for _, x := range []struct {
		m           string
		now, before []figure
		want        string
		compared    bool
	}{
		{"steps", in(7, 9000), in(4, 8000), "1,000 more a day", true},
		{"steps", in(4, 7000), in(7, 8000), "1,000 fewer a day", true},
		{"steps", in(3, 9000), in(7, 8000), "Not compared", false},
		{"steps", in(7, 9000), in(3, 8000), "Not compared", false},
		{"steps", in(7, 9000), nil, "Not compared", false},
		{"sleep_duration", in(7, 400), in(7, 430), "30 min less a night", true},
		{"sleep_duration", in(7, 430.2), in(7, 430), "About the same", true},
		{"workout_duration", in(7, 0), in(7, 0), "About the same", true},
	} {
		r, ok := compareWeeks("x", metrics[x.m], x.now, x.before)
		if !ok || r.Text != x.want || r.Compared != x.compared || len(r.Bars) != 2 {
			t.Errorf("%s: %+v, want %q", x.m, r, x.want)
		}
	}
	if _, ok := compareWeeks("x", metrics["steps"], nil, nil); ok {
		t.Error("a row without any data")
	}
}

// spec: web-app/Values that move together
func TestDescribeLinks(t *testing.T) {
	t.Parallel()
	of := func(v float64) *float64 { return &v }
	l := describeLinks([]storedLink{
		{"sleep_duration", "resting_heart_rate", 0, 170, 0, of(-0.52)}, {"active_energy", "sleep_duration", 1, 90, 0, of(0.2)},
		{"sleep_duration", "stress", 0, 80, 0, nil}, {"new_metric", "other", 0, 80, 0, of(0.9)},
	})
	if len(l.Found) != 2 || l.None != "" || l.Found[0].Text != "When you sleep longer, your resting pulse is often lower." || l.Found[0].Strength != "A strong pattern over 170 days" ||
		l.Found[1].Text != "After a more active day, you often sleep longer." || l.Found[1].Strength != "A weak pattern over 90 days" {
		t.Errorf("%+v", l)
	}
	for want, in := range map[string][]storedLink{
		"None found. 2 pairs of values were compared over up to 90 days": {{"steps", "sleep_duration", 1, 90, 0, nil}, {"sleep_duration", "steps", 0, 80, 0, nil}},
		"None found. One pair of values was compared over 90 days":       {{"steps", "sleep_duration", 1, 90, 0, nil}, {"sleep_duration", "stress", 0, 5, 55, nil}},
		"Not known yet. This needs 12 more days":                         {{"steps", "sleep_duration", 1, 48, 12, nil}, {"sleep_duration", "stress", 0, 5, 55, nil}},
		"Not known yet. This needs about two months":                     nil,
	} {
		if l := describeLinks(in); len(l.Found) != 0 || !regexp.MustCompile("^"+regexp.QuoteMeta(want)).MatchString(l.None) {
			t.Errorf("got %q, want %q", l.None, want)
		}
	}
}

// Every pair that insights calculates has words here.
func TestWordsForAllLinks(t *testing.T) {
	t.Parallel()
	for _, p := range []storedLink{{First: "sleep_duration", Second: "resting_heart_rate"}, {First: "sleep_duration", Second: "hrv_rmssd"}, {First: "sleep_duration", Second: "stress"},
		{First: "sleep_duration", Second: "steps"}, {First: "steps", Second: "sleep_duration", Later: 1}, {First: "active_energy", Second: "resting_heart_rate", Later: 1},
		{First: "active_energy", Second: "hrv_rmssd", Later: 1}, {First: "active_energy", Second: "sleep_duration", Later: 1}} {
		rho := 0.4
		if p.Rho = &rho; len(describeLinks([]storedLink{p}).Found) != 1 {
			t.Errorf("no words for %s and %s", p.First, p.Second)
		}
	}
}

func TestMarksInCharts(t *testing.T) {
	t.Parallel()
	v := make([]float64, 20)
	for i := range v {
		v[i] = none
	}
	v[17], v[18], v[19] = 3, 9, 4
	p := plot{Kind: "bars", Slots: make([]slot, 20), Format: func(v float64) string { return number(v, 0) + " x" }, Unit: " x", Axis: short, Series: []series{{"x", "s1", v}}}
	c := p.draw()
	if len(c.Marks) != 2 || c.Marks[0].Text != "No data" || c.Marks[1].Text != "9" || c.Missing {
		t.Errorf("%+v", c.Marks)
	}
	for _, g := range c.Grid {
		if g.Text == "-0" || g.Text == "−0" || len(c.Grid) > 4 {
			t.Errorf("scale %+v", c.Grid)
		}
	}
}

// Months from before the first data are left out of the calendar.
func TestCalendarStartsWithData(t *testing.T) {
	var l loaded
	l.today, l.Days = time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC), 365
	l.daily = map[string]days{"steps": {-40: figure{Value: 1}}}
	start := l.date(-3)
	c := l.calendar([]session{{Day: -3, Start: start, End: start.Add(time.Hour)}})
	if len(c.Groups) != 2 || c.Groups[0].Name != "November 2026" || len(c.Groups[0].Days) != 30 || len(c.Groups[1].Days) != 28 {
		t.Errorf("%+v", c.Groups)
	}
}
