// Package picture draws the cards that people share. It knows nothing about people or the
// database: a picture shows what is in its Card, and nothing else.
package picture

import (
	"image/color"
	"image/png"
	"io"
	"math"
	"strings"
	"unicode/utf8"
)

// Card is everything that a picture can show. Empty fields are left out.
type Card struct {
	Icon        Icon
	Area        string // heart, sleep, activity or body. It decides the colour
	Title       string
	Value, Unit string
	Text        string
	Facts       []Fact
	Rows        []Row
	Lanes       []Lane
	Route       [][]Point // any unit, y grows upwards
	Chart       *Chart
	Name, Date  string // only if the person ticked them
}

// Fact is a small figure beside others.
type Fact struct{ Name, Value, Unit string }

// Row is one of a few figures that count the same.
type Row struct {
	Icon              Icon
	Area, Name, Value string
}

// Lane is one kind of sleep. The parts go from 0 to 1.
type Lane struct {
	Class, Name, Time string
	Parts             []Span
}

// Span is a piece of a line from 0 to 1.
type Span struct{ From, Width float64 }

// Point is a place of a route.
type Point struct{ X, Y float64 }

// Options are how a picture looks.
type Options struct{ Dark, Tall bool }

// Size is in pixels. The tall one has the shape of a phone.
func (o Options) Size() (width, height int) {
	if o.Tall {
		return 1080, 1920
	}
	return 1080, 1080
}

type theme struct{ card, text, soft, line, well, from, to color.NRGBA }

func hex(v uint32) color.NRGBA {
	return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255} //nolint:gosec // the bytes of a colour
}

// The colours of app.css and charts.css, light and dark. The ground is the one of the icon.
var (
	light = theme{hex(0xffffff), hex(0x15171c), hex(0x5d6473), hex(0xe6e8ef), hex(0xf2f3f7), hex(0xff5f7e), hex(0x6a55f0)}
	dark  = theme{hex(0x181b23), hex(0xeef0f5), hex(0xa3aabb), hex(0x2a2e3a), hex(0x222631), hex(0x8c2f4c), hex(0x33268a)}

	hues = map[string][2]uint32{
		"heart": {0xe62e58, 0xf5527a}, "sleep": {0x6a55f0, 0x8b78ff}, "activity": {0xe06000, 0xe97930}, "body": {0x0b8f73, 0x22a884},
		"deep": {0x4a35d0, 0x6c50da}, "light": {0x8f7df5, 0x9d8df0}, "rem": {0x0f9fae, 0x1fa38c}, "awake": {0xd27d00, 0xd08b1a}, "sleeping": {0x6a55f0, 0x8b78ff},
		"calm": {0x8fd0c0, 0x1f5f52}, "low": {0xf0b24a, 0x9c6716}, "medium": {0xd1700c, 0xd08b1a}, "high": {0x8a2f0a, 0xffd08a},
	}
	white = hex(0xffffff)
)

func (o Options) theme() theme {
	if o.Dark {
		return dark
	}
	return light
}

func (o Options) hue(name string) color.NRGBA {
	h, ok := hues[name]
	if !ok {
		h = hues["sleep"]
	}
	if o.Dark {
		return hex(h[1])
	}
	return hex(h[0])
}

// drawing is one picture while it is made.
type drawing struct {
	*canvas
	Options
	theme
	hue color.NRGBA
}

// PNG writes the picture. The file has no metadata.
func PNG(w io.Writer, c Card, o Options) error {
	d, err := draw(c, o)
	if err != nil {
		return err
	}
	return png.Encode(w, d.img)
}

const (
	edge    = 60.0
	padding = 64.0
	drop    = 80.0 // the coloured square behind an icon
	bottom  = 80.0 // the line with the name and the date
)

