package web

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// A chart is a row of slots, one per day, week, hour or moment. Everything horizontal is in
// percent and everything vertical in pixels, so a chart fits any width and its text keeps its
// size. NaN stands for "no data": it leaves a gap and is never bridged by a line.

const (
	plotHeight  = 176.0
	sparkHeight = 52.0
	plotTop     = 18.0 // room for the highest mark and its label
	axisHeight  = 24.0
)

var none = math.NaN()

func missing(v float64) bool { return math.IsNaN(v) }

type slot struct {
	Label   string
	Today   bool   // nothing is missing yet
	Partial bool   // today, for figures that still grow
	Note    string // what the person wrote about these days
}

// tick is a label below the chart, in the middle of a slot.
type tick struct {
	Slot int
	Text string
}

// series is one figure per slot. Class sets its color.
type series struct {
	Name, Class string
	Values      []float64
}

// plot says what to draw. The kinds are:
//   - bars: from zero, several series are stacked
//   - line: Low and High are a band behind it
//   - dots: the first series as dots, the second as a line
//   - range: a bar from Low to High, the first series as a dot in it
type plot struct {
	Title, Hue, Kind string
	Series           []series
	Low, High        []float64
	RangeName        string
	Target           float64 // 0 for none
	TargetName       string
	Slots            []slot
	Ticks            []tick
	Format           func(float64) string         // for the table and the tooltip
	Unit             string                       // the end of what Format returns, written once for a range
	Axis             func(v, most float64) string // short, for the scale. most is its upper end
	Steps            []float64                    // allowed distances between lines of the scale
	Span             float64                      // least height of the scale, so that noise does not look like a cliff
	Gap              int                          // shorter runs of missing slots are normal and not shaded
	Zero             bool                         // the scale contains zero, for differences
	Down             bool                         // the scale grows downwards, for times of a night
	Height           float64
	First            string // name of the first column of the table
}

type chart struct {
	Title, Hue, Kind string
	Headline         *headline
	Notes            []string
	Height, Full     float64
	Slots            int
	Grid             []gridLine
	Labels           []axisLabel
	Shaded           []box
	Noted            []box // days with a note, below the picture
	Bars             []box
	Bands, Lines     []path
	Dots             []dot
	Marks            []mark
	Target           *gridLine
	Legend           []legend
	Columns          []legend
	Rows             []tableRow
	Missing          bool
	Share            *offer
}

type headline struct{ Value, Unit, Text string }

type (
	gridLine  struct{ Y, TextY, Text string }
	axisLabel struct{ X, Anchor, Text string }
	box       struct{ X, Width, Y, Height, Class string }
	path      struct{ Class, D string }
	dot       struct{ X, Y, Class string }
	mark      struct{ X, Y, Anchor, Text, Class string } // words beside their place
	legend    struct{ Class, Text string }
	tableRow  struct {
		Slot  int
		Label string
		Note  string
		Cells []string // empty without data
	}
)

func px(v float64) string { return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64) }

func percent(v float64) string {
	return strconv.FormatFloat(math.Round(v*10000)/100, 'f', -1, 64) + "%"
}

// scale returns round limits with at most five steps between them.
func scale(low, high float64, steps []float64) (from, to, step float64) {
	fits := func(s float64) bool { return math.Ceil(high/s-1e-9)-math.Floor(low/s+1e-9) <= 5 }
	for _, s := range steps {
		if step = s; fits(s) {
			break
		}
	}
	if len(steps) == 0 || !fits(step) {
		for step = math.Pow(10, math.Floor(math.Log10(math.Max(high-low, 1e-6)))-1); ; step *= 10 {
			if fits(step) {
				break
			}
			if fits(2 * step) {
				step *= 2
				break
			}
			if step >= 10 && fits(2.5*step) {
				step *= 2.5
				break
			}
			if fits(5 * step) {
				step *= 5
				break
			}
		}
	}
	return math.Floor(low/step+1e-9) * step, math.Ceil(high/step-1e-9) * step, step
}

// limits returns the lowest and highest value to show.
func (p *plot) limits() (low, high float64, ok bool) {
	low, high = math.Inf(1), math.Inf(-1)
	add := func(values []float64) {
		for _, v := range values {
			if !missing(v) {
				low, high = min(low, v), max(high, v)
			}
		}
	}
	if p.Kind == "bars" {
		add(p.sums())
		low = 0
		if p.Target > 0 {
			high = max(high, p.Target)
		}
		return low, max(high, 1), !math.IsInf(high, -1)
	}
	for _, s := range p.Series {
		add(s.Values)
	}
	ok = !math.IsInf(low, 1)
	add(p.Low)
	add(p.High)
	if p.Zero && ok {
		low, high = min(low, 0), max(high, 0)
	}
	if p.Kind == "range" {
		ok = !math.IsInf(low, 1)
	}
	if grow := (p.Span - (high - low)) / 2; ok && grow > 0 {
		low, high = max(low-grow, min(low, 0)), high+grow
	}
	return low, high, ok
}

