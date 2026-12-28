// Package apple reads export.zip of the Health app on the iPhone: export.xml and the
// routes of workouts as GPX files.
package apple

import (
	"archive/zip"
	"bytes"
	"cmp"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unique"

	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Name is the adapter's name in raw_message.
const Name = "apple-export"

const (
	kindXML = "xml"
	root    = "HealthData"

	// A message is closed when it reaches this size. Only one long workout can make it
	// longer, by at most the limits below.
	maxMessage = 1 << 20
	maxElement = 4 << 20
	maxRoutes  = 16 << 20 // of one workout, about 24 hours

	// The file is read twice, and this is what the first round may remember.
	maxSegments = 1_000_000 // parts of sleep
	maxWorkouts = 100_000

	// A night with more parts than this is cut. Then the rest is a night of its own.
	maxNight = 2000
	// Nights that are open at the same time. Usually it is one per source.
	maxOpen = 64 << 20

	maxPulse    = 50_000 // of one workout
	maxAllPulse = 3_000_000

	maxNames = 500 // of unknown types
)

// The app starts a new sleep after the same pause.
const pause = 30 * time.Minute

// Detect says whether there is an export of the Health app. The name of the file depends
// on the language of the phone, so it looks at the first bytes of each XML file.
func Detect(fsys fs.FS) bool {
	names, err := exports(fsys)
	return err == nil && len(names) > 0
}

func exports(fsys fs.FS) ([]string, error) {
	var out []string
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if slices.Contains([]string{"workout-routes", "electrocardiograms", "clinical-records"}, d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		lower := strings.ToLower(name)
		if !strings.HasSuffix(lower, ".xml") || strings.HasSuffix(lower, "_cda.xml") || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		f, err := fsys.Open(name)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		head, err := io.ReadAll(io.LimitReader(f, 4<<10))
		if err != nil && !damaged(err) {
			return err
		}
		if bytes.Contains(head, []byte("<!DOCTYPE HealthData")) || bytes.Contains(head, []byte("<HealthData")) {
			out = append(out, name)
		}
		return nil
	})
	return out, err
}

// Read passes all elements and files on as messages of about 1 MB, always the same ones for
// the same export. Its memory does not grow
// with the file, apart from a few bytes for each part of a sleep and each heart rate during
// a workout.
func Read(ctx context.Context, fsys fs.FS, emit func(ingest.Message) error) error {
	names, err := exports(fsys)
	if err != nil {
		return fmt.Errorf("list files: %w", err)
	}
	if len(names) == 0 {
		return errors.New("no export.xml of the Health app")
	}
	used := map[string]bool{}
	for _, name := range names {
		used[name] = true
		r := reader{ctx: ctx, fsys: fsys, name: name, emit: emit, skipped: map[string]int{}, used: used}
		if err := r.all(); err != nil {
			return err
		}
	}
	return others(ctx, fsys, used, emit)
}

// others keeps the files next to the XML: electrocardiograms, documents of doctors, and
// routes that belong to no workout.
func others(ctx context.Context, fsys fs.FS, used map[string]bool, emit func(ingest.Message) error) error {
	k := keep.Files{FS: fsys, Emit: func(m ingest.Message) error {
		m.Adapter = Name
		return emit(m)
	}}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil || d.IsDir() || used[name] || strings.HasPrefix(d.Name(), ".") {
			return err
		}
		folder := path.Base(path.Dir(name))
		label := map[string]string{"electrocardiograms": "electrocardiograms", "clinical-records": "documents of doctors",
			"workout-routes": "routes without a workout"}[folder]
		if strings.HasSuffix(strings.ToLower(name), "_cda.xml") {
			label = "export_cda.xml, a second form of some values"
		}
		return k.Add(name, path.Join(folder, d.Name()), cmp.Or(label, "other files"))
	})
	if err != nil {
		return err
	}
	return k.Flush()
}

