package web

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/cities"
)

// The map of all routes. It has streets only from a file on this server, because another
// server would then know where the person was.

const mapPath = "/map"

const (
	everyDay  = -100 * 365
	mapRows   = 12
	mapCities = 8
	mapPoints = 400 // of each route, enough for a line
	mapArea   = 30  // km between cities that belong to one area
	mapAges   = 5
)

type route struct {
	session
	Places []place
}

func (r route) middle() place { return r.Places[len(r.Places)/2] }

// routes returns the workouts with a route, newest first.
func (q query) routes() ([]route, error) {
	all, err := q.recorded(everyDay, 0)
	if err != nil {
		return nil, err
	}
	// Only a few points of each, and none of the rest of the curve.
	rows, _ := q.tx.Query(q.ctx, `SELECT s.id, x.lat, x.lon FROM session s CROSS JOIN LATERAL (
			SELECT array_agg(lat ORDER BY n) AS lat, array_agg(lon ORDER BY n) AS lon FROM (
				SELECT n, (p->>'lat')::float8 AS lat, (p->>'lon')::float8 AS lon, count(*) OVER () AS c, row_number() OVER (ORDER BY n) AS i
				FROM jsonb_array_elements(CASE WHEN jsonb_path_exists(s.details, '$.route[*].lat') THEN s.details->'route' ELSE s.details->'curve' END) WITH ORDINALITY e (p, n)
				WHERE jsonb_typeof(p->'lat') = 'number' AND jsonb_typeof(p->'lon') = 'number') y
			WHERE (i % greatest(c / $1, 1) = 0 OR i = 1 OR i = c) AND abs(lat) <= 89 AND abs(lon) <= 180) x
		WHERE s.kind = 'workout' AND s.deleted_at IS NULL AND cardinality(x.lat) > 1
			AND (jsonb_path_exists(s.details, '$.route[*].lat') OR jsonb_path_exists(s.details, '$.curve[*].lat'))`, mapPoints)
	found := map[int64][]place{}
	var id int64
	var lat, lon []float64
	if _, err := pgx.ForEachRow(rows, []any{&id, &lat, &lon}, func() error {
		list := make([]place, len(lat))
		for i := range lat {
			a, o := lat[i], lon[i]
			list[i] = place{&a, &o}
		}
		found[id] = list
		return nil
	}); err != nil {
		return nil, err
	}
	// First those with a route, or a second device without one could take its place.
	all = once(slices.DeleteFunc(all, func(s session) bool { return found[s.ID] == nil }))
	out := make([]route, len(all))
	for i, s := range all {
		out[i] = route{s, found[s.ID]}
	}
	return out, nil
}

type area struct {
	Name   string
	Routes []route // newest first
	city   cities.City
}

// areas sorts routes by the city they are near, the one with most routes first.
func areas(list []route) []area {
	var out []area
	for _, r := range list {
		m := r.middle()
		city, _ := cities.Nearest(*m.Lat, *m.Lon)
		i := slices.IndexFunc(out, func(a area) bool { return a.city == city })
		if i < 0 {
			out = append(out, area{city.Name, nil, city})
			i = len(out) - 1
		}
		out[i].Routes = append(out[i].Routes, r)
	}
	most := func(a, b area) int { return len(b.Routes) - len(a.Routes) }
	slices.SortStableFunc(out, most)
	for i := 0; i < len(out); i++ {
		for k := len(out) - 1; k > i; k-- {
			g := ground{lat: out[i].city.Lat, lon: out[i].city.Lon, narrow: math.Cos(out[i].city.Lat * math.Pi / 180)}
			x, y := g.meters(place{&out[k].city.Lat, &out[k].city.Lon})
			if math.Hypot(x, y) < mapArea*1000 {
				out[i].Routes = append(out[i].Routes, out[k].Routes...)
				out = slices.Delete(out, k, k+1)
			}
		}
		slices.SortStableFunc(out[i].Routes, func(a, b route) int { return b.Start.Compare(a.Start) })
	}
	slices.SortStableFunc(out, most)
	return out
}

type mapRoute struct {
	Address, Label, Class, D string
	Line                     string // for the map with streets
	Month                    int    // counted from the first one on the map
}

type mapCity struct {
	X, Y float64
	Name string
}

type mapView struct {
	Any           bool
	Say           string
	Years, Areas  []sportChoice
	Width, Height float64
	Routes        []mapRoute // oldest first, so that the newest is on top
	Cities        []mapCity
	Ruler         ruler
	Months        string // JSON, the names for the timeline
	First, Last   string
	Count         int
	Chart         *chart
	Rows          []workoutRow
	More          int
	Streets       *streetView
}

func mapAddress(year, area string) string {
	q := url.Values{}
	if year != "" {
		q.Set("year", year)
	}
	if area != "" {
		q.Set("area", area)
	}
	if len(q) == 0 {
		return mapPath
	}
	return mapPath + "?" + q.Encode()
}

func (a *app) mapPage(w http.ResponseWriter, r *http.Request, v visitor) error {
	var d mapView
	err := a.in(r.Context(), v, func(tx pgx.Tx) (err error) {
		d, err = newQuery(r.Context(), tx, v).mapView(r.URL.Query(), a.streets())
		return err
	})
	if err != nil {
		return err
	}
	return a.render(w, http.StatusOK, view{Title: "Map", Page: "map", Visitor: &v, Data: d})
}

