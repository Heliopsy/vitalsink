package keep

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/heliopsy/vitalsink/internal/imports/split"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

func collect(t *testing.T, do func(k *Files) error, k Files) (map[string]string, map[string]int, []string) {
	t.Helper()
	files, unknown := map[string]string{}, map[string]int{}
	var bodies []string
	k.Emit = func(m ingest.Message) error {
		if len(m.Body) > 3*split.Piece {
			t.Errorf("a message of %d bytes", len(m.Body))
		}
		bodies = append(bodies, string(m.Body))
		var all message
		if err := json.Unmarshal(m.Body, &all); err != nil {
			t.Fatal(err)
		}
		for _, p := range all.Files {
			files[p.Name] += p.Text + string(p.Data)
		}
		b, err := Parse(m.Body)
		for name, n := range b.Unknown {
			unknown[name] += n
		}
		return err
	}
	if err := do(&k); err != nil {
		t.Fatal(err)
	}
	if err := k.Flush(); err != nil {
		t.Fatal(err)
	}
	return files, unknown, bodies
}

// spec: history-import/Everything about health is kept
func TestFilesStayAsTheyAre(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{
		"long.csv":  {Data: []byte("a,b\n" + strings.Repeat("ä,1\n", 400_000))},
		"small":     {Data: []byte("x")},
		"empty":     {},
		"image.png": {Data: bytes.Repeat([]byte{0xff, 0, '\n', 7}, 200_000)},
		"no-lines":  {Data: []byte(strings.Repeat("ä", split.Piece))},
	}
	got, unknown, _ := collect(t, func(k *Files) error {
		for name := range fsys {
			if err := k.Add(name, name, name); err != nil {
				return err
			}
		}
		return nil
	}, Files{FS: fsys})
	for name, f := range fsys {
		if got[name] != string(f.Data) {
			t.Errorf("%s has changed: %d bytes, then %d", name, len(f.Data), len(got[name]))
		}
		if unknown[name] != 1 {
			t.Errorf("%s counts %d times", name, unknown[name])
		}
	}
}

// spec: history-import/Same file again
func TestOneMoreFileChangesOneMessage(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{"x": {Data: []byte("x")}}
	run := func(from int) []string {
		_, _, bodies := collect(t, func(k *Files) error {
			for i := from; i < 1000; i++ {
				if err := k.Add("x", fmt.Sprintf("file%04d", i), "x"); err != nil {
					return err
				}
			}
			return nil
		}, Files{FS: fsys})
		return bodies
	}
	before := map[string]bool{}
	for _, b := range run(1) {
		before[b] = true
	}
	fresh := 0
	for _, b := range run(0) {
		if !before[b] {
			fresh++
		}
	}
	if len(before) < 3 || fresh != 1 {
		t.Errorf("%d of %d messages are new", fresh, len(before))
	}
}

// spec: history-import/Untrusted files
func TestDamagedFile(t *testing.T) {
	t.Parallel()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, err := z.CreateHeader(&zip.FileHeader{Name: "a", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	file := bytes.Replace(b.Bytes(), []byte("hello"), []byte("hallo"), 1)
	fsys, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	_, unknown, _ := collect(t, func(k *Files) error { return k.Add("a", "a", "curve") }, Files{FS: fsys})
	if want := map[string]int{"curve": 1, LeftOut + "curve (the rest of a damaged file)": 1}; !maps.Equal(unknown, want) {
		t.Error(unknown)
	}
}

// spec: history-import/Nothing silently wrong
func TestProfile(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{"p.csv": {Data: []byte("full_name,date_of_birth,email,gender\nAnna,1990-01-01,a@example.org,FEMALE\n")}, "q.csv": {Data: []byte("name\nAnna\n")}}
	got, _, _ := collect(t, func(k *Files) error {
		for name, want := range map[string]bool{"p.csv": true, "q.csv": false, "none": false} {
			if ok, err := k.Profile(name, name, "profile"); err != nil || ok != want {
				t.Errorf("%s: %t, %v", name, ok, err)
			}
		}
		return nil
	}, Files{FS: fsys})
	if want := map[string]string{"p.csv": "date_of_birth,gender\n1990-01-01,FEMALE\n"}; !maps.Equal(got, want) {
		t.Errorf("%q", got)
	}
}
