package picture

import (
	_ "embed"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/text/unicode/norm"
)

// Two weights of Inter, the font of the web app. scripts/picture-fonts.py makes them.
//
//go:embed inter-text.ttf
var textFont []byte

//go:embed inter-bold.ttf
var boldFont []byte

var text, bold = face{must(sfnt.Parse(textFont)), 0}, face{must(sfnt.Parse(boldFont)), -.02}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

type face struct {
	*sfnt.Font
	spacing float64 // between letters, for a size of 1
}

// pen reuses what reading a font needs.
type pen struct{ buffer sfnt.Buffer }

// All outlines are read in the units of the font and enlarged afterwards.
func (f face) unit() fixed.Int26_6 { return fixed.Int26_6(f.UnitsPerEm()) }

// layout calls draw with each letter and its place, for a size of 1, and returns the width.
func (p *pen) layout(f face, s string, draw func(sfnt.GlyphIndex, float64)) float64 {
	unit := float64(f.UnitsPerEm())
	x, last, first := 0.0, sfnt.GlyphIndex(0), true
	// Kerning would hide the point in 77.1, so numbers have none.
	kern := !strings.ContainsAny(s, "0123456789")
	for _, r := range norm.NFC.String(s) {
		g, err := f.GlyphIndex(&p.buffer, r)
		if err != nil {
			continue
		}
		if !first {
			x += f.spacing
			if k, err := f.Kern(&p.buffer, last, g, f.unit(), font.HintingNone); kern && err == nil {
				x += float64(k) / unit
			}
		}
		if draw != nil {
			draw(g, x)
		}
		if a, err := f.GlyphAdvance(&p.buffer, g, f.unit(), font.HintingNone); err == nil {
			x += float64(a) / unit
		}
		last, first = g, false
	}
	return x
}

func (c *canvas) width(f face, size float64, s string) float64 { return c.pen.layout(f, s, nil) * size }

const (
	left   = 0.0
	middle = 0.5
	right  = 1.0
)

// write draws one line. y is the line on which the letters stand. It returns the width.
func (c *canvas) write(f face, size, x, y, align float64, s string, p paint) float64 {
	width := c.width(f, size, s)
	x -= width * align
	unit := float64(f.UnitsPerEm())
	c.pen.layout(f, s, func(g sfnt.GlyphIndex, at float64) {
		segments, err := f.LoadGlyph(&c.pen.buffer, g, f.unit(), nil)
		if err != nil {
			return
		}
		place := func(q fixed.Point26_6) point {
			return point{x + (at+float64(q.X)/unit)*size, y + float64(q.Y)/unit*size}
		}
		var s shape
		for _, seg := range segments {
			switch seg.Op {
			case sfnt.SegmentOpMoveTo:
				s = append(s, []point{place(seg.Args[0])})
			case sfnt.SegmentOpLineTo:
				s[len(s)-1] = append(s[len(s)-1], place(seg.Args[0]))
			case sfnt.SegmentOpQuadTo:
				part := s[len(s)-1]
				a, b, d := part[len(part)-1], place(seg.Args[0]), place(seg.Args[1])
				n := min(max(int(math.Sqrt(size)), 3), 16)
				for i := 1; i <= n; i++ {
					t := float64(i) / float64(n)
					u := 1 - t
					part = append(part, point{u*u*a.X + 2*u*t*b.X + t*t*d.X, u*u*a.Y + 2*u*t*b.Y + t*t*d.Y})
				}
				s[len(s)-1] = part
			case sfnt.SegmentOpCubeTo: // not in a TrueType font
			}
		}
		c.fill(s, p)
	})
	return width
}

// fit returns the size at which the text is not wider than the room, but at least the
// smallest one. What is then still too long is cut.
func (c *canvas) fit(f face, size, least, room float64, s string) (float64, string) {
	w := c.width(f, 1, s)
	if w*size <= room {
		return size, s
	}
	if w*least <= room {
		return room / w, s
	}
	for s != "" && c.width(f, least, s+"…") > room {
		_, n := utf8.DecodeLastRuneInString(s)
		s = strings.TrimRight(s[:len(s)-n], " ")
	}
	return least, s + "…"
}

// Writable returns a name as a picture can write it. The font has no emoji, so these are left
// out. It reports false if letters are missing too, because half a name is worse than none.
func Writable(name string) (string, bool) {
	var b strings.Builder
	var p pen
	for _, r := range norm.NFC.String(name) {
		if g, err := text.GlyphIndex(&p.buffer, r); err == nil && g != 0 {
			b.WriteRune(r)
			continue
		}
		emoji := unicode.In(r, unicode.S, unicode.Cf, unicode.Me, unicode.Variation_Selector, unicode.Cn)
		if !emoji {
			return "", false
		}
	}
	s := strings.Join(strings.Fields(b.String()), " ")
	return s, s != ""
}
