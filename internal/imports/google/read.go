// Package google reads the health data in a file of Google Takeout: the folders of Google
// Health, of Fitbit before that, and of Google Fit. Where each fact about the files comes
// from is listed in docs/backfill.md. What is not confirmed there is counted, not read.
package google

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/heliopsy/vitalsink/internal/imports/split"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Name is the adapter of the messages.
const Name = "google-takeout"

// The folders that hold tables. Google names them in English in every language seen so far.
const (
	tables  = "_googledata"        // the end of the name
	exports = "global export data" // JSON of the time before 2025, still part of some files
)

// place says where a file lies: in a product of Google and there in a folder.
type place struct {
	product string // googleHealth, googleFit or empty for everything else
	folder  string // directly in the product, as Google writes it
	parent  string // the innermost folder, in small letters
	base    string // the name in small letters
}

const (
	googleHealth = "health" // also when the folder is still called Fitbit
	googleFit    = "fit"
)

var products = map[string]string{"google health": googleHealth, "fitbit": googleHealth, "fit": googleFit, "google fit": googleFit}

func locate(name string) place {
	parts := strings.Split(name, "/")
	p := place{base: strings.ToLower(parts[len(parts)-1])}
	folders := parts[:len(parts)-1]
	for i, f := range folders {
		// The product is at the top, or below the folder Takeout, or in one that somebody made.
		if product := products[strings.ToLower(f)]; product != "" && i < 3 {
			p.product = product
			if i+1 < len(folders) {
				p.folder = folders[i+1]
			}
			break
		}
	}
	for _, f := range folders {
		f = strings.ToLower(f)
		if p.parent = f; strings.HasSuffix(f, tables) || f == exports {
			break // newer files have one more folder per type below this one
		}
	}
	return p
}

// Detect looks for the folders of the three products.
func Detect(fsys fs.FS) bool {
	found := false
	_ = fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && locate(name).product != "" {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

var dated = regexp.MustCompile(`[-_](\d{4}-\d{2}-\d{2}|\d+)$`)

// stem is the type of data in the name of a file: steps for steps_2026-03-10.csv.
func stem(base string) string {
	return dated.ReplaceAllString(strings.TrimSuffix(base, path.Ext(base)), "")
}

// Kinds of messages that are not named after a table.
const (
	kindSleep     = "sleep"
	kindOldSleep  = "json/sleep"
	kindPoints    = "fit/points"
	kindSession   = "fit/session"
	kindLeft      = "left-out"
	oldJSON       = "json/"
	unknownFormat = "form not known"
)

// oldTables are folders of the time before 2025 with one table per day or month. The first
// two words of the file name tell it from its neighbours.
var oldTables = []struct{ folder, start, kind string }{
	{"heart rate variability", "daily heart rate variability summary", "old/hrv"},
	{"heart rate variability", "daily respiratory rate summary", "old/breathing"},
	{"oxygen saturation (spo2)", "daily spo2", "old/spo2"},
}

type reader struct {
	ctx  context.Context
	fsys fs.FS
	emit func(ingest.Message) error
	left map[string]int
}

// Read cuts the export into messages: rows of a table with their header, or JSON arrays.
func Read(ctx context.Context, fsys fs.FS, emit func(ingest.Message) error) error {
	r := reader{ctx, fsys, emit, map[string]int{}}
	var nights, stages, oldNights, points, profiles []string
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() {
			return ctx.Err() // a folder that cannot be read has no files
		}
		p := locate(name)
		kind := stem(p.base)
		ext := path.Ext(p.base)
		switch {
		case strings.Contains(p.base, "readme") || p.base == "archive_browser.html" || p.base == ".ds_store" || strings.HasPrefix(p.base, "._"):
			return ctx.Err()
		case p.product == "":
			r.left["other Google products (not health data)"]++
		case p.product == googleFit:
			return r.fit(name, p, ext, &points)
		case (p.base == "user_profile.csv" || p.base == "profile.csv") && isPersonal(p.folder):
			profiles = append(profiles, name) // only for its time zone
			r.leave(p.folder, "personal")
		case isPersonal(p.folder):
			r.leave(p.folder, "personal")
		case strings.HasSuffix(p.parent, tables) && ext == ".csv":
			switch {
			case kind == "usersleeps":
				nights = append(nights, name)
			case kind == "usersleepstages":
				stages = append(stages, name)
			case knownTables[kind].columns != nil || kind == kindExercises || kind == kindScores:
				return r.table(name, kind)
			case personalTables[kind]:
				r.leave(kind, "personal")
			default:
				r.leave(kind, leftOut[kind])
			}
		case p.parent == exports && ext == ".json":
			switch {
			case kind == "sleep":
				oldNights = append(oldNights, name)
			case oldSeries[oldJSON+kind].metric != "":
				return r.array(name, oldJSON+kind)
			default:
				r.leave(kind, leftOut[oldJSON+kind])
			}
		default:
			for _, t := range oldTables {
				if p.parent == t.folder && strings.HasPrefix(p.base, t.start) && ext == ".csv" {
					return r.table(name, t.kind)
				}
			}
			r.leave(p.folder, leftOut[strings.ToLower(p.folder)])
		}
		return ctx.Err()
	})
	if err != nil {
		return err
	}
	if err := r.nights(nights, stages); err != nil {
		return err
	}
	if err := r.oldNights(oldNights, profiles); err != nil {
		return err
	}
	if err := r.points(points); err != nil {
		return err
	}
	if len(r.left) == 0 {
		return nil
	}
	body, err := json.Marshal(r.left) // sorts the names
	if err != nil {
		return err
	}
	return emit(ingest.Message{Kind: kindLeft, Body: body})
}