func draw(c Card, o Options) (*drawing, error) {
	width, height := o.Size()
	d := &drawing{newCanvas(width, height), o, o.theme(), o.hue(c.Area)}
	d.ground()
	// Apps lay their own buttons over the top and the bottom of a tall picture.
	card := rect{edge, edge, float64(width) - 2*edge, 892}
	if o.Tall {
		card.Y, card.H = 310, 1230
	}
	d.shadow(rect{card.X, card.Y + 18, card.W, card.H}, 64, 60, color.NRGBA{A: 60})
	d.fill(card.round(64), fall(mix(d.card, d.hue, .1), d.card, card.Y, card.Y+card.H*.55))
	d.brand(float64(width)/2, card.Y+card.H+66)

	in := rect{card.X + padding, card.Y + padding, card.W - 2*padding, card.H - 2*padding}
	if c.Name != "" || c.Date != "" {
		d.footer(in, c.Name, c.Date)
		in.H -= bottom + 36
	}
	y := d.header(in, c)
	in.H -= y - in.Y
	in.Y = y
	return d, d.body(in, c)
}

func (d *drawing) ground() {
	w, h := d.Size()
	var ramp [1024]color.NRGBA // more steps than the colours have
	for i := range ramp {
		ramp[i] = mix(d.from, d.to, float64(i)/float64(len(ramp)))
	}
	for y := range h {
		row := d.img.Pix[d.img.PixOffset(0, y):]
		for x := range w {
			c := ramp[(x*h+y*w)*len(ramp)/(2*w*h)]
			row[4*x], row[4*x+1], row[4*x+2], row[4*x+3] = c.R, c.G, c.B, 255
		}
	}
	// The mark, far too large to be read, so that the ground is not empty.
	size := float64(w) * 1.5
	veil := plain(faint(white, .06))
	at := func(s shape) shape { return s.moved(float64(w)/2-size/2, float64(h)*.5-size*.52, size/64) }
	d.fill(at(markLeft), veil)
	d.fill(at(markRight), veil)
}

// The two streams of the icon, which has 64 by 64 units.
var (
	markLeft  = shape(must(parsePath("M11.97 26.44A9 9 0 0 1 27.63 17.56L39.83 39.06A9 9 0 0 1 24.17 47.94Z")))
	markRight = shape(must(parsePath("M36.37 17.56A9 9 0 0 1 52.03 26.44L39.83 47.94A9 9 0 0 1 24.17 39.06Z")))
)

func (s shape) moved(x, y, by float64) shape {
	out := make(shape, len(s))
	for i, part := range s {
		for _, p := range part {
			out[i] = append(out[i], point{x + p.X*by, y + p.Y*by})
		}
	}
	return out
}

// brand is the mark with its name, in the middle of x.
func (d *drawing) brand(x, y float64) {
	const size, letters, name = 84.0, 38.0, "vitalsink"
	x -= (size*.7 + d.width(bold, letters, name)) / 2
	a, b := markLeft.moved(x-size*.16, y-size*.52, size/64), markRight.moved(x-size*.16, y-size*.52, size/64)
	d.fill(a, plain(white))
	d.fill(b, plain(hex(0xffd9e6)))
	d.both(a, b, plain(hex(0xffb3cc)))
	d.write(bold, letters, x+size*.74, y+13, left, name, plain(white))
}

func (d *drawing) footer(in rect, name, date string) {
	y := in.Y + in.H - bottom/2
	room := in.W
	if date != "" {
		size, s := d.fit(text, 32, 24, in.W*.6, date)
		if name == "" {
			d.write(text, size, in.X, y+11, left, s, plain(d.soft))
			return
		}
		room -= d.write(text, size, in.X+in.W, y+11, right, s, plain(d.soft)) + 24
	}
	m := point{in.X + bottom/2, y}
	d.fill(shape{circle(m, bottom/2)}, func(x, y int) color.NRGBA {
		return mix(light.from, light.to, (float64(x)-m.X+float64(y)-m.Y)/bottom/2+.5)
	})
	first, _ := utf8.DecodeRuneInString(strings.ToUpper(name))
	d.write(bold, 38, m.X, m.Y+14, middle, string(first), plain(white))
	size, s := d.fit(bold, 38, 26, room-bottom-22, name)
	d.write(bold, size, in.X+bottom+22, y+13, left, s, plain(d.text))
}