type (
	reader struct {
		ctx     context.Context
		fsys    fs.FS
		name    string
		emit    func(ingest.Message) error
		body    []byte
		date    []byte          // the ExportDate element
		skipped map[string]int  // not stored, and how often
		used    map[string]bool // files that are in a message

		nights   []night
		workouts []workout
		latest   []int64 // the latest end of this and all earlier workouts
		open     int     // bytes in the parts of all nights
		pulses   int
	}
	// origin tells sources apart, like the parser does.
	origin  struct{ device, app string }
	segment struct {
		origin
		start, end, created int64
	}
	night struct {
		origin
		start, end, version int64
		count               int // parts that are still to come
		parts               []byte
	}
	workout struct {
		start, end int64
		pulse      []pulse
	}
	pulse struct {
		at  int64
		bpm float32
		app unique.Handle[string]
	}
)

func (r *reader) all() error {
	var segments []segment
	// Totals of whole days come first. Without a choice by the operator, combined days
	// show the source that was there first.
	err := r.each(func(e element) error {
		switch e.name {
		case "ExportDate":
			r.date = bytes.Clone(e.raw)
		case "Me":
			return r.add(e.raw) // birth date, sex and blood group
		case "ActivitySummary":
			return r.add(e.raw)
		case "Workout":
			if start, end, ok := parseTag(e.raw[:e.head]).span(); ok && len(r.workouts) < maxWorkouts {
				r.workouts = append(r.workouts, workout{start: start.Unix(), end: end.Unix()})
			}
		case "Record":
			if s, ok := sleepSegment(e); ok && len(segments) < maxSegments {
				segments = append(segments, s)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := r.flush(); err != nil {
		return err
	}
	clear(r.skipped) // the second round counts the same again
	r.nights = group(segments)
	slices.SortFunc(r.workouts, func(a, b workout) int { return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.end, b.end)) })
	r.workouts = slices.CompactFunc(r.workouts, func(a, b workout) bool { return a.start == b.start && a.end == b.end })
	latest := int64(math.MinInt64)
	for _, w := range r.workouts {
		latest = max(latest, w.end)
		r.latest = append(r.latest, latest)
	}

	if err := r.each(r.second); err != nil {
		return err
	}
	if err := r.closeNights(); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(r.skipped)) {
		if err := r.add(fmt.Appendf(nil, "<Skipped type=%s count=\"%d\"/>", quote(name), r.skipped[name])); err != nil {
			return err
		}
	}
	return r.flush()
}

func (r *reader) each(do func(element) error) error {
	f, err := r.fsys.Open(r.name)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	s, err := split(f, root, maxElement)
	for err == nil {
		if err = r.ctx.Err(); err != nil {
			break
		}
		var e element
		if e, err = s.next(); err == nil {
			err = do(e)
		}
	}
	if !errors.Is(err, io.EOF) && !damaged(err) {
		return err
	}
	if s == nil || !s.complete {
		r.skip("file ends too early", 1)
	}
	if s != nil {
		r.skip("broken element", s.broken)
		r.skip("element too long", s.long)
	}
	return nil
}

func (r *reader) skip(name string, n int) {
	if _, ok := r.skipped[name]; !ok && len(r.skipped) >= maxNames {
		name = "other"
	}
	if n > 0 {
		r.skipped[name] += n
	}
}

// second sees everything again, now that the nights and workouts are known.
func (r *reader) second(e element) error {
	switch e.name {
	case "Workout":
		return r.workout(e)
	case "ExportDate", "Me", "ActivitySummary":
		return nil
	case "Record":
	default:
		return r.add(e.raw)
	}
	a := parseTag(e.raw[:e.head])
	kind := a.get("type")
	if kind == sleepType {
		return r.sleep(e)
	}
	if kind == pulseType {
		r.pulse(a)
	}
	return r.add(e.raw)
}

func sleepSegment(e element) (segment, bool) {
	if !bytes.Contains(e.raw[:e.head], []byte(sleepType)) {
		return segment{}, false // saves most of the time of the first round
	}
	a := parseTag(e.raw[:e.head])
	if a.get("type") != sleepType {
		return segment{}, false
	}
	start, end, ok := a.span()
	// Nobody sleeps for days, and one such record would join many nights.
	if !ok || end.Sub(start) > 24*time.Hour {
		return segment{}, false
	}
	src := a.source()
	return segment{origin{src.Device, src.App}, start.Unix(), end.Unix(), a.version(end).Unix()}, true
}

func (o origin) compare(p origin) int {
	return cmp.Or(cmp.Compare(o.app, p.app), cmp.Compare(o.device, p.device))
}

// group makes nights out of parts, for each source on its own. An export always goes back
// to the first day, so a night starts at the same time in a later one.
func group(all []segment) []night {
	slices.SortFunc(all, func(a, b segment) int {
		return cmp.Or(a.compare(b.origin), cmp.Compare(a.start, b.start), cmp.Compare(a.end, b.end), cmp.Compare(a.created, b.created))
	})
	var out []night
	for _, s := range all {
		if n := len(out) - 1; n < 0 || out[n].origin != s.origin || s.start > out[n].end+int64(pause.Seconds()) ||
			out[n].count >= maxNight && s.start > out[n].start {
			out = append(out, night{origin: s.origin, start: s.start, end: s.end, version: s.created})
		}
		n := &out[len(out)-1]
		n.end, n.version = max(n.end, s.end), max(n.version, s.created)
		n.count++
	}
	return out
}

// sleep keeps the parts of a night until it has all of them, because which stage counts
// can only be said when all are there.
func (r *reader) sleep(e element) error {
	s, ok := sleepSegment(e)
	i, found := slices.BinarySearchFunc(r.nights, s, func(n night, s segment) int {
		return cmp.Or(n.compare(s.origin), cmp.Compare(n.start, s.start))
	})
	if !found {
		i--
	}
	if !ok || i < 0 || r.nights[i].origin != s.origin {
		return r.add(e.raw)
	}
	n := &r.nights[i]
	n.parts = append(n.parts, e.raw...)
	n.count--
	r.open += len(e.raw)
	if n.count == 0 {
		return r.closeNight(n)
	}
	if r.open > maxOpen {
		return r.closeNights()
	}
	return nil
}

func (r *reader) closeNight(n *night) error {
	if len(n.parts) == 0 {
		return nil
	}
	body := fmt.Appendf(nil, `<Night start="%d" end="%d" version="%d">`, n.start, n.end, n.version)
	body = append(append(body, n.parts...), "</Night>"...)
	r.open -= len(n.parts)
	n.parts = nil
	return r.add(body)
}

func (r *reader) closeNights() error {
	for i := range r.nights {
		if err := r.closeNight(&r.nights[i]); err != nil {
			return err
		}
	}
	return nil
}

// pulse remembers a heart rate for the curve of each workout it belongs to. The app writes
// all records before the workouts.
func (r *reader) pulse(a attributes) {
	start, _, ok := a.span()
	bpm, err := strconv.ParseFloat(a.get("value"), 32)
	if !ok || err != nil || a.get("unit") != "count/min" {
		return
	}
	at := start.Unix()
	i, _ := slices.BinarySearchFunc(r.workouts, at+1, func(w workout, t int64) int { return cmp.Compare(w.start, t) })
	// More than a few workouts at the same time are not real, and must not take time.
	for n := 0; n < 8 && i > 0 && r.latest[i-1] >= at; n++ {
		i--
		w := &r.workouts[i]
		if w.end >= at && len(w.pulse) < maxPulse && r.pulses < maxAllPulse {
			w.pulse = append(w.pulse, pulse{at, float32(bpm), unique.Make(a.get("sourceName"))})
			r.pulses++
		}
	}
}

func (r *reader) workout(e element) error {
	body := append([]byte("<Session>"), e.raw...)
	a := parseTag(e.raw[:e.head])
	if start, end, ok := a.span(); ok {
		i, found := slices.BinarySearchFunc(r.workouts, workout{start: start.Unix(), end: end.Unix()}, func(w, x workout) int {
			return cmp.Or(cmp.Compare(w.start, x.start), cmp.Compare(w.end, x.end))
		})
		if found {
			for _, p := range oneSource(r.workouts[i].pulse, a.get("sourceName")) {
				body = fmt.Appendf(body, `<HeartRate at="%d" bpm="%s"/>`, p.at, strconv.FormatFloat(float64(p.bpm), 'f', -1, 32))
			}
		}
	}
	var routes []string
	inner(e, func(name string, _ int, tag []byte) {
		if name == "FileReference" && len(routes) < 100 {
			routes = append(routes, parseTag(tag).get("path"))
		}
	})
	left := maxRoutes
	for _, name := range routes {
		route, err := r.route(name, left)
		if err != nil {
			return err
		}
		if route == nil {
			r.skip("WorkoutRoute (no readable file)", 1)
		} else {
			r.used[r.routePath(name)] = true
		}
		body = append(body, route...)
		left -= len(route)
	}
	return r.add(append(body, "</Session>"...))
}

// oneSource returns the curve of the device or app that recorded the workout. If it has
// none, the source with the most values takes its place.
func oneSource(all []pulse, app string) []pulse {
	count := map[string]int{}
	for _, p := range all {
		count[p.app.Value()]++
	}
	if count[app] == 0 {
		for _, name := range slices.Sorted(maps.Keys(count)) {
			if count[name] > count[app] {
				app = name
			}
		}
	}
	var out []pulse
	for _, p := range all {
		if p.app.Value() == app {
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(a, b pulse) int { return cmp.Compare(a.at, b.at) })
	return out
}

// routePath cannot leave the folder of the export.
func (r *reader) routePath(name string) string {
	return path.Join(path.Dir(r.name), path.Join("/", name))
}

// route returns the gpx element of a file, or nothing if there is none.
func (r *reader) route(name string, limit int) ([]byte, error) {
	name = r.routePath(name)
	if !strings.HasSuffix(name, ".gpx") || !fs.ValidPath(name) {
		return nil, nil
	}
	f, err := r.fsys.Open(name)
	if errors.Is(err, fs.ErrNotExist) || damaged(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	body, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if damaged(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	from, to := bytes.Index(body, []byte("<gpx")), bytes.LastIndex(body, []byte("</gpx>"))
	if len(body) > limit || from < 0 || to < from {
		return nil, nil
	}
	return body[from : to+len("</gpx>")], nil
}

// add puts an element into the open message.
func (r *reader) add(raw []byte) error {
	if len(r.body) > 0 && len(r.body)+len(raw) > maxMessage {
		if err := r.flush(); err != nil {
			return err
		}
	}
	if len(r.body) == 0 {
		r.body = append([]byte("<"+root+">"), r.date...)
	}
	r.body = append(append(r.body, raw...), '\n')
	return nil
}

func (r *reader) flush() error {
	if len(r.body) == 0 {
		return nil
	}
	body := append(r.body, "</"+root+">"...)
	r.body = nil
	return r.emit(ingest.Message{Adapter: Name, Kind: kindXML, Body: body})
}

func quote(s string) string {
	return `"` + strings.NewReplacer("&", "&amp;", "<", "&lt;", `"`, "&quot;").Replace(s) + `"`
}

// damaged tells a broken file in the archive, which costs only the rest of that file, from
// an error that must stop the import, such as a limit on the unpacked size.
func damaged(err error) bool {
	_, corrupt := errors.AsType[flate.CorruptInputError](err)
	return corrupt || errors.Is(err, zip.ErrChecksum) || errors.Is(err, zip.ErrFormat) ||
		errors.Is(err, zip.ErrAlgorithm) || errors.Is(err, io.ErrUnexpectedEOF)
}
