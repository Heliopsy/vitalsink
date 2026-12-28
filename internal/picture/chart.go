package picture

import (
	"image/color"
	"math"
	"slices"
	"strings"
)

// Chart is a chart as the web app has drawn it: x goes from 0 to 1, y is in units of its
// Height. The classes are the ones of charts.css.
type Chart struct {
	Caption string // what the chart shows, above it
	Kind    string // bars, line, dots or range
	Height  float64
	Grid    []Mark
	Labels  []Mark // below, X only
	Bars    []Bar
	Bands   []Path
	Lines   []Path
	Dots    []Mark
	Values  []Mark // written beside their place
	Target  *Mark
	Legend  []Key
}

// Mark is a place, with words or a class.
type Mark struct {
	X, Y        float64
	Align       float64 // 0 left, 0.5 middle, 1 right
	Text, Class string
}

// Bar is one rectangle.
type Bar struct {
	X, Width, Y, Height float64
	Class               string
}

// Path is a line in the language of SVG, 1000 units wide.
type Path struct{ Class, D string }

// Key says what a colour means.
type Key struct{ Class, Text string }

func (d *drawing) class(class string, kind string) color.NRGBA {
	first, rest, _ := strings.Cut(class, " ")
	c := d.hue
	switch {
	case kind == "range" && first == "s1":
		c = mix(d.card, d.hue, .42)
	case first == "s2" && kind == "bars":
		c = mix(d.card, d.hue, .45)
	case first == "pale":
		c = mix(d.card, d.hue, .4)
	case first == goal:
		c = d.text
	case first == "band":
		c = mix(d.card, d.hue, .16)
	case hues[first] != [2]uint32{}:
		c = d.Options.hue(first)
	}
	if rest == "partial" {
		c = mix(d.card, c, .5)
	}
	return c
}

// goal is a dashed line of its own, for something that changes from day to day.
const goal = "goal"

const small = 27.0 // the size of the letters in a chart

func (d *drawing) chart(in rect, c Chart) error {
	in.H = min(in.H, 760)
	if c.Caption != "" {
		d.write(text, 30, in.X, in.Y+24, left, c.Caption, plain(d.soft))
		in.Y += 56
		in.H -= 56
	}
	if len(c.Legend) > 0 {
		in.H -= d.legend(in, c.Legend, c.Kind)
	}
	if len(c.Labels) > 0 {
		in.H -= small * 1.6
	}
	axis := 0.0
	for _, g := range c.Grid {
		axis = max(axis, d.width(text, small, g.Text)+18)
	}
	in.W -= axis
	at := func(p point) point { return point{in.X + p.X*in.W, in.Y + p.Y/c.Height*in.H} }
	paths := func(list []Path, draw func([]point, color.NRGBA)) error {
		for _, p := range list {
			parts, err := parsePath(p.D)
			if err != nil {
				return err
			}
			for _, part := range parts {
				for i := range part {
					part[i] = at(point{part[i].X / 1000, part[i].Y})
				}
				draw(part, d.class(p.Class, c.Kind))
			}
		}
		return nil
	}

	for _, g := range c.Grid {
		y := at(point{0, g.Y}).Y
		d.fill(rect{in.X, y - 1, in.W, 2}.round(0), plain(d.line))
		d.write(text, small, in.X+in.W+axis, y+small*.36, right, g.Text, plain(d.soft))
	}
	if err := paths(c.Bands, func(p []point, h color.NRGBA) { d.fill(shape{p}, plain(h)) }); err != nil {
		return err
	}
	for _, b := range c.Bars {
		from, to := at(point{b.X, b.Y}), at(point{b.X + b.Width, min(b.Y+b.Height, c.Height)})
		r := rect{from.X, from.Y, to.X - from.X, max(to.Y-from.Y, 3)}
		s := r.round(min(10, r.W/2))
		if c.Kind == "bars" { // it stands on the line, or on another bar
			corner := min(10, r.W/2.5)
			if len(c.Legend) > 1 {
				corner = 3
			}
			s = r.standing(corner)
		}
		d.fill(s, plain(d.class(b.Class, c.Kind)))
	}
	if t := c.Target; t != nil {
		y := at(point{0, t.Y}).Y
		for x := in.X; x < in.X+in.W; x += 24 {
			d.fill(rect{x, y - 1.5, min(14, in.X+in.W-x), 3}.round(1), plain(d.text))
		}
	}
	lines := slices.DeleteFunc(slices.Clone(c.Lines), func(p Path) bool { return p.Class == goal })
	goals := slices.DeleteFunc(slices.Clone(c.Lines), func(p Path) bool { return p.Class != goal })
	if err := paths(goals, func(p []point, h color.NRGBA) {
		for _, dash := range dashes(p, 14, 10) {
			d.trace(dash, 4, plain(h))
		}
	}); err != nil {
		return err
	}
	err := paths(lines, func(p []point, h color.NRGBA) {
		if c.Kind == "line" && len(c.Bands) == 0 && len(c.Lines) == 1 && len(p) > 1 {
			area := append(append([]point{}, p...), point{p[len(p)-1].X, in.Y + in.H}, point{p[0].X, in.Y + in.H})
			d.fill(shape{area}, fall(faint(h, .28), faint(h, 0), in.Y, in.Y+in.H))
		}
		d.trace(p, 7, plain(h))
	})
	if err != nil {
		return err
	}
	for _, p := range c.Dots {
		if p.Class == goal {
			continue // the dashes are enough
		}
		m, r := at(point{p.X, p.Y}), 9.0
		if len(c.Dots) > 40 {
			r = 6
		}
		d.fill(shape{circle(m, r+3)}, plain(d.card))
		d.fill(shape{circle(m, r)}, plain(d.class(p.Class, "")))
	}
	for _, v := range c.Values {
		m := at(point{v.X, v.Y})
		w := d.width(bold, 32, v.Text)
		d.fill(rect{m.X - w*v.Align - 8, m.Y - 28, w + 16, 38}.round(10), plain(faint(d.card, .82)))
		d.write(bold, 32, m.X, m.Y, v.Align, v.Text, plain(d.text))
	}
	for _, l := range c.Labels {
		d.write(text, small, in.X+l.X*in.W, in.Y+in.H+small*1.5, l.Align, l.Text, plain(d.soft))
	}
	return nil
}

