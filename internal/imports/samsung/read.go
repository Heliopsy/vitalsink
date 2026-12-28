// Package samsung reads the folder that "Download personal data" in the Samsung Health
// app creates: one CSV file per table, and JSON files for curves.
package samsung

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Name is the adapter's name in raw_message.
const Name = "samsung-export"

const (
	kindRows = "rows"

	// A message is closed when it reaches this size. Only a row with large JSON files can
	// make it longer, by at most two of them.
	maxMessage = 1 << 20
	maxRows    = 2000
	// The app limits a curve to 1000 KB, but compressed.
	maxFile = 8 << 20
	// Far more than one per night of a lifetime.
	maxSleeps  = 100_000
	maxDevices = 10_000
)

var (
	fileName = regexp.MustCompile(`^(com\.samsung\.s?health\.[a-z0-9_.]*[a-z_])\.\d+\.csv$`)
	jsonName = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]{0,250}\.json$`)
)

type (
	// message is the body of a message: rows as they are in the files, with everything that
	// is needed to understand them.
	message struct {
		Tables  []table                    `json:"tables,omitempty"`
		Files   map[string]json.RawMessage `json:"files,omitempty"`   // by the name in the row
		Devices map[string]device          `json:"devices,omitempty"` // by deviceuuid
		Unread  map[string]int             `json:"unread,omitempty"`  // not stored, and how often
	}
	table struct {
		Name    string     `json:"name"`
		Columns []string   `json:"columns"`
		Rows    [][]string `json:"rows"`
	}
	// device leaves out the name, which often holds the name of a person.
	device struct {
		Model string `json:"model"`
		Group string `json:"group"`
	}
)

// Detect says whether these are the files of a Samsung Health export.
func Detect(fsys fs.FS) bool {
	found := false
	_ = fs.WalkDir(fsys, ".", func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return fs.SkipDir
		}
		if !d.IsDir() && fileName.MatchString(d.Name()) {
			found = true
			return fs.SkipAll
		}
		if d.IsDir() && d.Name() == "jsons" {
			return fs.SkipDir // tens of thousands of files
		}
		return nil
	})
	return found
}

// Read passes the tables and their JSON files on as messages of about 1 MB, always the same
// ones for the same export. Tables that are not about health are only counted.
func Read(ctx context.Context, fsys fs.FS, emit func(ingest.Message) error) error {
	r := reader{ctx: ctx, fsys: fsys, emit: emit, files: map[string][]string{},
		used: map[string]bool{}, devices: map[string]device{}, sleeps: map[string]table{}, unread: map[string]int{}}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "jsons" {
			return fs.SkipDir
		}
		if m := fileName.FindStringSubmatch(d.Name()); m != nil && !d.IsDir() {
			r.files[m[1]] = append(r.files[m[1]], name)
		}
		return ctx.Err()
	})
	if err != nil {
		return fmt.Errorf("list files: %w", err)
	}
	if err := r.all(); err != nil {
		return err
	}
	return r.send(message{Unread: r.unread})
}

type reader struct {
	ctx     context.Context
	fsys    fs.FS
	emit    func(ingest.Message) error
	files   map[string][]string // paths by table
	used    map[string]bool     // JSON files that are in a message with their row
	devices map[string]device
	sleeps  map[string]table // the row of each sleep, for the messages with its stages
	unread  map[string]int

	open    message // the one that is being filled
	size    int
	count   int
	parents map[string]bool // sleeps that are in it
}

func (r *reader) all() error {
	err := r.rows(deviceTable, func(t table, _ string) error {
		v := view(t)
		if id := v.get("deviceuuid"); id != "" && len(r.devices) < maxDevices {
			r.devices[id] = device{v.get("model"), v.get("device_group")}
		}
		return nil
	})
	if err != nil {
		return err
	}

	// The totals over all devices come first. Without a choice by the operator, combined
	// days show the source that was there first.
	steps := stepTrend
	if len(r.files[stepTrend]) == 0 {
		steps = stepSummary
	}
	for _, merged := range []bool{true, false} {
		err := r.rows(steps, func(t table, dir string) error {
			v := view(t)
			if isMerged(v, r.devices[v.get("deviceuuid")]) != merged {
				return nil
			}
			return r.add(t, dir, "")
		})
		if err != nil {
			return err
		}
		if err := r.flush(); err != nil {
			return err
		}
	}

	for _, name := range order {
		err := r.rows(name, func(t table, dir string) error {
			sleep := ""
			switch v := view(t); name {
			case sleepTable:
				if len(r.sleeps) < maxSleeps {
					r.sleeps[v.get("datauuid")] = t
				}
			case stageTable:
				sleep = v.get("sleep_id")
			}
			return r.add(t, dir, sleep)
		})
		if err != nil {
			return err
		}
		if err := r.flush(); err != nil {
			return err
		}
	}

	for _, name := range slices.Sorted(maps.Keys(r.files)) {
		if name == steps || name == deviceTable || slices.Contains(order, name) {
			continue
		}
		err := r.rows(name, func(t table, dir string) error {
			if personal(name) || strings.HasSuffix(name, profileTable) && !profileKeys.MatchString(view(t).get("key")) {
				r.unread[name]++
				return nil
			}
			if slices.Contains(again, name) {
				t.Name += " (the same values once more)"
			}
			return r.add(t, dir, "")
		})
		if err != nil {
			return err
		}
		if err := r.flush(); err != nil {
			return err
		}
	}
	return r.others()
}

// profileTable has one row for each fact about the person. Only those about the body are kept.
const profileTable = "health.user_profile"

var profileKeys = regexp.MustCompile(`(?i)sex|gender|birth|height|weight`)

// personal tables are about the app and other people, not about health.
func personal(name string) bool {
	for _, word := range []string{"social", "preferences", "notification", "badge", "permission", "leaderboard", "public_challenge", "message"} {
		if strings.Contains(name, word) {
			return true
		}
	}
	return false
}

// others keeps the files that no row above has brought in: curves of other tables, and what
// is too large or damaged to belong to its row.
func (r *reader) others() error {
	k := keep.Files{FS: r.fsys, Emit: func(m ingest.Message) error {
		m.Adapter = Name
		return r.emit(m)
	}}
	err := fs.WalkDir(r.fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := r.ctx.Err(); err != nil || d.IsDir() || r.used[name] || fileName.MatchString(d.Name()) || strings.HasPrefix(d.Name(), ".") {
			return err
		}
		// The folder in front has the date of the export in its name.
		id, table := d.Name(), "files"
		for _, part := range strings.Split(path.Dir(name), "/") {
			if strings.HasPrefix(part, "com.samsung.") {
				id, table = part+"/"+d.Name(), part
			}
		}
		if personal(table) || strings.HasSuffix(table, profileTable) {
			r.unread[table+" (files)"]++
			return nil
		}
		return k.Add(name, id, table+" (files)")
	})
	if err != nil {
		return err
	}
	return k.Flush()
}

// rows calls each with a table of one row and the folder of its file.
func (r *reader) rows(name string, each func(table, string) error) error {
	for _, file := range r.files[name] {
		if err := r.csv(name, file, each); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func (r *reader) csv(name, file string, each func(table, string) error) error {
	f, err := r.fsys.Open(file)
	if damaged(err) {
		r.unread[name+" (damaged file)"]++
		return nil
	} else if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	l := newLines(f)
	defer func() {
		if l.long > 0 {
			r.unread[name+" (row too long)"] += l.long
		}
	}()
	var columns []string
	for n := 0; ; n++ {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		cells, err := l.row()
		if errors.Is(err, io.EOF) {
			break
		}
		if damaged(err) {
			r.unread[name+" (damaged file)"]++
			break
		}
		if err != nil {
			return err
		}
		if columns == nil {
			// The first line has only the name of the table and two versions.
			if slices.ContainsFunc(cells, isHeader) && len(cells) <= maxColumns {
				columns = cells
			} else if n > 0 {
				break
			}
			continue
		}
		// Every row ends with a comma that the header does not have.
		if len(cells) < len(columns) || len(cells) > len(columns)+1 {
			r.unread[name+" (broken row)"]++
			continue
		}
		if err := each(table{name, columns, [][]string{cells}}, path.Dir(file)); err != nil {
			return err
		}
	}
	if columns == nil {
		r.unread[name+" (no header)"]++
	}
	return nil
}

func isHeader(cell string) bool {
	return cell == "datauuid" || strings.HasSuffix(cell, ".datauuid") || cell == "deviceuuid"
}

// add puts a row into the open message, together with its JSON files and its sleep.
func (r *reader) add(t table, dir, sleep string) error {
	size := 0
	for _, c := range t.Rows[0] {
		size += len(c) + 3
	}
	files := map[string]json.RawMessage{}
	v := view(t)
	for _, column := range tables[t.Name].files {
		name := v.get(column)
		if name == "" {
			continue
		}
		body, found, err := r.json(dir, t.Name, name)
		if err != nil {
			return err
		}
		if body == nil {
			if found == "" {
				r.unread[t.Name+"."+column+" (its file is missing)"]++
			}
			continue // others keeps it as it is
		}
		files[name] = body
		r.used[found] = true
		size += len(body)
	}
	if r.count > 0 && (r.size+size > maxMessage || r.count >= maxRows) {
		if err := r.flush(); err != nil {
			return err
		}
	}
	if r.count == 0 {
		r.open = message{Files: map[string]json.RawMessage{}, Devices: map[string]device{}}
		r.parents = map[string]bool{}
	}
	if parent, ok := r.sleeps[sleep]; ok && sleep != "" && !r.parents[sleep] {
		r.parents[sleep] = true
		r.put(parent)
		for _, c := range parent.Rows[0] {
			size += len(c) + 3
		}
	}
	r.put(t)
	maps.Copy(r.open.Files, files)
	r.size += size
	r.count++
	return nil
}

func (r *reader) put(t table) {
	if id := view(t).get("deviceuuid"); id != "" {
		if d, ok := r.devices[id]; ok {
			r.open.Devices[id] = d
		}
	}
	for i, o := range r.open.Tables {
		if o.Name == t.Name && slices.Equal(o.Columns, t.Columns) {
			r.open.Tables[i].Rows = append(o.Rows, t.Rows...)
			return
		}
	}
	r.open.Tables = append(r.open.Tables, table{t.Name, t.Columns, slices.Clone(t.Rows)})
}

// json returns the content of a file and its path. The content is nil if it is useless, and
// the path is empty if there is none.
func (r *reader) json(dir, table, name string) (json.RawMessage, string, error) {
	if !jsonName.MatchString(name) {
		return nil, "", nil
	}
	folder := path.Join(dir, "jsons", table)
	found := path.Join(folder, name[:1], name)
	f, err := r.fsys.Open(found)
	if errors.Is(err, fs.ErrNotExist) {
		found = path.Join(folder, name)
		f, err = r.fsys.Open(found)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}
	if damaged(err) {
		return nil, found, nil
	}
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = f.Close() }()
	body, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if damaged(err) {
		return nil, found, nil
	}
	if err != nil {
		return nil, "", err
	}
	body = bytes.TrimPrefix(body, []byte("\ufeff"))
	if len(body) > maxFile || !json.Valid(body) {
		return nil, found, nil
	}
	return body, found, nil
}

func (r *reader) flush() error {
	if r.count == 0 {
		return nil
	}
	m := r.open
	r.open, r.size, r.count = message{}, 0, 0
	return r.send(m)
}

func (r *reader) send(m message) error {
	if len(m.Tables) == 0 && len(m.Unread) == 0 {
		return nil
	}
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return r.emit(ingest.Message{Adapter: Name, Kind: kindRows, Body: body})
}

// damaged tells a broken file in the archive, which costs only that file, from an error
// that must stop the import, such as a limit on the unpacked size.
func damaged(err error) bool {
	_, corrupt := errors.AsType[flate.CorruptInputError](err)
	return corrupt || errors.Is(err, zip.ErrChecksum) || errors.Is(err, zip.ErrFormat) ||
		errors.Is(err, zip.ErrAlgorithm) || errors.Is(err, io.ErrUnexpectedEOF)
}
