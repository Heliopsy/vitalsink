// Package zepp reads the copy of the data of Zepp Life, Mi Fit and Zepp that Huami gives out on
// its privacy page: a folder of CSV files for each type. Where each fact about them comes from
// is listed in docs/backfill.md. What is not confirmed there is stored, but not shown.
package zepp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/imports/split"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Name is the adapter of the messages.
const Name = "zepp-export"

// The tables with their names in small letters. The first five are read, and are also the
// kinds of messages.
const (
	activity  = "activity"
	body      = "body"
	heartRate = "heartrate"
	sleep     = "sleep"
	sport     = "sport"

	heartRateAuto  = "heartrate_auto"
	activityMinute = "activity_minute"
	activityStage  = "activity_stage"
	sleepMinute    = "sleep_minute"
	user           = "user"

	left = "left"
)

var shown = []string{activity, body, heartRate, sleep, sport}

// whyKept says why vitalsink does not show a table that it knows.
var whyKept = map[string]string{
	heartRateAuto:  "local times, but the file names no time zone",
	sleepMinute:    "local times, but the file names no time zone",
	activityMinute: "the steps of activity once more",
	activityStage:  "the steps of activity once more",
	sleep:          "on other days than in sleep_minute",
}

// The type and the time of the export: ACTIVITY_MINUTE_1773144000000.csv
var fileName = regexp.MustCompile(`(?i)^([a-z][a-z_]{0,40}?)_\d{10,}\.csv$`)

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
	if err != nil {
		return false
	}
	for _, table := range append([]string{heartRateAuto, activityMinute, activityStage, sleepMinute}, shown...) {
		if len(all[table]) > 0 {
			return true
		}
	}
	return false
}

// Read passes the tables on, always in the same messages for the same file.
func Read(ctx context.Context, fsys fs.FS, emit func(ingest.Message) error) error {
	all, err := files(fsys)
	if err != nil {
		return err
	}
	missing := map[string]int{}
	k := keep.Files{FS: fsys, Emit: emit}
	for _, table := range slices.Sorted(maps.Keys(all)) {
		read := slices.Contains(shown, table)
		if table == sleep {
			moved, err := misdated(ctx, fsys, all)
			if err != nil {
				return err
			}
			read = !moved
		}
		for i, name := range all[table] {
			if err := ctx.Err(); err != nil {
				return err
			}
			id := fmt.Sprintf("%s/%d", table, i)
			switch {
			case table == user:
				if _, err := k.Profile(name, id, "birth date, sex, height and weight of the profile"); err != nil {
					return err
				}
				missing[keep.LeftOut+"user (name and other details)"]++
			case read:
				err := lines(fsys, name, func(b []byte) error { return emit(ingest.Message{Kind: table, Body: b}) })
				if errors.Is(err, split.ErrDamaged) {
					missing[keep.LeftOut+table+" (the rest of a damaged file)"]++
				} else if err != nil {
					return err
				}
			case empty(fsys, name): // most exports have some
			default:
				label := table
				if why := whyKept[table]; why != "" {
					label += " (" + why + ")"
				}
				if err := k.Add(name, id, label); err != nil {
					return err
				}
			}
		}
	}
	if err := k.Flush(); err != nil || len(missing) == 0 {
		return err
	}
	b, err := json.Marshal(missing)
	if err != nil {
		return err
	}
	return emit(ingest.Message{Kind: left, Body: b})
}

func lines(fsys fs.FS, name string, emit func([]byte) error) error {
	f, err := fsys.Open(name)
	if err != nil {
		return split.ErrDamaged // the import looks itself whether the disk has failed
	}
	defer func() { _ = f.Close() }()
	return split.Lines(f, nil, emit)
}

// empty reports whether a table has only the names of its columns.
func empty(fsys fs.FS, name string) bool {
	f, err := fsys.Open(name)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	in, rows := bufio.NewScanner(f), 0
	for rows < 2 && in.Scan() {
		if strings.TrimSpace(in.Text()) != "" {
			rows++
		}
	}
	return rows < 2 && in.Err() == nil
}

type span struct{ start, end time.Time }

const (
	maxRuns    = 100_000 // more than 100 years of nights and naps
	sameLength = 6 * time.Minute
	pause      = 20 * time.Minute // a longer one is between two sleeps
	maxNear    = 300              // runs around one night. With these pauses there cannot be more
)

// misdated reports whether the nights are on other days than in the table with their minutes.
// Two programs have found such exports, and disagree about which table is wrong. The minutes
// are in local time, which is at most 12 hours behind UTC and 14 ahead.
func misdated(ctx context.Context, fsys fs.FS, all map[string][]string) (bool, error) {
	var runs []span // in local time, written as UTC
	for _, name := range all[sleepMinute] {
		err := lines(fsys, name, func(b []byte) error {
			t := newRows(b)
			for t.next() {
				at, err := time.Parse("2006-01-02 15:04", t.get("date")+" "+t.get("time"))
				if err != nil {
					continue
				}
				if n := len(runs) - 1; n >= 0 && !at.Before(runs[n].end) && at.Sub(runs[n].end) <= pause {
					runs[n].end = at.Add(time.Minute)
				} else if len(runs) < maxRuns {
					runs = append(runs, span{at, at.Add(time.Minute)})
				}
			}
			return ctx.Err()
		})
		if err != nil && !errors.Is(err, split.ErrDamaged) {
			return false, err
		}
	}
	if len(runs) == 0 {
		return false, nil
	}
	slices.SortFunc(runs, func(a, b span) int { return a.start.Compare(b.start) })
	same, other := 0, 0
	for _, name := range all[sleep] {
		err := lines(fsys, name, func(b []byte) error {
			t := newRows(b)
			for t.next() {
				start, ok1 := moment(t.get("start"))
				end, ok2 := moment(t.get("stop"))
				if !ok1 || !ok2 || end.Sub(start) < pause {
					continue
				}
				found, here := false, false
				i, _ := slices.BinarySearchFunc(runs, start.Add(-36*time.Hour), func(r span, t time.Time) int { return r.start.Compare(t) })
				for _, r := range runs[i:min(i+maxNear, len(runs))] {
					ahead := r.start.Sub(start)
					if ahead > 38*time.Hour {
						break
					}
					if (r.end.Sub(r.start) - end.Sub(start)).Abs() <= sameLength {
						found, here = true, here || ahead >= -12*time.Hour && ahead <= 14*time.Hour
					}
				}
				if here {
					same++
				} else if found {
					other++
				}
			}
			return ctx.Err()
		})
		if err != nil && !errors.Is(err, split.ErrDamaged) {
			return false, err
		}
	}
	return other > same, nil
}