// sums adds up the stacked series of each slot.
func (p *plot) sums() []float64 {
	out := make([]float64, len(p.Slots))
	for i := range out {
		out[i] = none
		for _, s := range p.Series {
			if v := s.Values[i]; !missing(v) {
				if missing(out[i]) {
					out[i] = 0
				}
				out[i] += v
			}
		}
	}
	return out
}

func (p *plot) empty(i int) bool {
	if p.Kind == "range" {
		return missing(p.Low[i])
	}
	if p.Kind == "dots" {
		return missing(p.Series[0].Values[i])
	}
	for _, s := range p.Series {
		if !missing(s.Values[i]) {
			return false
		}
	}
	return true
}

// draw returns nil if there is nothing to show.
func (p plot) draw() *chart {
	low, high, ok := p.limits()
	if !ok {
		return nil
	}
	if p.Height == 0 {
		p.Height = plotHeight
	}
	from, to, step := scale(low, high, p.Steps)
	n := float64(len(p.Slots))
	y := func(v float64) float64 {
		part := (to - v) / (to - from)
		if p.Down {
			part = 1 - part
		}
		return plotTop + part*(p.Height-plotTop)
	}
	middle := func(i int) float64 { return (float64(i) + 0.5) / n }
	c := &chart{Title: p.Title, Hue: p.Hue, Kind: p.Kind, Height: p.Height, Full: p.Height + axisHeight, Slots: len(p.Slots)}

	// The limits stay close to the values, but more than four numbers are only noise.
	first, every := from, step
	if (to-from)/step > 3.5 {
		every = 2 * step
		first = math.Ceil(from/every-1e-9)*every + 0 // plus 0 turns -0 into 0
	}
	for v := first; v <= to+step/2; v += every {
		c.Grid = append(c.Grid, gridLine{px(y(v)), px(y(v) + 4), p.Axis(v, to)})
	}
	for _, t := range p.Ticks {
		l := axisLabel{percent(middle(t.Slot)), "middle", t.Text}
		// A label at the edge would be cut off.
		if at := middle(t.Slot); at < 0.08 && n > 8 {
			l.X, l.Anchor = "0", "start"
		} else if at > 0.92 && n > 8 {
			l.X, l.Anchor = "100%", "end"
		}
		c.Labels = append(c.Labels, l)
	}
	for i := 0; i < len(p.Slots); i++ {
		start := i
		for i < len(p.Slots) && p.empty(i) {
			i++
		}
		if i-start >= max(p.Gap, 1) && !p.Slots[start].Today {
			b := box{X: percent(float64(start) / n), Width: percent(float64(i-start) / n)}
			if part := float64(i-start) / n; part > 0.3 {
				// So large that a shade would be the loudest thing in the picture. Words are calmer.
				b.Class = "long"
				if p.Height == plotHeight {
					c.Marks = append(c.Marks, mark{percent(float64(start+i) / 2 / n), px(p.Height / 2), "middle", "No data", "quiet"})
				}
			} else {
				c.Missing = true
			}
			c.Shaded = append(c.Shaded, b)
		}
	}

	for i := 0; i < len(p.Slots); i++ {
		start := i
		for i+1 < len(p.Slots) && p.Slots[i+1].Note == p.Slots[start].Note {
			i++
		}
		if p.Slots[start].Note != "" {
			c.Noted = append(c.Noted, box{X: percent(float64(start) / n), Width: percent(float64(i+1-start) / n), Y: px(p.Height + 2)})
		}
	}

	switch p.Kind {
	case "bars":
		p.bars(c, y)
	case "range":
		x, width := p.barWidth()
		for i := range p.Slots {
			if p.empty(i) {
				continue
			}
			top, bottom := min(y(p.Low[i]), y(p.High[i])), max(y(p.Low[i]), y(p.High[i]))
			// The same lowest and highest value still needs a mark.
			top, bottom = min(top, bottom-3), max(bottom, top+3)
			c.Bars = append(c.Bars, box{percent(x(i)), percent(width), px(top), px(bottom - top), "s1" + p.partial(i)})
		}
		for _, s := range p.Series {
			c.addDots(s.Values, s.Class, y, middle)
		}
	default:
		if p.Low != nil {
			c.Bands = band(p.Low, p.High, y, middle)
		}
		for k, s := range p.Series {
			if p.Kind == "dots" && k == 0 {
				continue
			}
			c.Lines = append(c.Lines, path{s.Class, curve(s.Values, y, middle)})
			if p.Kind == "line" {
				c.addDots(lonely(s.Values, len(p.Slots) <= 31), s.Class, y, middle)
			}
		}
		if p.Kind == "dots" {
			c.addDots(p.Series[0].Values, p.Series[0].Class, y, middle)
		}
	}
	if p.Height == plotHeight {
		p.mark(c, y, middle)
	}
	if p.Target > 0 {
		c.Target = &gridLine{px(y(p.Target)), px(y(p.Target) - 5), p.TargetName + " " + p.Format(p.Target)}
	}
	p.table(c)
	return c
}