func (q query) mapView(form url.Values, streets *streets) (d mapView, err error) {
	all, err := q.routes()
	if err != nil || len(all) == 0 {
		return d, err
	}
	d.Any = true
	// An area is named by its first workout, so its address stays the same.
	places := areas(all)
	key := func(a area) string { return strconv.FormatInt(a.Routes[len(a.Routes)-1].ID, 10) }
	year := form.Get("year")
	in := func(list []route, year string) (out []route) {
		for _, r := range list {
			if year == "" || r.From.Format("2006") == year {
				out = append(out, r)
			}
		}
		return out
	}
	if len(in(all, year)) == 0 {
		year = ""
	}
	chosen := slices.IndexFunc(places, func(a area) bool { return key(a) == form.Get("area") && len(in(a.Routes, year)) > 0 })
	wanted := chosen >= 0
	if !wanted {
		chosen = 0
		for i := range places {
			if len(in(places[i].Routes, year)) > len(in(places[chosen].Routes, year)) {
				chosen = i
			}
		}
	}
	here := ""
	if wanted {
		here = key(places[chosen])
	}
	d.Years = []sportChoice{{choice{mapAddress("", here), "All years", year == ""}, len(all)}}
	for _, r := range all { // newest first
		y := r.From.Format("2006")
		if last := d.Years[len(d.Years)-1].Text; last != y {
			d.Years = append(d.Years, sportChoice{choice{mapAddress(y, here), y, y == year}, len(in(all, y))})
		}
	}
	if len(d.Years) == 2 {
		d.Years = nil // no choice
	}
	if len(places) > 1 {
		for i, p := range places {
			if n := len(in(p.Routes, year)); n > 0 {
				d.Areas = append(d.Areas, sportChoice{choice{mapAddress(year, key(p)), "Near " + p.Name, i == chosen}, n})
			}
		}
	}
	list := in(places[chosen].Routes, year)
	d.Count = len(list)
	q.draw(&d, list, streets)

	rest := make([]session, len(list))
	for i, r := range list {
		rest[i] = r.session
	}
	if err := q.addTotals(rest); err != nil {
		return d, err
	}
	sum := 0.0
	for _, s := range rest {
		sum += max(s.Totals["distance_m"], 0)
	}
	d.Say = plural(d.Count, "route") + " near " + places[chosen].Name
	if sum > 0 {
		value, unit := q.show.distance(sum)
		d.Say += ", " + value + " " + unit + " in all"
	}
	d.Say = stop(d.Say)
	d.More = max(len(rest)-mapRows, 0)
	d.Rows, err = q.workoutRows(rest[:min(len(rest), mapRows)], func(t time.Time) string { return shortWeekday(t) + " " + q.show.date(t) })
	return d, err
}

func monthsBetween(a, b time.Time) int {
	return (b.Year()-a.Year())*12 + int(b.Month()) - int(a.Month())
}

// draw puts the routes on the map and counts them for each month.
func (q query) draw(d *mapView, list []route, streets *streets) {
	shapes := make([][]place, len(list))
	for i, r := range list {
		shapes[i] = r.Places
	}
	g := around(shapes...)
	d.Width, d.Height, d.Ruler = g.Width, g.Height, g.ruler(q.show)
	d.Streets = streets.under(g, 0.2, q.show)
	first, last := list[len(list)-1].From, list[0].From
	months := monthsBetween(first, last) + 1
	count := make([]float64, months)
	for i, r := range slices.Backward(list) {
		points := make([]trackPoint, len(r.Places))
		for k, p := range r.Places {
			points[k] = trackPoint{place: p}
		}
		plain := func(trackPoint) string { return "" }
		shape, fine := "", ""
		for _, l := range lineOf(g, points, plain) {
			shape += l.D
		}
		if d.Streets != nil {
			for _, l := range lineOf(d.Streets.ground, points, plain) {
				fine += l.D
			}
		}
		month := monthsBetween(first, r.From)
		count[month]++
		if shape == "" {
			continue
		}
		// The newer half of the routes gets the stronger colours, whatever the time between.
		age := 1 + (len(list)-1-i)*mapAges/len(list)
		d.Routes = append(d.Routes, mapRoute{fmt.Sprintf("/activity/%d", r.ID), activityName(r.Activity) + ", " + q.show.longDate(r.From),
			fmt.Sprintf("w%d", age), shape, fine, month})
	}
	south, west := g.corner(0, g.Height)
	north, east := g.corner(g.Width, 0)
	for _, c := range cities.Within(south, west, north, east, mapCities) {
		x, y := g.at(place{&c.Lat, &c.Lon})
		d.Cities = append(d.Cities, mapCity{math.Round(x), math.Round(y), c.Name})
	}
	d.First, d.Last = shortMonth(first)+" "+first.Format("2006"), shortMonth(last)+" "+last.Format("2006")
	if months < 2 {
		return
	}
	names := make([]string, months)
	start := time.Date(first.Year(), first.Month(), 1, 0, 0, 0, 0, time.UTC)
	p := plot{Title: "Routes by month", Hue: "activity", Kind: "bars", First: "Month", Axis: short, Steps: []float64{1, 2, 5, 10, 20, 50, 100},
		Format: func(v float64) string { return plural(int(v), "route") }, Series: []series{{"Routes", "s1", count}}}
	for i := range names {
		m := start.AddDate(0, i, 0)
		names[i] = month(m) + " " + m.Format("2006")
		p.Slots = append(p.Slots, slot{Label: names[i]})
		if m.Month() == time.January || months <= 6 {
			p.Ticks = append(p.Ticks, tick{i, monthTick(m, months*30)})
		}
	}
	d.Chart = p.draw()
	if text, err := json.Marshal(names); err == nil {
		d.Months = string(text)
	}
}

// corner returns the place at a point of the drawing.
func (g ground) corner(x, y float64) (lat, lon float64) {
	const degree = 111320.0
	return g.lat + (g.Height/2-y)/g.scale/degree, g.lon + (x-g.Width/2)/g.scale/degree/g.narrow
}
