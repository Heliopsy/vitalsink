package web

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
)

// Routes as drawings. They are only for the person, so unlike those in shared pictures they
// have their ends.

const (
	trackWidth  = 1000.0
	trackMargin = 40.0
	trackSteps  = 5 // colours from low to high
)

// ground is a piece of the earth on a drawing. Over the size of a region, straight lines of
// latitude and longitude are exact enough.
type ground struct {
	lat, lon      float64 // the middle
	narrow, scale float64 // scale is units of the drawing for a meter
	Width, Height float64
}

// meters returns the place relative to the middle, to the east and to the north.
func (g ground) meters(p place) (x, y float64) {
	const degree = 111320.0
	return math.Remainder(*p.Lon-g.lon, 360) * degree * g.narrow, (*p.Lat - g.lat) * degree
}

func (g ground) at(p place) (x, y float64) {
	x, y = g.meters(p)
	return g.Width/2 + x*g.scale, g.Height/2 - y*g.scale
}

// around returns the ground that shows all places.
func around(lists ...[]place) ground {
	var g ground
	var first *place
	var west, east, south, north float64
	for _, list := range lists {
		for i := range list {
			p := list[i]
			if first == nil {
				first = &p
				g.lat, g.lon, g.narrow = *p.Lat, *p.Lon, math.Cos(*p.Lat*math.Pi/180)
			}
			x, y := g.meters(p)
			west, east, south, north = min(west, x), max(east, x), min(south, y), max(north, y)
		}
	}
	const degree = 111320.0
	if first != nil {
		g.lon += (west + east) / 2 / degree / g.narrow
		g.lat += (south + north) / 2 / degree
	}
	wide, high := max(east-west, 200), max(north-south, 200)
	g.Width = trackWidth
	g.Height = math.Round(min(max(trackWidth*high/wide, 480), 760))
	g.scale = min((g.Width-2*trackMargin)/wide, (g.Height-2*trackMargin)/high)
	return g
}

// ruler is a round length and how long it is on the drawing.
type ruler struct {
	Text string
	End  float64 // it begins at 0
}

func (g ground) ruler(show region) ruler {
	unit, name := show.long()
	most := 220 / g.scale / unit
	step := math.Pow10(int(math.Floor(math.Log10(most))))
	for _, f := range []float64{5, 2} {
		if f*step <= most {
			step *= f
			break
		}
	}
	if small, short := show.height(); step < 1 && !show.US {
		return ruler{number(step*unit/small, 0) + " " + short, math.Round(step * unit * g.scale)}
	}
	return ruler{strings.TrimSuffix(number(step, 2), ".00") + " " + name, math.Round(step * unit * g.scale)}
}

type spot struct{ X, Y float64 }

type trackLine struct{ Class, D string }

// trackView is the route of one workout.
type trackView struct {
	Width, Height float64
	Lines         []trackLine
	Start, Finish spot
	Ruler         ruler
	Hue           string
	By            string   // what the colours stand for, empty for one colour
	Low, High     string   // the values of the first and last colour
	Swatches      []string // classes
	Choices       []choice
	Streets       *streetView
}

type trackPoint struct {
	place
	t, hr, speed float64 // none if not known
}

// lineOf walks along the points in steps that can be seen, and breaks at pauses.
func lineOf(g ground, points []trackPoint, class func(trackPoint) string) (out []trackLine) {
	var b strings.Builder
	now := ""
	end := func() {
		if strings.Contains(b.String(), "L") {
			out = append(out, trackLine{now, b.String()})
		}
		b.Reset()
	}
	step := 2.5 // units of the drawing
	var last spot
	for i, p := range points {
		x, y := g.at(p.place)
		here := spot{math.Round(x*10) / 10, math.Round(y*10) / 10}
		if i == 0 {
			now = class(p)
			fmt.Fprintf(&b, "M%s %s", px(x), px(y))
			last = here
			continue
		}
		moved := math.Hypot(here.X-last.X, here.Y-last.Y)
		if moved/g.scale > routeBreak {
			end()
			now = class(p)
			fmt.Fprintf(&b, "M%s %s", px(x), px(y))
			last = here
			continue
		}
		if moved < step && i < len(points)-1 {
			continue
		}
		if c := class(p); c != now {
			end()
			now = c
			fmt.Fprintf(&b, "M%s %s", px(last.X), px(last.Y))
		}
		fmt.Fprintf(&b, "L%s %s", px(x), px(y))
		last = here
	}
	end()
	return out
}

