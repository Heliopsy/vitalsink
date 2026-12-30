// Package garminfile reads the copy of the data that Garmin gives out on its page "Export Your
// Data": JSON files about days, and the original recordings of the watch in the FIT format. It
// has more than the live connection, which gets the pulse over the day only for the last months.
// Where each fact about it comes from is listed in docs/backfill.md.
package garminfile

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/imports/split"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Name is the adapter of the messages.
const Name = "garmin-export"

// Kinds of messages. The first two are recordings of the watch, one per message, and the
// others are lists in JSON.
const (
	monitoring = "monitoring"
	hrv        = "hrv"
	days       = "days"
	sleep      = "sleep"
	readiness  = "readiness"
	load       = "training-load"
	endurance  = "endurance"
	left       = "left"
)

// lists are the JSON files that are read, by the name that is left of them, see tidy.
var lists = map[string]string{
	"UDSFile":                  days,
	"sleepData":                sleep,
	"TrainingReadinessDTO":     readiness,
	"MetricsAcuteTrainingLoad": load,
	"EnduranceScore":           endurance,
}

const (
	root = "DI_CONNECT/"
	// The recordings are in archives inside of the archive, which have to fit into memory.
	maxInner = 256 << 20
	// A day of recording every second has about 5 MB.
	maxRecording = 16 << 20
	maxProfile   = 1 << 20
	maxEntries   = 150_000
	maxRatio     = 100
)

// about are the folders with data about the body and sports. The rest of DI_CONNECT is about
// the account, friends and settings, and the other folders are shops, maps and the like.
var about = []string{"DI-Connect-Aggregator", "DI-Connect-Fitness", "DI-Connect-Metrics", "DI-Connect-Wellness", "DI-GOLF"}

const (
	recordings = "DI-Connect-Uploaded-Files"
	person     = "DI-Connect-User"
)

type export struct {
	k       keep.Files
	emit    func(ingest.Message) error
	missing map[string]int
}

// folder returns the part of a path after DI_CONNECT and whether there is one. Some programs
// put a folder around everything when they pack it again.
func folder(name string) (string, bool) {
	if strings.HasPrefix(name, root) {
		return strings.Split(name[len(root):], "/")[0], true
	}
	if _, rest, ok := strings.Cut(name, "/"+root); ok {
		return strings.Split(rest, "/")[0], true
	}
	return "", false
}

