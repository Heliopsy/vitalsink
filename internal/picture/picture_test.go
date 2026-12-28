package picture

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func icon(t testing.TB, inner string) Icon {
	t.Helper()
	i, err := ParseIcon(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">` + inner + `</svg>`)
	if err != nil {
		t.Fatal(err)
	}
	return i
}

// samples have invented figures. Each kind of content is there once.
func samples(t testing.TB) map[string]Card {
	t.Helper()
	moon := icon(t, `<path d="M20 14.5A8.5 8.5 0 0 1 9.5 4 8.5 8.5 0 1 0 20 14.5Z"/>`)
	flash := icon(t, `<path d="M13 3 5 13.5h6L10.5 21 19 10.5h-6.2L13 3Z"/>`)
	heart := icon(t, `<path d="M12 20s-7.5-4.6-9-9.3C2 7.3 4.2 4.5 7.3 4.5c2 0 3.6 1.1 4.7 2.9 1.1-1.8 2.7-2.9 4.7-2.9 3.1 0 5.3 2.8 4.3 6.2C19.5 15.4 12 20 12 20Z"/>`)
	steps := &Chart{Kind: "bars", Height: 176, Grid: []Mark{{Y: 176, Text: "0"}, {Y: 97, Text: "5,000"}, {Y: 18, Text: "10,000"}}}
	pulse := &Chart{Kind: "line", Height: 176, Grid: []Mark{{Y: 176, Text: "50"}, {Y: 18, Text: "60"}}, Legend: []Key{{"band", "Normal range"}}}
	line, low, high := "", "", ""
	for i := range 30 {
		x := (float64(i) + .5) / 30
		h := 90 + 50*math.Sin(float64(i)*1.7)
		class := "pale"
		if i == 23 {
			class = "s1"
		}
		if i%7 != 3 {
			steps.Bars = append(steps.Bars, Bar{x - .01, .02, 176 - h, h + 8, class})
		}
		command := "L"
		if i == 0 {
			command = "M"
		}
		line += fmt.Sprintf("%s%.1f %.1f", command, x*1000, 90+40*math.Sin(float64(i)*.9))
		low += fmt.Sprintf("%s%.1f %.1f", command, x*1000, 130+5*math.Sin(float64(i)/4))
		high = fmt.Sprintf("L%.1f %.1f", x*1000, 60+5*math.Sin(float64(i)/4)) + high
		pulse.Dots = append(pulse.Dots, Mark{X: x, Y: 90 + 40*math.Sin(float64(i)*.9), Class: "s1"})
	}
	pulse.Lines, pulse.Bands = []Path{{"s1", line}}, []Path{{"band", low + high + "Z"}}
	steps.Values = []Mark{{X: 23.5 / 30, Y: 30, Align: .5, Text: "11,204"}}
	steps.Labels = []Mark{{X: .1, Align: .5, Text: "1 Dec"}, {X: .9, Align: .5, Text: "28 Dec"}}
	var route []Point
	for i := range 200 {
		a := float64(i) / 200 * 5.4
		route = append(route, Point{(2 + math.Sin(3*a)/2) * math.Cos(a), (1.2 + math.Cos(2*a)/3) * math.Sin(a)})
	}
	return map[string]Card{
		"steps":   {Icon: flash, Area: "activity", Title: "Steps", Value: "11,204", Text: "a day on average", Chart: steps, Name: "Nana", Date: "28 December 2026"},
		"pulse":   {Icon: heart, Area: "heart", Title: "Resting pulse", Value: "54", Unit: "bpm", Text: "on average", Chart: pulse},
		"sleep":   {Icon: moon, Area: "sleep", Title: "Sleep", Value: "7 h 42 min", Text: "asleep", Date: "Monday, 28 December", Lanes: []Lane{{"awake", "Awake", "24 min", []Span{{0, .04}, {.5, .03}}}, {"rem", "REM", "1 h 36 min", []Span{{.2, .1}, {.7, .2}}}, {"light", "Light", "4 h 2 min", []Span{{.05, .15}, {.4, .1}, {.55, .15}}}, {"deep", "Deep", "1 h 28 min", []Span{{.3, .1}}}}},
		"workout": {Icon: flash, Area: "activity", Title: "Running", Value: "7.42", Unit: "km", Facts: []Fact{{"Time", "42 min", ""}, {"Average pace", "5:40", "min/km"}, {"Average pulse", "146", "bpm"}}, Route: [][]Point{route[:80], route[90:]}, Name: "Анна-Мария Константинопольская-Преображенская", Date: "27 December"},
		"week":    {Icon: flash, Area: "activity", Title: "My week", Rows: []Row{{moon, "sleep", "Sleep", "7 h 31 min a night"}, {flash, "activity", "Steps", "9,310 a day"}, {flash, "activity", "Workouts", "3, 2 h 14 min"}}, Name: "Nana"},
	}
}

// With PICTURES=<directory> the pictures are written there, to look at them.
func TestSamples(t *testing.T) {
	for name, c := range samples(t) {
		for _, o := range []Options{{}, {Dark: true}, {Tall: true}, {Dark: true, Tall: true}} {
			var b bytes.Buffer
			if err := PNG(&b, c, o); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			img, err := png.Decode(bytes.NewReader(b.Bytes()))
			w, h := o.Size()
			if err != nil || img.Bounds().Dx() != w || img.Bounds().Dy() != h {
				t.Errorf("%s: %v, %v", name, img.Bounds(), err)
			}
			if b.Len() > 1<<20 {
				t.Errorf("%s: %d bytes", name, b.Len())
			}
			if dir := os.Getenv("PICTURES"); dir != "" {
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-dark=%t-tall=%t.png", name, o.Dark, o.Tall)), b.Bytes(), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func BenchmarkTall(b *testing.B) {
	c := samples(b)["steps"]
	for b.Loop() {
		if err := PNG(&bytes.Buffer{}, c, Options{Tall: true}); err != nil {
			b.Fatal(err)
		}
	}
}

// chunks lists the parts of a PNG file.
func chunks(b []byte) (names []string) {
	for b = b[8:]; len(b) >= 12; {
		n := int(binary.BigEndian.Uint32(b))
		names = append(names, string(b[4:8]))
		b = b[12+n:]
	}
	return names
}