// badge is an icon on a drop of its colour.
func (d *drawing) badge(x, y float64, icon Icon, area string) {
	hue := d.Options.hue(area)
	d.fill(rect{x, y, drop, drop}.round(26), plain(mix(d.card, hue, .18)))
	const room = drop * .58
	for _, l := range icon {
		d.trace(shape{l}.moved(x+(drop-room)/2, y+(drop-room)/2, room/24)[0], 1.9*room/24, plain(d.strong(hue)))
	}
}

// strong is a colour that is easy to read as text.
func (d *drawing) strong(c color.NRGBA) color.NRGBA { return mix(d.text, c, .72) }

// header draws the title and the figure, and returns where the rest begins.
func (d *drawing) header(in rect, c Card) float64 {
	d.badge(in.X, in.Y, c.Icon, c.Area)
	size, title := d.fit(bold, 44, 30, in.W-drop-26, c.Title)
	d.write(bold, size, in.X+drop+26, in.Y+drop/2+size*.36, left, title, plain(d.strong(d.hue)))
	y := in.Y + drop
	letters, lines, gap := 152.0, 38.0, 44.0
	if d.Tall {
		letters, lines, gap = 184, 44, 72
	}
	if c.Value != "" {
		unit := 0.0
		if c.Unit != "" {
			unit = d.width(text, .42, c.Unit) + .14
		}
		// The unit shrinks with the figure.
		whole := (d.width(bold, 1, c.Value) + unit) * letters
		letters *= min(1, in.W/whole)
		value := c.Value
		if letters < 60 {
			letters, value = d.fit(bold, 60, 60, in.W-unit*60, c.Value)
		}
		y += gap + letters*.76
		x := in.X - letters*.04
		x += d.write(bold, letters, x, y, left, value, plain(d.text))
		if c.Unit != "" {
			d.write(text, letters*.42, x+letters*.12, y, left, c.Unit, plain(d.soft))
		}
	}
	if c.Text != "" {
		y += lines * .7
		for _, l := range d.wrap(lines, in.W, c.Text, 2) {
			y += lines * 1.3
			d.write(text, lines, in.X, y, left, l, plain(d.soft))
		}
	}
	return y + gap*.9
}

// wrap breaks a text into lines. What does not fit into the last one is cut.
func (d *drawing) wrap(size, room float64, s string, most int) []string {
	var out []string
	for _, word := range strings.Fields(s) {
		if n := len(out); n > 0 && (n == most || d.width(text, size, out[n-1]+" "+word) <= room) {
			out[n-1] += " " + word
			continue
		}
		out = append(out, word)
	}
	for i := range out {
		_, out[i] = d.fit(text, size, size, room, out[i])
	}
	return out
}

func (d *drawing) body(in rect, c Card) error {
	if len(c.Facts) > 0 {
		h := d.facts(in, c.Facts)
		in.Y += h
		in.H -= h
	}
	switch {
	case len(c.Rows) > 0:
		d.rows(in, c.Rows)
	case len(c.Lanes) > 0:
		d.lanes(in, c.Lanes)
	case len(c.Route) > 0:
		d.route(in, c.Route)
	case c.Chart != nil:
		return d.chart(in, *c.Chart)
	}
	return nil
}

