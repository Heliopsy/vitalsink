package picture

import (
	"image"
	"image/color"
	"math"

	"golang.org/x/image/vector"
)

type point struct{ X, Y float64 }

// paint returns the colour of a place. Its alpha is not multiplied yet.
type paint func(x, y int) color.NRGBA

func plain(c color.NRGBA) paint { return func(int, int) color.NRGBA { return c } }

// mix goes from a to b, like color-mix in CSS.
func mix(a, b color.NRGBA, part float64) color.NRGBA {
	part = min(max(part, 0), 1)
	n := int32(part * (1 << 16))                                                                       // whole numbers, because this runs for every pixel
	f := func(x, y uint8) uint8 { return uint8((int32(x)<<16 + (int32(y)-int32(x))*n + 1<<15) >> 16) } //nolint:gosec // between two bytes
	return color.NRGBA{f(a.R, b.R), f(a.G, b.G), f(a.B, b.B), f(a.A, b.A)}
}

func faint(c color.NRGBA, part float64) color.NRGBA {
	c.A = uint8(math.Round(255 * part))
	return c
}

// fall goes from one colour at the top to another at the bottom.
func fall(from, to color.NRGBA, top, bottom float64) paint {
	return func(_, y int) color.NRGBA { return mix(from, to, (float64(y)-top)/(bottom-top)) }
}

type canvas struct {
	img    *image.RGBA
	raster vector.Rasterizer
	mask   *image.Alpha
	pen    pen
}

func newCanvas(w, h int) *canvas {
	return &canvas{img: image.NewRGBA(image.Rect(0, 0, w, h)), mask: image.NewAlpha(image.Rect(0, 0, w, h))}
}

func (c *canvas) blend(x, y int, p color.NRGBA, cover uint8) {
	a := uint32(p.A) * uint32(cover) / 255
	if a == 0 {
		return
	}
	at := c.img.Pix[c.img.PixOffset(x, y):][:4:4]
	for i, v := range [3]uint8{p.R, p.G, p.B} {
		at[i] = uint8((uint32(v)*a + uint32(at[i])*(255-a) + 127) / 255) //nolint:gosec // an average of two bytes
	}
	at[3] = 255
}

// shape is a set of closed outlines, already as straight lines.
type shape [][]point

func (s shape) bounds() (low, high point) {
	low, high = point{math.Inf(1), math.Inf(1)}, point{math.Inf(-1), math.Inf(-1)}
	for _, part := range s {
		for _, p := range part {
			low.X, low.Y, high.X, high.Y = min(low.X, p.X), min(low.Y, p.Y), max(high.X, p.X), max(high.Y, p.Y)
		}
	}
	return low, high
}

// cover fills the mask with how much of each pixel the shape covers, and returns its area.
func (c *canvas) cover(s shape) image.Rectangle {
	low, high := s.bounds()
	if !(low.X <= high.X) {
		return image.Rectangle{}
	}
	// Only the part inside the picture costs time, whatever the shape is.
	r := image.Rect(int(math.Floor(max(low.X, -1))), int(math.Floor(max(low.Y, -1))),
		int(math.Ceil(min(high.X, 1e4)))+1, int(math.Ceil(min(high.Y, 1e4)))+1).Intersect(c.img.Rect)
	if r.Empty() {
		return r
	}
	c.raster.Reset(r.Dx(), r.Dy())
	for _, part := range s {
		for i, p := range part {
			x, y := float32(p.X-float64(r.Min.X)), float32(p.Y-float64(r.Min.Y))
			if i == 0 {
				c.raster.MoveTo(x, y)
			} else {
				c.raster.LineTo(x, y)
			}
		}
		c.raster.ClosePath()
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		clear(c.mask.Pix[c.mask.PixOffset(r.Min.X, y):c.mask.PixOffset(r.Max.X, y)])
	}
	c.raster.Draw(c.mask, r, image.Opaque, image.Point{})
	return r
}

