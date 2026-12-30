// Package imports brings in old data from the files that makers give people with their own
// data. Each part of a file is stored and parsed like a message from a device.
package imports

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/imports/apple"
	"github.com/heliopsy/vitalsink/internal/imports/garminfile"
	"github.com/heliopsy/vitalsink/internal/imports/google"
	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/imports/samsung"
	"github.com/heliopsy/vitalsink/internal/imports/xiaomi"
	"github.com/heliopsy/vitalsink/internal/imports/zepp"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Format is a kind of export file.
type Format struct {
	Name  string // the adapter of its messages
	Title string
	// Detect decides by the names of the files.
	Detect func(fs.FS) bool
	// Read cuts the export into messages with a Kind and a Body, always in the same way. It
	// passes on an error of emit unchanged. A broken file inside is no reason for an error:
	// the rest still counts. To report what is not read, it emits a message whose parser puts
	// the names into Batch.Unknown.
	Read   func(ctx context.Context, fsys fs.FS, emit func(ingest.Message) error) error
	Parser ingest.Parser
}

// Formats are all known ones, one line each. The first that detects a file reads it.
var Formats = []Format{
	{google.Name, "Google Takeout", google.Detect, google.Read, google.Parser},
	{samsung.Name, "Samsung Health", samsung.Detect, samsung.Read, samsung.Parser},
	{apple.Name, "Apple Health", apple.Detect, apple.Read, apple.Parser},
	{xiaomi.Name, "Xiaomi Mi Fitness", xiaomi.Detect, xiaomi.Read, xiaomi.Parser},
	{zepp.Name, "Zepp Life", zepp.Detect, zepp.Read, zepp.Parser},
	{garminfile.Name, "Garmin Connect", garminfile.Detect, garminfile.Read, garminfile.Parser},
}

// Title is the name of a format for people, or empty.
func Title(name string) string {
	for _, f := range Formats {
		if f.Name == name {
			return f.Title
		}
	}
	return ""
}

// Result says what became of a file.
type Result struct {
	Parts, KnownParts, FailedParts int
	Found, New                     int // readings, nights and workouts
	Rejected, Expired              int
	// By type: what is stored but not shown, because its meaning is not known or vitalsink has
	// no place for it yet, and what is not stored.
	Kept, LeftOut map[string]int
}

// Detect returns the format of an archive.
func Detect(r io.ReaderAt, size int64) (Format, fs.FS, error) {
	fsys, err := open(r, size)
	if err != nil {
		return Format{}, nil, err
	}
	for _, f := range Formats {
		if f.Detect(fsys) {
			return f, fsys, nil
		}
	}
	if a, ok := fsys.(archive); ok && a.disk.fault != nil {
		return Format{}, nil, a.disk.fault
	}
	return Format{}, nil, ErrFormat
}

// ErrDamaged means that a file cannot be read to its end.
var ErrDamaged = errors.New("this file is damaged, so only a part of it could be read")

// seen is an original that is stored already.
type seen struct {
	at                       time.Time
	found, rejected, expired int
	failed                   bool
	unknown                  map[string]int
}

// Run imports one file. Parts that are stored already are skipped. began is when this import
// started for the first time and added how much was new until now, so that one that was
// interrupted ends with the right numbers. An error other than ErrDamaged is temporary.
func Run(ctx context.Context, in *ingest.Ingester, tenantID string, f Format, fsys fs.FS, began time.Time, added int, progress func(Result) error) (Result, error) {
	known, err := originals(ctx, in.Pool, tenantID, f.Name)
	if err != nil {
		return Result{}, err
	}
	res := Result{New: added, Kept: map[string]int{}, LeftOut: map[string]int{}}
	var temporary error
	err = f.Read(ctx, fsys, func(m ingest.Message) error {
		if temporary = ctx.Err(); temporary != nil {
			return temporary
		}
		m.Adapter = f.Name
		key := fingerprint(m.Kind, sha256.Sum256(m.Body))
		res.Parts++
		if old, ok := known[key]; ok {
			if old.at.Before(began) {
				res.KnownParts++
			}
			if old.failed {
				res.FailedParts++
			}
			res.Found += old.found
			res.Rejected += old.rejected
			res.Expired += old.expired
			res.notRead(old.unknown)
			return nil
		}
		r, err := in.Receive(ctx, tenantID, m)
		switch {
		case errors.Is(err, ingest.ErrUnparseable):
			res.FailedParts++
		case err != nil:
			temporary = err
			return err
		}
		res.Found += r.Found
		res.New += r.New
		res.Rejected += len(r.Rejected)
		res.Expired += r.Expired
		res.notRead(r.Unknown)
		// The same part twice in one file.
		known[key] = seen{at: time.Now()}
		temporary = progress(res)
		return temporary
	})
	if a, ok := fsys.(archive); ok && temporary == nil {
		temporary = a.disk.fault
	}
	switch {
	case temporary != nil:
		return res, temporary
	case ctx.Err() != nil:
		return res, ctx.Err()
	case err != nil:
		return res, ErrDamaged
	}
	return res, nil
}

func (r *Result) notRead(names map[string]int) {
	for name, n := range names {
		if left, ok := strings.CutPrefix(name, keep.LeftOut); ok {
			r.LeftOut[left] += n
		} else {
			r.Kept[name] += n
		}
	}
}

func fingerprint(kind string, sum [32]byte) string { return kind + " " + string(sum[:]) }

// originals returns the stored messages of a format. There are at most some ten thousand.
func originals(ctx context.Context, pool *pgxpool.Pool, tenantID, adapter string) (map[string]seen, error) {
	all := map[string]seen{}
	err := db.InTenant(ctx, pool, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT kind, sha256, received_at, status = 'failed', coalesce(readings + sleeps + workouts, 0),
				coalesce(rejected, 0), coalesce(expired, 0), coalesce(unknown, '{}')
			FROM raw_message WHERE tenant_id = $1 AND adapter = $2`, tenantID, adapter)
		if err != nil {
			return err
		}
		var kind string
		var sum []byte
		var s seen
		_, err = pgx.ForEachRow(rows, []any{&kind, &sum, &s.at, &s.failed, &s.found, &s.rejected, &s.expired, &s.unknown}, func() error {
			s := s
			s.unknown = maps.Clone(s.unknown)
			all[fingerprint(kind, [32]byte(sum))] = s
			return nil
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("look for known parts: %w", err)
	}
	return all, nil
}
