package imports

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

// toy is a format with one weight per line of toy.txt. The line "?" is not understood, and
// "!" breaks the parser.
var toy = Format{
	Name: "toy", Title: "Toy",
	Detect: func(fsys fs.FS) bool { _, err := fs.Stat(fsys, "toy.txt"); return err == nil },
	Read: func(_ context.Context, fsys fs.FS, emit func(ingest.Message) error) error {
		b, err := fs.ReadFile(fsys, "toy.txt")
		if err != nil {
			return err
		}
		for line := range strings.Lines(string(b)) {
			if err := emit(ingest.Message{Kind: "line", Body: []byte(strings.TrimSpace(line))}); err != nil {
				return err
			}
		}
		return nil
	},
	Parser: ingest.Parser{Version: "1", Parse: func(m ingest.Message) (ingest.Batch, error) {
		if string(m.Body) == "?" {
			return ingest.Batch{Unknown: map[string]int{"riddle": 1}}, nil
		}
		n, err := strconv.Atoi(string(m.Body))
		if err != nil {
			return ingest.Batch{}, errors.New("no number")
		}
		at := time.Date(2026, 3, n, 8, 0, 0, 0, time.UTC)
		return ingest.Batch{Readings: []ingest.Reading{{Record: ingest.Record{Source: ingest.Source{Provider: "toy"}, ID: string(m.Body), Version: time.Unix(0, 0)},
			Metric: "weight", Unit: "kg", Value: 70, Start: at, End: at}}}, nil
	}},
}

func TestMain(m *testing.M) {
	Formats = append(Formats, toy)
	os.Exit(m.Run())
}