// mark writes one value into the picture: the last one of a line, the highest of bars.
func (p *plot) mark(c *chart, y func(float64) float64, x func(int) float64) {
	if p.Kind == "range" || p.Zero || p.Kind != "dots" && len(p.Series) > 1 {
		return
	}
	at, from := -1, p.Series[len(p.Series)-1].Values
	for i, v := range from {
		if !missing(v) && (p.Kind != "bars" || v > 0 && !p.Slots[i].Partial && (at < 0 || v > from[at])) {
			at = i
		}
	}
	if at < 0 {
		return
	}
	m := mark{percent(x(at)), px(y(from[at]) - 8), "middle", strings.TrimSuffix(p.Format(from[at]), p.Unit), "direct"}
	// A line that comes from above would run through the label.
	if p.Kind != "bars" {
		in := days{}
		for i := max(at-1-len(from)/12, 0); i < at; i++ {
			if !missing(from[i]) {
				in[i] = figure{Value: from[i]}
			}
		}
		if below := y(from[at]) + 19; len(in) > 0 && below < p.Height && y(mean(in.window(0, at))) < y(from[at]) {
			m.Y = px(below)
		}
	}
	if x(at) > 0.92 {
		m.X, m.Anchor = "100%", "end"
	} else if x(at) < 0.08 {
		m.X, m.Anchor = "0", "start"
	}
	c.Marks = append(c.Marks, m)
}

func (p *plot) partial(i int) string {
	if p.Slots[i].Partial {
		return " partial"
	}
	return ""
}

// barWidth leaves more air when there are few bars, so that they stay slim.
func (p *plot) barWidth() (left func(int) float64, width float64) {
	n := float64(len(p.Slots))
	part := 0.72
	switch {
	case n <= 8:
		part = 0.3
	case n <= 31:
		part = 0.6
	}
	return func(i int) float64 { return (float64(i) + (1-part)/2) / n }, part / n
}

func (p *plot) bars(c *chart, y func(float64) float64) {
	x, width := p.barWidth()
	for i := range p.Slots {
		base := 0.0
		for k, s := range p.Series {
			v := s.Values[i]
			if missing(v) || v <= 0 {
				continue
			}
			top, bottom := y(base+v), y(base)
			base += v
			b := box{percent(x(i)), percent(width), px(top), "", s.Class + p.partial(i)}
			if len(p.Series) == 1 {
				// The rounded lower end is below the edge of the picture and cut off there.
				bottom += 8
			} else if k > 0 {
				bottom-- // a line of the background between the parts of a stack
			}
			b.Height = px(max(bottom-top, 1))
			c.Bars = append(c.Bars, b)
		}
	}
}

func (c *chart) addDots(values []float64, class string, y func(float64) float64, x func(int) float64) {
	for i, v := range values {
		if !missing(v) {
			c.Dots = append(c.Dots, dot{percent(x(i)), px(y(v)), class})
		}
	}
}

// lonely keeps the values that a line would not show, because both neighbours are missing.
func lonely(values []float64, all bool) []float64 {
	if all {
		return values
	}
	out := make([]float64, len(values))
	last := 0
	for i, v := range values {
		out[i] = none
		if missing(v) {
			continue
		}
		last = i
		if (i == 0 || missing(values[i-1])) && (i == len(values)-1 || missing(values[i+1])) {
			out[i] = v
		}
	}
	out[last] = values[last]
	return out
}

// Paths are drawn in a picture that is 1000 units wide and stretched to the real width.
func point(command string, x, y float64) string { return command + px(x*1000) + " " + px(y) }

func curve(values []float64, y func(float64) float64, x func(int) float64) string {
	var b strings.Builder
	pen := false
	for i, v := range values {
		if missing(v) {
			pen = false
			continue
		}
		command := "M"
		if pen {
			command = "L"
		}
		b.WriteString(point(command, x(i), y(v)))
		pen = true
	}
	return b.String()
}