// Detect looks for a folder with health data of Garmin Connect.
func Detect(fsys fs.FS) bool {
	found := false
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if f, ok := folder(name); ok && (f == recordings || slices.Contains(about, f)) {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return err == nil && found
}

// Read passes the files on, always in the same messages for the same file.
func Read(ctx context.Context, fsys fs.FS, emit func(ingest.Message) error) error {
	e := export{k: keep.Files{FS: fsys, Emit: emit}, emit: emit, missing: map[string]int{}}
	seen := map[string]int{}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err == nil {
			err = ctx.Err()
		}
		if err != nil || d.IsDir() {
			return err
		}
		f, ok := folder(name)
		switch {
		case !ok:
			e.miss("other services of Garmin, such as shop, maps and flying")
		case f == recordings:
			return e.recordings(ctx, fsys, name)
		case f == person:
			return e.person(fsys, name)
		case slices.Contains(about, f):
			what := tidy(name)
			n := seen[what]
			seen[what]++
			return e.file(fsys, name, what, n)
		default:
			e.miss("friends, devices and other details of the account")
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := e.k.Flush(); err != nil || len(e.missing) == 0 {
		return err
	}
	b, err := json.Marshal(e.missing)
	if err != nil {
		return err
	}
	return emit(ingest.Message{Kind: left, Body: b})
}

func (e *export) miss(what string) { e.missing[keep.LeftOut+what]++ }

func (e *export) damaged(what string) { e.miss(what + " (the rest of a damaged file)") }

var (
	plain   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,60}$`)
	letters = regexp.MustCompile(`[A-Za-z]`)
)

// tidy takes the email address, the number of the account and the dates out of a name:
// "anna@example.org_1_summarizedActivities.json" is about summarizedActivities.
func tidy(name string) string {
	s := strings.TrimSuffix(path.Base(name), path.Ext(name))
	if i := strings.LastIndexByte(s, '@'); i >= 0 {
		_, s, _ = strings.Cut(s[i:], "_")
	}
	parts := slices.DeleteFunc(strings.Split(s, "_"), func(p string) bool { return !letters.MatchString(p) })
	if s = strings.Join(parts, "_"); !plain.MatchString(s) {
		return "other files" // nothing of a strange name gets onto the page
	}
	return s
}

func (e *export) file(fsys fs.FS, name, what string, n int) error {
	if kind := lists[what]; kind != "" && path.Ext(name) == ".json" {
		return e.list(fsys, name, what, kind)
	}
	if info, err := fs.Stat(fsys, name); err == nil && info.Size() <= int64(len("[{}]")) {
		return nil // Garmin writes a file for everything, also when there is nothing
	}
	return e.k.Add(name, fmt.Sprintf("%s/%d", what, n), what)
}

func (e *export) list(fsys fs.FS, name, what, kind string) error {
	f, err := fsys.Open(name)
	if err != nil {
		e.damaged(what) // the import looks itself whether the disk has failed
		return nil
	}
	defer func() { _ = f.Close() }()
	j := split.Joiner{Emit: func(b []byte) error { return e.emit(ingest.Message{Kind: kind, Body: b}) }}
	err = split.Array(f, "", nil, func(v json.RawMessage) error { return j.Add(v) })
	if errors.Is(err, split.ErrDamaged) {
		e.damaged(what)
		err = nil
	}
	if err != nil {
		return err
	}
	return j.Flush()
}

// person keeps what the profile says about the body, and neither name nor address.
func (e *export) person(fsys fs.FS, name string) error {
	if path.Base(name) != "user_profile.json" {
		e.miss("friends, devices and other details of the account")
		return nil
	}
	e.miss("name and other details of the profile")
	f, err := fsys.Open(name)
	if err != nil {
		return nil //nolint:nilerr // like a profile without these details
	}
	defer func() { _ = f.Close() }()
	var p struct {
		Birth  json.RawMessage `json:"birthDate,omitempty"`
		Gender json.RawMessage `json:"gender,omitempty"`
	}
	if json.NewDecoder(io.LimitReader(f, maxProfile)).Decode(&p) != nil || p.Birth == nil && p.Gender == nil {
		return nil
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return e.k.Text("profile", "birth date and sex of the profile", string(b))
}

// recordings reads an archive with what the watch has sent.
func (e *export) recordings(ctx context.Context, fsys fs.FS, name string) error {
	const all = "recordings of the watch"
	z, why := inner(fsys, name)
	if why != "" {
		e.miss(all + " (" + why + ")")
		return nil
	}
	files := slices.DeleteFunc(slices.Clone(z.File), func(f *zip.File) bool { return !strings.EqualFold(path.Ext(f.Name), ".fit") })
	// Garmin may pack them in another order next time.
	slices.SortStableFunc(files, func(a, b *zip.File) int { return strings.Compare(a.Name, b.Name) })
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		body, err := unpack(f)
		if err != nil {
			e.miss(all + " (damaged or too large)")
			continue
		}
		switch t := fileType(body); t {
		case monitoringA, monitoringB:
			err = e.emit(ingest.Message{Kind: monitoring, Body: body})
		case hrvStatus:
			err = e.emit(ingest.Message{Kind: hrv, Body: body})
		default:
			err = e.k.Data(numbered(f.Name), typeName(t), body)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

var number = regexp.MustCompile(`(\d+)\.(?i:fit)$`)

// numbered is the name of a recording without the email address in front.
func numbered(name string) string {
	if m := number.FindStringSubmatch(name); m != nil {
		return "recordings/" + m[1] + ".fit"
	}
	return "recordings/other.fit"
}

// inner opens an archive that is inside of the archive, with the same limits.
func inner(fsys fs.FS, name string) (*zip.Reader, string) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, "damaged"
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxInner+1))
	if err != nil {
		return nil, "damaged"
	}
	if len(b) > maxInner {
		return nil, "too large"
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, "damaged"
	}
	var sum uint64
	for _, f := range z.File {
		// Go stops reading an entry at the size that it claims.
		if sum += min(f.UncompressedSize64, 1<<50); sum > max(uint64(len(b))*maxRatio, 4<<20) {
			return nil, "too large"
		}
	}
	if len(z.File) > maxEntries {
		return nil, "too large"
	}
	return z, ""
}

func unpack(f *zip.File) ([]byte, error) {
	if f.UncompressedSize64 > maxRecording {
		return nil, errors.New("too large")
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	return io.ReadAll(io.LimitReader(r, maxRecording))
}

// leftOut are the names in a message about what is not stored.
func leftOut(body []byte) (map[string]int, error) {
	names := map[string]int{}
	if json.Unmarshal(body, &names) != nil {
		return nil, errors.New("not the expected JSON") // the real error can quote a value
	}
	return names, nil
}