func (c *canvas) fill(s shape, p paint) {
	r := c.cover(s)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := c.mask.Pix[c.mask.PixOffset(r.Min.X, y):]
		for x := r.Min.X; x < r.Max.X; x++ {
			if a := row[x-r.Min.X]; a > 0 {
				c.blend(x, y, p(x, y), a)
			}
		}
	}
}

// both fills only what two shapes have in common.
func (c *canvas) both(a, b shape, p paint) {
	r := c.cover(a)
	first := make([]uint8, 0, r.Dx()*r.Dy())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		at := c.mask.PixOffset(r.Min.X, y)
		first = append(first, c.mask.Pix[at:at+r.Dx()]...)
	}
	o := c.cover(b).Intersect(r)
	for y := o.Min.Y; y < o.Max.Y; y++ {
		for x := o.Min.X; x < o.Max.X; x++ {
			in := uint32(first[(y-r.Min.Y)*r.Dx()+x-r.Min.X]) * uint32(c.mask.AlphaAt(x, y).A) / 255
			c.blend(x, y, p(x, y), uint8(in)) //nolint:gosec // a part of a byte
		}
	}
}

// trace draws a line with round ends and corners. All pieces turn the same way round, so that they
// add up where they overlap.
func (c *canvas) trace(points []point, width float64, p paint) {
	if s := stroke(points, width); len(s) > 0 {
		c.fill(s, p)
	}
}

func stroke(points []point, width float64) shape {
	var s shape
	for i, a := range points {
		s = append(s, circle(a, width/2))
		if i == 0 {
			continue
		}
		b := points[i-1]
		length := math.Hypot(a.X-b.X, a.Y-b.Y)
		if length == 0 {
			continue
		}
		x, y := (a.Y-b.Y)/length*width/2, (b.X-a.X)/length*width/2
		s = append(s, []point{{a.X + x, a.Y + y}, {b.X + x, b.Y + y}, {b.X - x, b.Y - y}, {a.X - x, a.Y - y}})
	}
	return s
}

func circle(m point, r float64) []point {
	n := min(max(int(r*2), 12), 96)
	out := make([]point, n)
	for i := range out {
		sin, cos := math.Sincos(-2 * math.Pi * float64(i) / float64(n))
		out[i] = point{m.X + r*cos, m.Y + r*sin}
	}
	return out
}

type rect struct{ X, Y, W, H float64 }

// round returns a rectangle with round corners.
func (r rect) round(radius float64) shape {
	radius = max(min(radius, r.W/2, r.H/2), 0)
	n := max(int(radius/2), 4)
	var out []point
	for k, m := range []point{{r.X + r.W - radius, r.Y + radius}, {r.X + radius, r.Y + radius}, {r.X + radius, r.Y + r.H - radius}, {r.X + r.W - radius, r.Y + r.H - radius}} {
		for i := range n + 1 {
			sin, cos := math.Sincos(-math.Pi / 2 * (float64(k) + float64(i)/float64(n)))
			out = append(out, point{m.X + radius*cos, m.Y + radius*sin})
		}
	}
	return shape{out}
}

// shadow darkens softly around a rectangle with round corners.
func (c *canvas) shadow(r rect, radius, size float64, dark color.NRGBA) {
	area := image.Rect(int(r.X-size), int(r.Y-size), int(r.X+r.W+size), int(r.Y+r.H+size)).Intersect(c.img.Rect)
	for y := area.Min.Y; y < area.Max.Y; y++ {
		dy := max(math.Abs(float64(y)-r.Y-r.H/2)-r.H/2+radius, 0)
		for x := area.Min.X; x < area.Max.X; x++ {
			dx := max(math.Abs(float64(x)-r.X-r.W/2)-r.W/2+radius, 0)
			if out := math.Hypot(dx, dy) - radius; out < size {
				part := 1 - max(out, 0)/size
				c.blend(x, y, dark, uint8(255*part*part))
			}
		}
	}
}