func band(low, high []float64, y func(float64) float64, x func(int) float64) []path {
	var out []path
	half := x(0) // half a slot, so that a single day has a width
	for i := 0; i < len(low); i++ {
		if missing(low[i]) || missing(high[i]) {
			continue
		}
		start := i
		var top, bottom strings.Builder
		top.WriteString(point("M", x(i)-half, y(high[i])))
		for ; i < len(low) && !missing(low[i]) && !missing(high[i]); i++ {
			top.WriteString(point("L", x(i), y(high[i])))
		}
		last := i - 1
		top.WriteString(point("L", x(last)+half, y(high[last])))
		bottom.WriteString(point("L", x(last)+half, y(low[last])))
		for k := last; k >= start; k-- {
			bottom.WriteString(point("L", x(k), y(low[k])))
		}
		bottom.WriteString(point("L", x(start)-half, y(low[start])))
		out = append(out, path{"band", top.String() + bottom.String() + "Z"})
	}
	return out
}

// table holds the same values as the picture, newest first. The tooltip reads them there.
func (p *plot) table(c *chart) {
	for _, s := range p.Series {
		if s.Name != "" {
			c.Columns = append(c.Columns, legend{s.Class, s.Name})
		}
	}
	if p.Low != nil {
		c.Columns = append(c.Columns, legend{"band", p.RangeName})
	}
	stacked := p.Kind == "bars" && len(p.Series) > 1
	if len(p.Series) > 1 || (p.Kind == "line" && p.Low != nil) || (p.Kind == "range" && len(p.Series) > 0) {
		c.Legend = c.Columns
		// The title says what the only line or bar is.
		if p.Kind == "range" {
			c.Legend = c.Columns[:len(p.Series)]
		} else if len(p.Series) == 1 {
			c.Legend = c.Columns[1:]
		}
	}
	if stacked {
		c.Columns = append(c.Columns, legend{"", "Together"})
	}
	if p.First == "" {
		p.First = "Day"
	}
	c.Columns = append([]legend{{"", p.First}}, c.Columns...)
	sums := p.sums()
	cell := func(v float64) string {
		if missing(v) {
			return "–"
		}
		return p.Format(v)
	}
	for i := len(p.Slots) - 1; i >= 0; i-- {
		r := tableRow{Slot: i, Label: p.Slots[i].Label, Note: p.Slots[i].Note}
		if p.Slots[i].Partial {
			r.Label += ", so far"
		}
		if !p.empty(i) {
			for _, s := range p.Series {
				if s.Name != "" {
					r.Cells = append(r.Cells, cell(s.Values[i]))
				}
			}
			if p.Low != nil {
				text := "–"
				if !missing(p.Low[i]) {
					text = strings.TrimSuffix(p.Format(p.Low[i]), p.Unit) + " to " + p.Format(p.High[i])
				}
				r.Cells = append(r.Cells, text)
			}
			if stacked {
				r.Cells = append(r.Cells, cell(sums[i]))
			}
		}
		c.Rows = append(c.Rows, r)
	}
}

// Span is the number of columns, for rows without data.
func (c *chart) Span() int { return len(c.Columns) - 1 }

// number writes 1234.5 as 1,234.5.
func number(v float64, digits int) string {
	s := strconv.FormatFloat(math.Abs(v), 'f', digits, 64)
	whole, rest, _ := strings.Cut(s, ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if rest != "" {
		whole += "." + rest
	}
	if v < 0 && strings.Trim(whole, "0.,") != "" {
		return "−" + whole
	}
	return whole
}

// short is for the scale. From 10,000 on, all of it is in thousands.
func short(v, most float64) string {
	if most >= 10000 && v != 0 {
		return strconv.FormatFloat(math.Round(v/100)/10, 'f', -1, 64) + "k"
	}
	if math.Abs(v) >= 1000 {
		return number(v, 0)
	}
	return strings.Replace(strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64), "-", "−", 1)
}

// duration writes minutes as "7 h 12 min".
func duration(minutes float64) string {
	m := int(math.Round(math.Abs(minutes)))
	switch {
	case m < 60:
		return fmt.Sprintf("%d min", m)
	case m%60 == 0:
		return fmt.Sprintf("%d h", m/60)
	}
	return fmt.Sprintf("%d h %d min", m/60, m%60)
}

func hours(minutes float64) string {
	return strconv.FormatFloat(math.Round(minutes/6)/10, 'f', -1, 64) + " h"
}
