package picture

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// Icon is a line drawing of 24 by 24 units.
type Icon [][]point

// ParseIcon reads an icon of the web app, so that the pictures cannot have other ones. It
// knows only the parts of SVG that are used there.
func ParseIcon(svg string) (Icon, error) {
	var out Icon
	d := xml.NewDecoder(strings.NewReader(svg))
	for {
		t, err := d.Token()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		e, ok := t.(xml.StartElement)
		if !ok || e.Name.Local == "svg" {
			continue
		}
		numbers, text := map[string]float64{}, ""
		for _, a := range e.Attr {
			if a.Name.Local == "d" {
				text = a.Value
			} else if numbers[a.Name.Local], err = strconv.ParseFloat(a.Value, 64); err != nil {
				return nil, err
			}
		}
		switch e.Name.Local {
		case "path":
			lines, err := parsePath(text)
			if err != nil {
				return nil, err
			}
			out = append(out, lines...)
		case "circle":
			round := rect{numbers["cx"] - numbers["r"], numbers["cy"] - numbers["r"], 2 * numbers["r"], 2 * numbers["r"]}.ring(48)
			out = append(out, append(round, round[0]))
		case "rect":
			corner := rect{numbers["x"], numbers["y"], numbers["width"], numbers["height"]}.smooth(numbers["rx"])
			out = append(out, append(corner, corner[0]))
		default:
			return nil, fmt.Errorf("unknown element %s", e.Name.Local)
		}
	}
}

func (r rect) ring(n int) []point {
	out := make([]point, n)
	for i := range out {
		sin, cos := math.Sincos(2 * math.Pi * float64(i) / float64(n))
		out[i] = point{r.X + r.W/2*(1+cos), r.Y + r.H/2*(1+sin)}
	}
	return out
}

// smooth has enough corners to be enlarged.
func (r rect) smooth(radius float64) []point {
	s := rect{r.X * 10, r.Y * 10, r.W * 10, r.H * 10}.round(radius * 10)[0]
	for i := range s {
		s[i].X, s[i].Y = s[i].X/10, s[i].Y/10
	}
	return s
}

// parsePath turns path data into straight lines.
func parsePath(d string) ([][]point, error) {
	r := reader{d: d}
	var out [][]point
	var at, start, control point
	var command, before byte
	add := func(p point) { out[len(out)-1] = append(out[len(out)-1], p); at = p }
	curve := func(a, b, end point) {
		from := at
		for i := 1; i <= 16; i++ {
			t := float64(i) / 16
			u := 1 - t
			add(point{u*u*u*from.X + 3*u*u*t*a.X + 3*u*t*t*b.X + t*t*t*end.X, u*u*u*from.Y + 3*u*u*t*a.Y + 3*u*t*t*b.Y + t*t*t*end.Y})
		}
		control = b
	}
	for {
		if c, ok := r.command(); ok {
			command = c
		} else if r.done() {
			return out, r.err
		} else if command == 'M' {
			command = 'L'
		} else if command == 'm' {
			command = 'l'
		}
		var base point
		if command >= 'a' {
			base = at
		}
		next := func() point { x := r.number(); return point{base.X + x, base.Y + r.number()} }
		if len(out) == 0 && command != 'M' && command != 'm' {
			return nil, errors.New("a path has to start with a move")
		}
		switch command {
		case 'M', 'm':
			at = next()
			start = at
			out = append(out, []point{at})
		case 'L', 'l':
			add(next())
		case 'H', 'h':
			add(point{base.X + r.number(), at.Y})
		case 'V', 'v':
			add(point{at.X, base.Y + r.number()})
		case 'C', 'c':
			a, b := next(), next()
			curve(a, b, next())
		case 'S', 's':
			a := at
			if strings.IndexByte("CcSs", before) >= 0 {
				a = point{2*at.X - control.X, 2*at.Y - control.Y}
			}
			b := next()
			curve(a, b, next())
		case 'A', 'a':
			rx, ry := r.number(), r.number()
			r.number() // the icons only have circles, which cannot be turned
			large, sweep := r.flag(), r.flag()
			arc(at, next(), rx, ry, large, sweep, add)
		case 'Z', 'z':
			add(start)
		default:
			return nil, fmt.Errorf("unknown path command %q", command)
		}
		if r.err != nil {
			return nil, r.err
		}
		before = command
	}
}

// arc follows the notes in the SVG specification, for arcs that are not turned.
func arc(from, to point, rx, ry float64, large, sweep bool, add func(point)) {
	if rx == 0 || ry == 0 || from == to {
		add(to)
		return
	}
	x, y := (from.X-to.X)/2, (from.Y-to.Y)/2
	if size := x*x/rx/rx + y*y/ry/ry; size > 1 {
		rx, ry = rx*math.Sqrt(size), ry*math.Sqrt(size)
	}
	k := math.Sqrt(max(rx*rx*ry*ry-rx*rx*y*y-ry*ry*x*x, 0) / (rx*rx*y*y + ry*ry*x*x))
	if large == sweep {
		k = -k
	}
	cx, cy := k*rx*y/ry, -k*ry*x/rx
	a := math.Atan2((y-cy)/ry, (x-cx)/rx)
	turn := math.Atan2((-y-cy)/ry, (-x-cx)/rx) - a
	if sweep && turn < 0 {
		turn += 2 * math.Pi
	} else if !sweep && turn > 0 {
		turn -= 2 * math.Pi
	}
	const n = 24
	for i := 1; i <= n; i++ {
		sin, cos := math.Sincos(a + turn*float64(i)/n)
		add(point{cx + (from.X+to.X)/2 + rx*cos, cy + (from.Y+to.Y)/2 + ry*sin})
	}
}

type reader struct {
	d   string
	err error
}

func (r *reader) skip() { r.d = strings.TrimLeft(r.d, " ,\t\n") }

func (r *reader) done() bool { r.skip(); return r.d == "" || r.err != nil }

func (r *reader) command() (byte, bool) {
	if r.done() || !strings.ContainsRune("MmLlHhVvCcSsAaZzQqTt", rune(r.d[0])) {
		return 0, false
	}
	c := r.d[0]
	r.d = r.d[1:]
	return c, true
}

func (r *reader) flag() bool {
	if r.done() || r.d[0] != '0' && r.d[0] != '1' {
		r.err = errors.Join(r.err, errors.New("a flag is missing in a path"))
		return false
	}
	on := r.d[0] == '1'
	r.d = r.d[1:]
	return on
}

func (r *reader) number() float64 {
	r.skip()
	end, dot := 0, false
	for end < len(r.d) {
		c := r.d[end]
		if c == '.' && !dot {
			dot = true
		} else if (c < '0' || c > '9') && (c != '-' || end > 0) {
			break
		}
		end++
	}
	v, err := strconv.ParseFloat(r.d[:end], 64)
	if err != nil {
		r.err = errors.Join(r.err, errors.New("a number is missing in a path"))
	}
	r.d = r.d[end:]
	return v
}