func (d *drawing) facts(in rect, facts []Fact) float64 {
	const row = 128.0
	if !d.Tall { // there is no room for a second row
		facts = facts[:min(len(facts), 3)]
	}
	columns := min(len(facts), 3)
	if len(facts) == 4 {
		columns = 2
	}
	width := in.W / float64(columns)
	for i, f := range facts {
		x, y := in.X+float64(i%columns)*width, in.Y+float64(i/columns)*row
		size, name := d.fit(text, 30, 24, width-20, f.Name)
		d.write(text, size, x, y+30, left, name, plain(d.soft))
		unit := ""
		if f.Unit != "" {
			unit = " " + f.Unit
		}
		size, value := d.fit(bold, 54, 34, width-20-d.width(text, 28, unit), f.Value)
		w := d.write(bold, size, x, y+88, left, value, plain(d.text))
		d.write(text, 28, x+w, y+88, left, unit, plain(d.soft))
	}
	return float64((len(facts)+columns-1)/columns)*row + 8
}

func (d *drawing) rows(in rect, rows []Row) {
	step := min(in.H/float64(len(rows)), 210)
	in.Y += (in.H - step*float64(len(rows))) / 2
	for i, r := range rows {
		y := in.Y + step*(float64(i)+.5)
		if i > 0 {
			d.fill(rect{in.X, y - step/2 - 1, in.W, 2}.round(0), plain(d.line))
		}
		d.badge(in.X, y-drop/2, r.Icon, r.Area)
		size, name := d.fit(text, 40, 28, in.W*.42-drop, r.Name)
		used := drop + 26 + d.write(text, size, in.X+drop+26, y+14, left, name, plain(d.soft))
		size, value := d.fit(bold, 60, 34, in.W-used-24, r.Value)
		d.write(bold, size, in.X+in.W, y+size*.36, right, value, plain(d.text))
	}
}

func (d *drawing) lanes(in rect, lanes []Lane) {
	step := min(in.H/float64(len(lanes)), 130)
	in.Y += (in.H - step*float64(len(lanes))) / 2
	names, times := 0.0, 0.0
	for _, l := range lanes {
		names, times = max(names, d.width(text, 34, l.Name)), max(times, d.width(bold, 34, l.Time))
	}
	x := in.X + 36 + names + 28 + times + 32
	for i, l := range lanes {
		y, h := in.Y+step*(float64(i)+.5), min(step*.62, 76)
		hue := plain(d.Options.hue(l.Class))
		d.fill(shape{circle(point{in.X + 12, y}, 12)}, hue)
		d.write(text, 34, in.X+36, y+12, left, l.Name, plain(d.text))
		d.write(bold, 34, x-32, y+12, right, l.Time, plain(d.text))
		track := rect{x, y - h/2, in.X + in.W - x, h}
		d.fill(track.round(14), plain(d.well))
		for _, p := range l.Parts {
			d.fill(rect{track.X + p.From*track.W, track.Y, max(p.Width*track.W, 3), h}.round(7), hue)
		}
	}
}

// route draws the shape as large as it fits. Nothing says how long it is or where.
func (d *drawing) route(in rect, parts [][]Point) {
	low, high := point{math.Inf(1), math.Inf(1)}, point{math.Inf(-1), math.Inf(-1)}
	for _, part := range parts {
		for _, p := range part {
			low.X, low.Y, high.X, high.Y = min(low.X, p.X), min(low.Y, p.Y), max(high.X, p.X), max(high.Y, p.Y)
		}
	}
	const width = 13.0
	by := min((in.W-2*width)/max(high.X-low.X, 1e-9), (in.H-2*width)/max(high.Y-low.Y, 1e-9))
	var all shape
	for _, part := range parts {
		line := make([]point, len(part))
		for i, p := range part {
			line[i] = point{in.X + in.W/2 + (p.X-(low.X+high.X)/2)*by, in.Y + in.H/2 - (p.Y-(low.Y+high.Y)/2)*by}
		}
		all = append(all, stroke(line, width)...)
	}
	d.fill(all, func(x, y int) color.NRGBA {
		return mix(light.from, light.to, ((float64(x)-in.X)/in.W+(float64(y)-in.Y)/in.H)/2)
	})
}