// dashes cuts a line into pieces of one length with gaps of another.
func dashes(line []point, on, off float64) (out [][]point) {
	drawing, left := true, on
	var piece []point
	for i := 1; i < len(line); i++ {
		a, b := line[i-1], line[i]
		length := math.Hypot(b.X-a.X, b.Y-a.Y)
		for done := 0.0; done < length; {
			step := min(left, length-done)
			from, to := done/length, (done+step)/length
			if drawing {
				if len(piece) == 0 {
					piece = append(piece, point{a.X + (b.X-a.X)*from, a.Y + (b.Y-a.Y)*from})
				}
				piece = append(piece, point{a.X + (b.X-a.X)*to, a.Y + (b.Y-a.Y)*to})
			}
			done += step
			if left -= step; left > 0 {
				continue
			}
			if drawing {
				out, piece, left = append(out, piece), nil, off
			} else {
				left = on
			}
			drawing = !drawing
		}
	}
	if len(piece) > 1 {
		out = append(out, piece)
	}
	return out
}

// standing has round corners only at the top.
func (r rect) standing(radius float64) shape {
	out := []point{{r.X + r.W, r.Y + r.H}}
	for _, p := range (rect{r.X, r.Y, r.W, r.H + 2*radius}).round(radius)[0] {
		if p.Y < r.Y+r.H {
			out = append(out, p)
		}
	}
	return shape{append(out, point{r.X, r.Y + r.H})}
}

// legend stands at the end of the room and returns the height that it needs.
func (d *drawing) legend(in rect, keys []Key, kind string) float64 {
	x, y := in.X, in.Y+in.H-8
	for _, k := range keys {
		w := d.width(text, small, k.Text)
		if x+34+w > in.X+in.W {
			break
		}
		if k.Class == "dash" || k.Class == goal {
			for i := range 2 {
				d.fill(rect{x - 2 + 15*float64(i), y - 11, 10, 4}.round(1), plain(d.text))
			}
		} else {
			d.fill(shape{circle(point{x + 10, y - 9}, 10)}, plain(d.class(k.Class, kind)))
		}
		d.write(text, small, x+32, y, left, k.Text, plain(d.soft))
		x += 32 + w + 36
	}
	return small * 2
}