var strange = regexp.MustCompile(`[^\pL\pN ()._-]+`)

// leave counts a file that is not read. Names can only come from Google, but nobody checked.
func (r *reader) leave(name, why string) {
	if name = strings.TrimSpace(strange.ReplaceAllString(name, " ")); name == "" {
		name = "files"
	}
	if runes := []rune(name); len(runes) > 60 {
		name = string(runes[:60])
	}
	if why == "" {
		why = unknownFormat
	}
	if name += " (" + why + ")"; r.left[name] == 0 && len(r.left) >= 200 {
		name = "other files (" + unknownFormat + ")"
	}
	r.left[name]++
}

// broken counts a file that ends too early. Errors of emit and of the context pass.
func (r *reader) broken(err error, kind string) error {
	if err == nil {
		return r.ctx.Err()
	}
	if errors.Is(err, split.ErrDamaged) {
		r.leave(kind, "damaged file")
		return r.ctx.Err()
	}
	return err
}

func (r *reader) open(name, kind string, fn func(io.Reader) error) error {
	f, err := r.fsys.Open(name)
	if err != nil {
		return r.broken(split.ErrDamaged, kind)
	}
	err = fn(f)
	_ = f.Close()
	return r.broken(err, kind)
}

func (r *reader) table(name, kind string) error {
	var same func(a, b []byte) bool
	if knownTables[kind].average {
		same = sameMinute
	}
	return r.open(name, kind, func(f io.Reader) error {
		return split.Lines(f, same, func(b []byte) error { return r.emit(ingest.Message{Kind: kind, Body: b}) })
	})
}

// sameMinute compares the start of two lines, 2026-03-10T08:15. The values of a minute become
// one average, so they must be in one message.
func sameMinute(a, b []byte) bool {
	const n = len("2026-03-10T08:15")
	a, b = bytes.TrimLeft(a, `"`), bytes.TrimLeft(b, `"`)
	return len(a) >= n && len(b) >= n && bytes.Equal(a[:n], b[:n])
}

func (r *reader) array(name, kind string) error {
	return r.open(name, kind, func(f io.Reader) error {
		j := split.Joiner{Emit: func(b []byte) error { return r.emit(ingest.Message{Kind: kind, Body: b}) }}
		err := split.Array(f, "", nil, func(v json.RawMessage) error { return j.Add(v) })
		if err != nil && !errors.Is(err, split.ErrDamaged) {
			return err
		}
		return errors.Join(j.Flush(), err)
	})
}

// sleepTables is a message with some nights and exactly their stages, as rows of the two tables.
type sleepTables struct {
	Sleeps [][]string `json:"sleeps"` // the first row holds the names of the columns
	Stages [][]string `json:"stages,omitempty"`
}

const nightsPerMessage = 50

