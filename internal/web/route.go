package web

import (
	"encoding/json"
	"math"

	"github.com/heliopsy/vitalsink/internal/picture"
)

// The shape of a route, without the places where it begins and ends: most often at home.

type place struct {
	Lat *float64 `json:"lat"`
	Lon *float64 `json:"lon"`
}

// places reads the route of a workout. Some sources keep it in the curve, others beside it.
func (q query) places(id int64) ([]place, error) {
	var curve, route []byte
	err := q.tx.QueryRow(q.ctx, "SELECT details->'curve', details->'route' FROM session WHERE id = $1", id).Scan(&curve, &route)
	if err != nil {
		return nil, err
	}
	for _, body := range [][]byte{route, curve} {
		var list, out []place
		if json.Unmarshal(body, &list) != nil {
			continue // an unknown form is shown as no route
		}
		for _, p := range list {
			if p.Lat != nil && p.Lon != nil && math.Abs(*p.Lat) <= 89 && math.Abs(*p.Lon) <= 180 {
				out = append(out, p)
			}
		}
		if len(out) > 1 {
			return out, nil
		}
	}
	return nil, nil
}

// In meters.
const (
	hiddenEnd   = 400.0
	hiddenPart  = 0.12  // of the whole length, if that is more
	hiddenNear  = 400.0 // around a point close to each end
	hiddenShift = 150.0 // how far along the route that point is
	routeLeast  = 800.0
	routeBreak  = 250.0 // a longer step is a pause, not a line
	routePoints = 300
)

// hideEnds returns the shape in meters, or nothing if too little is left.
func hideEnds(list []place) [][]picture.Point {
	if len(list) < 2 {
		return nil
	}
	const degree = 111320.0
	middle := list[len(list)/2]
	narrow := math.Cos(*middle.Lat * math.Pi / 180)
	points, along := make([]picture.Point, len(list)), make([]float64, len(list))
	for i, p := range list {
		points[i] = picture.Point{X: math.Remainder(*p.Lon-*middle.Lon, 360) * degree * narrow, Y: (*p.Lat - *middle.Lat) * degree}
		if i > 0 {
			along[i] = along[i-1] + distance(points[i-1], points[i])
		}
	}
	whole := along[len(along)-1]
	cut := max(hiddenEnd, whole*hiddenPart)
	if whole-2*cut < routeLeast {
		return nil
	}
	// A route can pass the same place again in between. What is left out there is a circle,
	// and its middle must not be the end itself, or it would give the end away.
	var a, b picture.Point
	for i := range points {
		if along[i] <= hiddenShift {
			a = points[i]
		}
		if along[i] <= whole-hiddenShift {
			b = points[i]
		}
	}
	step := max(whole/routePoints, 5)
	var out [][]picture.Point
	left, last := 0.0, -1
	for i, p := range points {
		if along[i] < cut || along[i] > whole-cut || distance(p, a) < hiddenNear || distance(p, b) < hiddenNear {
			last = -1
			continue
		}
		switch {
		case last < 0 || distance(points[i-1], p) > routeBreak:
			out = append(out, nil)
		case along[i]-along[last] < step:
			continue
		default:
			left += along[i] - along[last]
		}
		out[len(out)-1] = append(out[len(out)-1], p)
		last = i
	}
	if left < routeLeast {
		return nil
	}
	for i := range out {
		out[i] = calm(out[i])
	}
	return out
}

func distance(a, b picture.Point) float64 { return math.Hypot(a.X-b.X, a.Y-b.Y) }

// calm takes the average of neighbours. It looks better and shows less of single streets.
func calm(in []picture.Point) []picture.Point {
	out := make([]picture.Point, len(in))
	for i, p := range in {
		a, b := in[max(i-1, 0)], in[min(i+1, len(in)-1)]
		out[i] = picture.Point{X: (a.X + 2*p.X + b.X) / 4, Y: (a.Y + 2*p.Y + b.Y) / 4}
	}
	return out
}
