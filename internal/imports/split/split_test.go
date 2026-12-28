package split

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestLines(t *testing.T) {
	var file strings.Builder
	file.WriteString("\uFEFFkey,value\r\n")
	const rows = 200_000
	for i := range rows {
		fmt.Fprintf(&file, "%d,%d\n\n", i/7, i)
	}
	same := func(a, b []byte) bool {
		return bytes.Equal(a[:bytes.IndexByte(a, ',')], b[:bytes.IndexByte(b, ',')])
	}
	n, pieces, last := 0, 0, ""
	err := Lines(strings.NewReader(file.String()), same, func(p []byte) error {
		pieces++
		lines := strings.Split(strings.TrimSpace(string(p)), "\n")
		if strings.TrimSpace(lines[0]) != "key,value" {
			t.Fatalf("starts with %q", lines[0])
		}
		n += len(lines) - 1
		first, _, _ := strings.Cut(lines[1], ",")
		if first == last {
			t.Error("two pieces share a key")
		}
		last, _, _ = strings.Cut(lines[len(lines)-1], ",")
		if len(p) > Piece+1000 {
			t.Errorf("%d bytes", len(p))
		}
		return nil
	})
	if err != nil || n != rows || pieces < 3 {
		t.Errorf("%d rows in %d pieces, %v", n, pieces, err)
	}
	// One key for everything has to end too.
	err = Lines(strings.NewReader("a,b\n"+strings.Repeat("1,1\n", 2<<20)), same, func(p []byte) error {
		if len(p) > 5*Piece {
			t.Errorf("%d bytes", len(p))
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
	if err := Lines(strings.NewReader("a,b\n"+strings.Repeat("x", Longest+1)), nil, func([]byte) error { return nil }); !errors.Is(err, ErrDamaged) {
		t.Errorf("long line: %v", err)
	}
	stop := errors.New("stop")
	if err := Lines(strings.NewReader("a\n1\n"), nil, func([]byte) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("error of the caller: %v", err)
	}
}

func TestArray(t *testing.T) {
	read := func(s, key string) (all []string, name string, err error) {
		err = Array(strings.NewReader(s), key, func(n string, v json.RawMessage) { name += n + string(v) }, func(v json.RawMessage) error {
			all = append(all, string(v))
			return nil
		})
		return all, name, err
	}
	if all, _, err := read(`[{"a":1}, 2]`, ""); err != nil || len(all) != 2 || all[0] != `{"a":1}` {
		t.Errorf("%v %v", all, err)
	}
	if all, name, err := read(`{"x":"y","points":[1,2,3],"z":4}`, "points"); err != nil || len(all) != 3 || name != `x"y"z4` {
		t.Errorf("%v %s %v", all, name, err)
	}
	for _, bad := range []string{"", "{}", "[1,", `[1 2]`, `["` + strings.Repeat("x", 5*Longest) + `"]`} {
		if _, _, err := read(bad, ""); !errors.Is(err, ErrDamaged) {
			t.Errorf("%.10s: %v", bad, err)
		}
	}
	for _, bad := range []string{"[]", `{"points":1}`, `{"points":[1`} {
		if _, _, err := read(bad, "points"); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	// Many elements are longer than the limit together.
	if all, _, err := read("["+strings.TrimSuffix(strings.Repeat(`"`+strings.Repeat("x", 1000)+`",`, 9000), ",")+"]", ""); err != nil || len(all) != 9000 {
		t.Errorf("%d elements, %v", len(all), err)
	}
}

func TestJoiner(t *testing.T) {
	n, pieces := 0, 0
	j := Joiner{Emit: func(b []byte) error {
		var v []json.RawMessage
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		n, pieces = n+len(v), pieces+1
		return nil
	}}
	if err := j.Flush(); err != nil || pieces != 0 {
		t.Error("an empty piece")
	}
	for range 3000 {
		if err := j.Add([]byte(`"` + strings.Repeat("x", 500) + `"`)); err != nil {
			t.Fatal(err)
		}
	}
	if err := j.Flush(); err != nil || n != 3000 || pieces != 3 {
		t.Errorf("%d in %d pieces, %v", n, pieces, err)
	}
}