func (r *reader) nights(nights, stages []string) error {
	if len(nights) == 0 && len(stages) == 0 {
		return nil
	}
	type rows struct {
		head []string
		rows [][]string
	}
	byNight := map[string]*rows{}
	total := 0
	for _, name := range stages {
		err := r.rows(name, "usersleepstages", func(head, row []string) error {
			id := cell(head, row, "sleep_id")
			if total++; id == "" || total > 300_000 { // more than 25 years
				r.leave("usersleepstages", "row without a night, or too many")
				return nil
			}
			// Two files can have different columns. A night is only in one of them.
			if byNight[id] == nil {
				byNight[id] = &rows{head: head}
			}
			if slices.Equal(byNight[id].head, head) {
				byNight[id].rows = append(byNight[id].rows, row)
			} else {
				r.leave("usersleepstages", "columns differ")
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	for _, name := range nights {
		var m sleepTables
		flush := func() error {
			if len(m.Sleeps) < 2 {
				return nil
			}
			body, err := json.Marshal(m)
			if err != nil {
				return err
			}
			m = sleepTables{}
			return r.emit(ingest.Message{Kind: kindSleep, Body: body})
		}
		err := r.rows(name, "usersleeps", func(head, row []string) error {
			id := cell(head, row, "sleep_id")
			s := byNight[id]
			if s != nil && len(m.Stages) > 0 && !slices.Equal(m.Stages[0], s.head) {
				if err := flush(); err != nil {
					return err
				}
			}
			if len(m.Sleeps) == 0 {
				m.Sleeps = append(m.Sleeps, head)
			}
			m.Sleeps = append(m.Sleeps, row)
			if s != nil {
				if len(m.Stages) == 0 {
					m.Stages = append(m.Stages, s.head)
				}
				m.Stages = append(m.Stages, s.rows...)
				delete(byNight, id)
			}
			if len(m.Sleeps) > nightsPerMessage {
				return flush()
			}
			return nil
		})
		if err != nil {
			return err
		}
		if err := flush(); err != nil {
			return err
		}
	}
	// Google cuts large exports into several files, and the night can be in another one.
	for range byNight {
		r.leave("sleep stages", "their night is not in this file")
	}
	return nil
}

// rows reads a table that fits into memory row by row.
func (r *reader) rows(name, kind string, each func(head, row []string) error) error {
	return r.open(name, kind, func(f io.Reader) error {
		return split.Lines(f, nil, func(b []byte) error {
			all, err := parseTable(b)
			if err != nil {
				return split.ErrDamaged
			}
			for _, row := range all[1:] {
				if err := each(all[0], row); err != nil {
					return err
				}
			}
			return r.ctx.Err()
		})
	})
}

// parseTable returns all rows. The names of the columns come first, in small letters.
func parseTable(b []byte) ([][]string, error) {
	c := csv.NewReader(bytes.NewReader(b))
	c.FieldsPerRecord = -1
	c.LazyQuotes = true
	rows, err := c.ReadAll()
	if err != nil || len(rows) == 0 {
		return nil, errors.New("not a table")
	}
	for i, name := range rows[0] {
		rows[0][i] = strings.ToLower(strings.TrimSpace(name))
	}
	return rows, nil
}

func cell(head, row []string, name string) string {
	if i := slices.Index(head, name); i >= 0 && i < len(row) {
		return strings.TrimSpace(row[i])
	}
	return ""
}

// zoned is a message whose times are local, so it needs the time zone of the profile.
type zoned struct {
	Zone   string            `json:"zone"`
	Nights []json.RawMessage `json:"nights"`
}

func (r *reader) oldNights(names, profiles []string) error {
	if len(names) == 0 {
		return nil
	}
	zone := r.zone(profiles)
	for _, name := range names {
		if zone == "" {
			r.leave("sleep", "local times, but the file names no time zone")
			continue
		}
		m := zoned{Zone: zone}
		flush := func() error {
			if len(m.Nights) == 0 {
				return nil
			}
			body, err := json.Marshal(m)
			if err != nil {
				return err
			}
			m.Nights = nil
			return r.emit(ingest.Message{Kind: kindOldSleep, Body: body})
		}
		err := r.open(name, "sleep", func(f io.Reader) error {
			err := split.Array(f, "", nil, func(v json.RawMessage) error {
				if m.Nights = append(m.Nights, v); len(m.Nights) >= nightsPerMessage {
					return flush()
				}
				return nil
			})
			if err != nil && !errors.Is(err, split.ErrDamaged) {
				return err
			}
			return errors.Join(flush(), err)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// zone finds the time zone in the profile, or nothing if two of them disagree.
func (r *reader) zone(profiles []string) string {
	found := map[string]bool{}
	for _, name := range profiles {
		_ = r.rows(name, "profile", func(head, row []string) error {
			z := cell(head, row, "timezone")
			if _, err := time.LoadLocation(z); err == nil && strings.Contains(z, "/") {
				found[z] = true
			}
			return nil
		})
	}
	if len(found) != 1 {
		return ""
	}
	for z := range found {
		return z
	}
	return ""
}
