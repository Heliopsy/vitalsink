// Package xiaomi reads the copy of the Mi Fitness data that Xiaomi gives out on its account
// page: CSV files whose cells hold JSON. Where each fact about them comes from is listed in
// docs/backfill.md. What is not confirmed there is stored and counted, but not shown.
package xiaomi

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/imports/split"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Name is the adapter of the messages.
const Name = "xiaomi-export"

// The tables that are read, which are also the kinds of messages.
const (
	devices  = "hlth_center_data_source"
	readings = "hlth_center_fitness_data"
	reports  = "hlth_center_aggregated_fitness_data"
	workouts = "hlth_center_sport_record"
	left     = "left"
)

const maxDevices = 10_000

// The date, the number of the account, and the table: 20260310_1000000001_MiFitness_x.csv
var fileName = regexp.MustCompile(`(?i)^\d+_\d+_MiFitness_(\w+)\.csv$`)

// row is one line of a table. The number of the account and the name that somebody gave the
// device are left out.
type row struct {
	Tag     string          `json:"tag,omitempty"`
	Key     string          `json:"key"`
	Model   string          `json:"model,omitempty"`
	Time    int64           `json:"time"`
	Updated int64           `json:"updated,omitempty"`
	Value   json.RawMessage `json:"value"`
}

// files returns the paths by table. There is one set of tables for each region of Xiaomi.
func files(fsys fs.FS) (map[string][]string, error) {
	out := map[string][]string{}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if m := fileName.FindStringSubmatch(path.Base(name)); m != nil {
			table := strings.ToLower(m[1])
			out[table] = append(out[table], name)
		}
		return nil
	})
	return out, err
}

// Detect looks for one of the tables with health data.
func Detect(fsys fs.FS) bool {
	all, err := files(fsys)
	return err == nil && len(all[readings])+len(all[reports])+len(all[workouts]) > 0
}

// These tables are not about health.
var (
	personal = regexp.MustCompile(`feedback|setting|_pk_|^tws_|privacy`)
	profile  = regexp.MustCompile(`profile`)
)

// Read passes the rows on, always in the same messages for the same file.
func Read(ctx context.Context, fsys fs.FS, emit func(ingest.Message) error) error {
	all, err := files(fsys)
	if err != nil {
		return err
	}
	missing, models := map[string]int{}, map[string]string{}
	miss := func(what string) { missing[keep.LeftOut+what]++ }
	each := func(table string, do func(get func(string) string) error) error {
		for _, name := range all[table] {
			err := lines(ctx, fsys, name, func() { miss(table + " (broken row)") }, do)
			if errors.Is(err, split.ErrDamaged) {
				miss(table + " (the rest of a damaged file)")
			} else if err != nil {
				return err
			}
		}
		return nil
	}
	err = each(devices, func(get func(string) string) error {
		if len(models) < maxDevices && get("sid") != "" {
			models[get("sid")] = get("model")
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, table := range []string{readings, workouts, reports} {
		j := split.Joiner{Emit: func(b []byte) error { return emit(ingest.Message{Kind: table, Body: b}) }}
		err := each(table, func(get func(string) string) error {
			r := row{Tag: get("tag"), Key: get("key"), Model: models[get("sid")], Value: json.RawMessage(get("value"))}
			r.Time, _ = strconv.ParseInt(get("time"), 10, 64) // 0 is not a clear time
			r.Updated, _ = strconv.ParseInt(cmp.Or(get("updatetime"), get("update_time")), 10, 64)
			if !json.Valid(r.Value) {
				var err error
				if r.Value, err = json.Marshal(get("value")); err != nil {
					return err
				}
			}
			b, err := json.Marshal(r)
			if err != nil {
				return err
			}
			return j.Add(b)
		})
		if err := errors.Join(err, j.Flush()); err != nil {
			return err
		}
	}
	if err := others(ctx, fsys, all, emit, miss); err != nil {
		return err
	}
	if len(missing) == 0 {
		return nil
	}
	b, err := json.Marshal(missing)
	if err != nil {
		return err
	}
	return emit(ingest.Message{Kind: left, Body: b})
}

func others(ctx context.Context, fsys fs.FS, all map[string][]string, emit func(ingest.Message) error, miss func(string)) error {
	k := keep.Files{FS: fsys, Emit: emit}
	for _, table := range slices.Sorted(maps.Keys(all)) {
		if slices.Contains([]string{devices, readings, reports, workouts}, table) {
			continue
		}
		for i, name := range all[table] {
			if err := ctx.Err(); err != nil {
				return err
			}
			id := fmt.Sprintf("%s/%d", table, i)
			switch {
			case profile.MatchString(table):
				if _, err := k.Profile(name, id, "birth date, sex, height and weight of the profile"); err != nil {
					return err
				}
				miss(label(table) + " (name and other details)")
			case personal.MatchString(table):
				miss(label(table))
			default:
				if err := k.Add(name, id, label(table)); err != nil {
					return err
				}
			}
		}
	}
	return k.Flush()
}

var plain = regexp.MustCompile(`^[a-z0-9_]{1,60}$`)

// label keeps the page readable if a file is not what it seems to be.
func label(key string) string {
	if !plain.MatchString(key) {
		return "other rows"
	}
	return key
}

// lines calls do for each row after the header. A row is one line, because the JSON in it
// has no line breaks.
func lines(ctx context.Context, fsys fs.FS, name string, broken func(), do func(get func(string) string) error) error {
	f, err := fsys.Open(name)
	if err != nil {
		return split.ErrDamaged // the import looks itself whether the disk has failed
	}
	defer func() { _ = f.Close() }()
	in := bufio.NewScanner(f)
	in.Buffer(make([]byte, 64<<10), split.Longest)
	var head []string
	for in.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := bytes.TrimSpace(bytes.TrimPrefix(in.Bytes(), []byte("\uFEFF")))
		if len(line) == 0 {
			continue
		}
		cells := cut(line)
		if head == nil {
			for _, c := range cells {
				head = append(head, strings.ToLower(strings.TrimSpace(c)))
			}
			if !slices.Contains(head, "sid") {
				return split.ErrDamaged
			}
			continue
		}
		if len(cells) != len(head) {
			broken()
			continue
		}
		err := do(func(column string) string {
			if i := slices.Index(head, column); i >= 0 {
				return strings.TrimSpace(cells[i])
			}
			return ""
		})
		if err != nil {
			return err
		}
	}
	if in.Err() != nil {
		return split.ErrDamaged
	}
	return nil
}

// cut splits a line into cells. Some copies have every line in quotes once more.
func cut(line []byte) []string {
	parse := func(b []byte) []string {
		r := csv.NewReader(bytes.NewReader(b))
		cells, err := r.Read()
		if err != nil {
			return nil
		}
		if _, err := r.Read(); !errors.Is(err, io.EOF) {
			return nil
		}
		return cells
	}
	cells := parse(line)
	if len(cells) == 1 {
		return parse([]byte(cells[0]))
	}
	if cells == nil && len(line) > 2 && line[0] == '"' && line[len(line)-1] == '"' {
		return parse(line[1 : len(line)-1])
	}
	return cells
}
