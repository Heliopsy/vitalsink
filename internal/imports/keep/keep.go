// Package keep stores the files of an export that vitalsink cannot show yet. A later version
// reads them from the originals, without the export.
package keep

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"io/fs"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/heliopsy/vitalsink/internal/imports/split"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

const (
	// Kind is the kind of the messages with such files.
	Kind = "kept"
	// LeftOut starts the names in Batch.Unknown of what is not stored at all. Everything
	// else in there is in the original.
	LeftOut = "left out: "

	perMessage = 64
)

// Piece is a file or a part of one. Text is as it was, and Data is for what is not UTF-8.
type Piece struct {
	Name    string `json:"name"`  // the same in every export
	Label   string `json:"label"` // the type of data, for people
	Part    int    `json:"part"`
	Damaged bool   `json:"damaged,omitempty"` // the rest could not be read
	Text    string `json:"text,omitempty"`
	Data    []byte `json:"data,omitempty"`
}

type message struct {
	Files []Piece `json:"files"`
}

// Files collects small files into messages, and cuts large ones.
type Files struct {
	FS   fs.FS
	Emit func(ingest.Message) error

	open []Piece
	size int
}

// Add stores the file at path.
func (k *Files) Add(path, name, label string) error {
	f, err := k.FS.Open(path)
	if err != nil {
		return k.put(Piece{Name: name, Label: label, Damaged: true}, true)
	}
	defer func() { _ = f.Close() }()
	return k.stream(f, name, label)
}

func (k *Files) stream(r io.Reader, name, label string) error {
	buf := make([]byte, 0, split.Piece)
	for part := 0; ; part++ {
		n, err := io.ReadFull(r, buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		last := err != nil
		cut := len(buf)
		if !last {
			// Whole lines are easier to read later, and never half a letter.
			if i := bytes.LastIndexByte(buf, '\n'); i >= 0 {
				cut = i + 1
			}
		}
		p := Piece{Name: name, Label: label, Part: part, Damaged: last && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF)}
		// A cut entry of an archive ends with the same error as a last piece that is not full.
		if last && errors.Is(err, io.ErrUnexpectedEOF) {
			if _, again := r.Read(make([]byte, 1)); again != nil && !errors.Is(again, io.EOF) {
				p.Damaged = true
			}
		}
		if utf8.Valid(buf[:cut]) {
			p.Text = string(buf[:cut])
		} else {
			p.Data = bytes.Clone(buf[:cut])
		}
		if err := k.put(p, last); err != nil || last {
			return err
		}
		buf = buf[:copy(buf, buf[cut:])]
	}
}

// health are the columns of a profile that say something about the body.
var health = regexp.MustCompile(`(?i)sex|gender|birth|height|weight`)

// Profile stores only the columns of a table that say something about the body, not the name
// or the address of a person. It reports whether there was one.
func (k *Files) Profile(path, name, label string) (bool, error) {
	f, err := k.FS.Open(path)
	if err != nil {
		return false, nil //nolint:nilerr // like a file without such columns
	}
	defer func() { _ = f.Close() }()
	r := csv.NewReader(io.LimitReader(f, split.Piece))
	r.FieldsPerRecord, r.LazyQuotes = -1, true
	rows, err := r.ReadAll()
	if err != nil || len(rows) == 0 {
		return false, nil //nolint:nilerr // the same
	}
	var out strings.Builder
	w := csv.NewWriter(&out)
	some := false
	for _, row := range rows {
		var cells []string
		for i, c := range row {
			if i < len(rows[0]) && health.MatchString(rows[0][i]) {
				cells = append(cells, c)
			}
		}
		if len(cells) > 0 {
			some = true
			_ = w.Write(cells)
		}
	}
	w.Flush()
	if !some {
		return false, nil
	}
	return true, k.put(Piece{Name: name, Label: label, Text: out.String()}, true)
}

// Text stores a text that was made from a file.
func (k *Files) Text(name, label, text string) error {
	return k.put(Piece{Name: name, Label: label, Text: text}, true)
}

// Data stores a small file that is in memory already.
func (k *Files) Data(name, label string, data []byte) error {
	return k.put(Piece{Name: name, Label: label, Data: data}, true)
}

func (k *Files) put(p Piece, last bool) error {
	size := len(p.Text) + len(p.Data)*4/3
	if len(k.open) > 0 && k.size+size > 2*split.Piece {
		if err := k.Flush(); err != nil {
			return err
		}
	}
	k.open = append(k.open, p)
	k.size += size
	// Where a message ends depends on the names in it. So one more file in a later export
	// changes one message, and not all that follow.
	if last && crc32.ChecksumIEEE([]byte(p.Name))%perMessage == 0 || k.size > split.Piece {
		return k.Flush()
	}
	return nil
}

// Flush stores what is left.
func (k *Files) Flush() error {
	if len(k.open) == 0 {
		return nil
	}
	b, err := json.Marshal(message{k.open})
	if err != nil {
		return err
	}
	k.open, k.size = nil, 0
	return k.Emit(ingest.Message{Kind: Kind, Body: b})
}

// Parse counts the files by label. Nothing in them is shown yet.
func Parse(body []byte) (ingest.Batch, error) {
	return ParseWith(body, func(Piece) bool { return false })
}

// ParseWith counts only the files that read does not want.
func ParseWith(body []byte, read func(Piece) bool) (ingest.Batch, error) {
	var m message
	b := ingest.Batch{Unknown: map[string]int{}}
	if json.Unmarshal(body, &m) != nil {
		return b, errors.New("not a message with kept files")
	}
	for _, p := range m.Files {
		if read(p) {
			continue
		}
		if p.Part == 0 {
			b.Unknown[p.Label]++
		}
		if p.Damaged {
			b.Unknown[LeftOut+p.Label+" (the rest of a damaged file)"]++
		}
	}
	return b, nil
}