func pack(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, content := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// claim changes the unpacked size that the only entry says it has.
func claim(file []byte, size uint32) []byte {
	file = bytes.Clone(file)
	binary.LittleEndian.PutUint32(file[bytes.LastIndex(file, []byte("PK\x01\x02"))+24:], size)
	return file
}

// locked sets the mark of an entry with a password.
func locked(file []byte) []byte {
	file = bytes.Clone(file)
	file[bytes.LastIndex(file, []byte("PK\x01\x02"))+8] |= 1
	return file
}

type place struct {
	*Inbox
	anna, ben string
}

func newPlace(t *testing.T) place {
	t.Helper()
	d := testdb.New(t)
	admin := testdb.Pool(t, d.AdminURL)
	p := place{}
	for name, id := range map[string]*string{"anna": &p.anna, "ben": &p.ben} {
		if err := identity.CreateTenant(t.Context(), admin, name, "Europe/Berlin"); err != nil {
			t.Fatal(err)
		}
		var err error
		if *id, err = identity.TenantID(t.Context(), admin, name); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	in := &ingest.Ingester{Pool: testdb.Pool(t, d.AppURL), Parsers: map[string]ingest.Parser{"toy": toy.Parser}}
	if p.Inbox, err = NewInbox(t.TempDir(), in); err != nil {
		t.Fatal(err)
	}
	return p
}

func (p place) list(t *testing.T, tenant string) []Import {
	t.Helper()
	var all []Import
	err := db.InTenant(t.Context(), p.Ingester.Pool, tenant, func(tx pgx.Tx) error {
		var err error
		all, err = p.List(t.Context(), tx, tenant, 10)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func count(t *testing.T, pool *pgxpool.Pool, tenant, table string) int {
	t.Helper()
	var n int
	err := db.InTenant(t.Context(), pool, tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n)
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// spec: history-import/Upload a file
// spec: history-import/Originals of an import
// spec: history-import/Same file again
func TestFileIsReadOnceAndDeleted(t *testing.T) {
	t.Parallel()
	p, ctx := newPlace(t), t.Context()
	file := pack(t, map[string]string{"toy.txt": "1\n2\n?\n!\n2"})
	if err := p.Add(ctx, p.anna, bytes.NewReader(file)); err != nil {
		t.Fatal(err)
	}
	if err := p.Add(ctx, p.anna, bytes.NewReader(file)); !errors.Is(err, ErrBusy) {
		t.Errorf("second file: %v", err)
	}
	if all := p.list(t, p.anna); len(all) != 1 || all[0].Status != "waiting" {
		t.Fatalf("before the job: %+v", all)
	}
	if err := p.Run(ctx); err != nil {
		t.Fatal(err)
	}
	all := p.list(t, p.anna)
	r := all[0].Result
	if all[0].Status != "done" || r.Found != 2 || r.New != 2 || r.Parts != 5 || r.FailedParts != 1 || r.Kept["riddle"] != 1 {
		t.Errorf("first import: %+v", all[0])
	}
	if left, _ := os.ReadDir(p.Dir); len(left) != 0 {
		t.Errorf("%d files are left", len(left))
	}
	if n := count(t, p.Ingester.Pool, p.anna, "raw_message"); n != 4 {
		t.Errorf("%d originals", n)
	}

	// The same again, with one more day.
	if err := p.Add(ctx, p.anna, bytes.NewReader(pack(t, map[string]string{"toy.txt": "1\n2\n?\n!\n3"}))); err != nil {
		t.Fatal(err)
	}
	if err := p.Run(ctx); err != nil {
		t.Fatal(err)
	}
	r = p.list(t, p.anna)[0].Result
	if r.Found != 3 || r.New != 1 || r.KnownParts != 4 || r.Kept["riddle"] != 1 || r.FailedParts != 1 {
		t.Errorf("second import: %+v", r)
	}
	if a, b := count(t, p.Ingester.Pool, p.anna, "raw_message"), count(t, p.Ingester.Pool, p.anna, "reading"); a != 5 || b != 3 {
		t.Errorf("%d originals and %d readings", a, b)
	}
	if len(p.list(t, p.ben)) != 0 {
		t.Error("the other person sees the import")
	}
}

// spec: history-import/Same file again
func TestInterruptedImportContinues(t *testing.T) {
	t.Parallel()
	p, ctx := newPlace(t), t.Context()
	if err := p.Add(ctx, p.anna, bytes.NewReader(pack(t, map[string]string{"toy.txt": "1\n2\n3\n4"}))); err != nil {
		t.Fatal(err)
	}
	short, stop := context.WithCancel(ctx)
	defer stop()
	parse, calls := toy.Parser, 0
	parse.Parse = func(m ingest.Message) (ingest.Batch, error) {
		if calls++; calls == 3 {
			stop()
		}
		return toy.Parser.Parse(m)
	}
	p.Ingester.Parsers["toy"] = parse
	if err := p.Run(short); err == nil {
		t.Fatal("the job did not notice the end")
	}
	if all := p.list(t, p.anna); all[0].Status != "running" || all[0].Result.New != 2 {
		t.Errorf("interrupted: %+v", all[0])
	}
	// The third part is stored but not read. The regular job for such messages does that later.
	if err := p.Run(ctx); err != nil {
		t.Fatal(err)
	}
	r := p.list(t, p.anna)[0]
	if r.Status != "done" || r.Result.Parts != 4 || r.Result.New != 3 || r.Result.KnownParts != 0 {
		t.Errorf("continued: %+v", r)
	}
	if n := count(t, p.Ingester.Pool, p.anna, "raw_message"); n != 4 {
		t.Errorf("%d originals", n)
	}
}

// spec: history-import/Upload a file
func TestLostFile(t *testing.T) {
	t.Parallel()
	p, ctx := newPlace(t), t.Context()
	file := pack(t, map[string]string{"toy.txt": "1"})
	if err := p.Add(ctx, p.anna, bytes.NewReader(file)); err != nil {
		t.Fatal(err)
	}
	left, _ := filepath.Glob(filepath.Join(p.Dir, "*"))
	if err := os.Remove(left[0]); err != nil {
		t.Fatal(err)
	}
	if all := p.list(t, p.anna); all[0].Status != "failed" || all[0].Problem != ErrLost.Error() {
		t.Errorf("%+v", all[0])
	}
	if err := p.Add(ctx, p.anna, bytes.NewReader(file)); err != nil {
		t.Errorf("a new try: %v", err)
	}
}

// spec: history-import/Untrusted files
func TestUntrustedArchives(t *testing.T) {
	t.Parallel()
	p, ctx := newPlace(t), t.Context()
	one := pack(t, map[string]string{"toy.txt": "1"})
	// The entry in the list, repeated as often as it takes.
	at, end := bytes.LastIndex(one, []byte("PK\x01\x02")), bytes.LastIndex(one, []byte("PK\x05\x06"))
	n := maxEntries + 1
	many := slices.Concat(one[:at], bytes.Repeat(one[at:end], n), one[end:])
	tail := many[len(many)-len(one[end:]):]
	binary.LittleEndian.PutUint16(tail[8:], uint16(n%65536))     //nolint:gosec // the format cuts it too
	binary.LittleEndian.PutUint16(tail[10:], uint16(n%65536))    //nolint:gosec // the same
	binary.LittleEndian.PutUint32(tail[12:], uint32(n*(end-at))) //nolint:gosec // it fits
	for name, c := range map[string]struct {
		file []byte
		want error
	}{
		"text":      {[]byte("hello"), ErrNotZip},
		"empty":     {nil, ErrNotZip},
		"cut":       {pack(t, map[string]string{"toy.txt": "1"})[:30], ErrNotZip},
		"unknown":   {pack(t, map[string]string{"a.txt": "1"}), ErrFormat},
		"bomb":      {claim(one, math.MaxUint32-1), ErrTooMuch},
		"ratio":     {claim(one, alwaysAllowed+1), ErrTooMuch},
		"entries":   {many, ErrTooMuch},
		"parent":    {pack(t, map[string]string{"toy.txt": "1", "../x": ""}), ErrPath},
		"password":  {locked(one), ErrLocked},
		"encoding":  {pack(t, map[string]string{"toy.txt": "1", "caf\xe9": ""}), ErrNames},
		"root":      {pack(t, map[string]string{"toy.txt": "1", "/x": ""}), ErrPath},
		"backslash": {pack(t, map[string]string{"toy.txt": "1", `..\x`: ""}), ErrPath},
	} {
		if err := p.Add(ctx, p.anna, bytes.NewReader(c.file)); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The list of entries has to fit into memory.
	long := map[string]string{}
	for i := range maxDirectory/60_000 + 1 {
		long[strconv.Itoa(i)+strings.Repeat("x", 60_000)] = ""
	}
	if err := p.Add(ctx, p.anna, bytes.NewReader(pack(t, long))); !errors.Is(err, ErrTooMuch) {
		t.Errorf("names: %v", err)
	}
	if left, _ := os.ReadDir(p.Dir); len(left) != 0 || len(p.list(t, p.anna)) != 0 || count(t, p.Ingester.Pool, p.anna, "raw_message") != 0 {
		t.Error("a refused file left something behind")
	}
	if _, _, err := Spool(p.Dir, strings.NewReader("12345"), 4); !errors.Is(err, ErrTooBig) {
		t.Errorf("too big: %v", err)
	}
}

// An entry with more data than it claims must not be read any further.
//
// spec: history-import/Untrusted files
func TestEntryThatLies(t *testing.T) {
	t.Parallel()
	file := claim(pack(t, map[string]string{"toy.txt": strings.Repeat("1\n", 1000)}), 10)
	_, fsys, err := Detect(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	if b, err := fs.ReadFile(fsys, "toy.txt"); err == nil || len(b) > 4096 {
		t.Errorf("%d bytes, %v", len(b), err)
	}
}

// broken is a disk that fails after some time.
type broken struct {
	io.ReaderAt
	reads int
}

func (b *broken) ReadAt(p []byte, off int64) (int, error) {
	if b.reads--; b.reads < 0 {
		return 0, errors.New("input/output error")
	}
	return b.ReaderAt.ReadAt(p, off)
}

// spec: history-import/Same file again
func TestDiskFaultIsNoDamage(t *testing.T) {
	t.Parallel()
	p := newPlace(t)
	file := pack(t, map[string]string{"toy.txt": "1\n2"})
	for reads := range 20 {
		f, fsys, err := Detect(&broken{bytes.NewReader(file), reads}, int64(len(file)))
		if err == nil {
			_, err = Run(t.Context(), p.Ingester, p.anna, f, fsys, time.Now(), 0, func(Result) error { return nil })
		}
		if err == nil {
			return // read to the end
		}
		if err.Error() != "input/output error" {
			t.Errorf("after %d reads: %v", reads, err)
		}
	}
	t.Error("never finished")
}