// along returns the places of a workout with the pulse and the speed there.
func (w workout) along() []trackPoint {
	var out []trackPoint
	hr, at := none, none
	from := 0 // the point that is some seconds back, for the speed
	for _, m := range w.Points {
		if m.HR != nil && *m.HR >= 25 && *m.HR <= 250 {
			hr, at = *m.HR, *m.T
		}
		if m.Lat == nil || m.Lon == nil || math.Abs(*m.Lat) > 89 || math.Abs(*m.Lon) > 180 {
			continue
		}
		p := trackPoint{place{m.Lat, m.Lon}, *m.T, none, none}
		if !missing(at) && p.t-at <= 60 {
			p.hr = hr
		}
		if m.Speed != nil && *m.Speed >= 0 {
			p.speed = *m.Speed
		} else {
			for from < len(out)-1 && p.t-out[from+1].t >= 20 {
				from++
			}
			if from < len(out) && p.t-out[from].t >= 20 && p.t-out[from].t <= 120 {
				g := ground{lat: *m.Lat, lon: *m.Lon, narrow: math.Cos(*m.Lat * math.Pi / 180)}
				x, y := g.meters(out[from].place)
				p.speed = math.Hypot(x, y) / (p.t - out[from].t)
			}
		}
		out = append(out, p)
	}
	return out
}

// track draws the route. rest are the places of a source that keeps them without times.
func (w workout) track(show region, by string, rest []place, streets *streets) *trackView {
	points := w.along()
	if len(points) < 2 {
		points = nil
		for _, p := range rest {
			points = append(points, trackPoint{p, none, none, none})
		}
	}
	if len(points) < 2 {
		return nil
	}
	list := make([]place, len(points))
	for i, p := range points {
		list[i] = p.place
	}
	g := around(list)
	v := &trackView{Width: g.Width, Height: g.Height, Ruler: g.ruler(show), Hue: "activity"}
	v.Start.X, v.Start.Y = g.at(list[0])
	v.Finish.X, v.Finish.Y = g.at(list[len(list)-1])

	unit, _ := show.long()
	type look struct {
		name, hue string
		get       func(trackPoint) float64
		write     func(float64) string
	}
	looks := []look{
		{"speed", "activity", func(p trackPoint) float64 { return p.speed }, func(x float64) string { return number(x*3600/unit, 1) + " " + show.speed() }},
		{"pulse", "heart", func(p trackPoint) float64 { return p.hr }, func(x float64) string { return number(x, 0) + " bpm" }},
	}
	looks = slices.DeleteFunc(looks, func(l look) bool {
		n := 0
		for _, p := range points {
			if !missing(l.get(p)) {
				n++
			}
		}
		return n < len(points)/2
	})
	class := func(trackPoint) string { return "w3" }
	if len(looks) > 0 {
		l := looks[max(slices.IndexFunc(looks, func(l look) bool { return l.name == by }), 0)]
		var values []float64
		for _, p := range points {
			if x := l.get(p); !missing(x) {
				values = append(values, x)
			}
		}
		slices.SortFunc(values, func(a, b float64) int { return cmp.Compare(a, b) })
		// A few wrong points must not take all the colours.
		low, high := values[len(values)*4/100], values[(len(values)-1)*96/100]
		if high > low {
			v.By, v.Hue, v.Low, v.High = capital(l.name), l.hue, l.write(low), l.write(high)
			class = func(p trackPoint) string {
				x := l.get(p)
				if missing(x) {
					return "w0"
				}
				return fmt.Sprintf("w%d", 1+min(max(int((x-low)/(high-low)*trackSteps), 0), trackSteps-1))
			}
			for i := range trackSteps {
				v.Swatches = append(v.Swatches, fmt.Sprintf("w%d", i+1))
			}
		}
		if len(looks) > 1 {
			for _, o := range looks {
				v.Choices = append(v.Choices, choice{fmt.Sprintf("/activity/%d?colour=%s#route", w.ID, o.name), capital(o.name), o.name == l.name})
			}
		}
	}
	v.Lines = lineOf(g, points, class)
	if v.Streets = streets.under(g, 0.5, show); v.Streets != nil {
		// Its lines are not those of the drawing, which leaves out more points.
		v.Streets.Lines = lineOf(v.Streets.ground, points, class)
	}
	return v
}
