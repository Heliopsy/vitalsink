// Package split cuts large files of an export into pieces that fit into one message. It reads
// them as streams, because a single file can have gigabytes.
package split

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

const (
	// Piece is about how much of a file goes into one message.
	Piece = 512 << 10
	// Longest is the limit for one line or JSON element. Real ones have a few hundred bytes,
	// a workout with all its events some ten thousand.
	Longest = 1 << 20
)

// ErrDamaged means that the rest of a file cannot be read.
var ErrDamaged = errors.New("the file is damaged or has an unexpected form")

// Lines calls emit with pieces of a text file. Each starts with the first line of the file.
// same reports whether two lines must stay together; nil means that they never have to.
func Lines(r io.Reader, same func(a, b []byte) bool, emit func([]byte) error) error {
	in := bufio.NewScanner(r)
	in.Buffer(make([]byte, 64<<10), Longest)
	if !in.Scan() {
		return damaged(in.Err())
	}
	head := append(bytes.Clone(bytes.TrimPrefix(in.Bytes(), []byte("\uFEFF"))), '\n')
	piece := bytes.Clone(head)
	last := 0       // where the last line starts
	quoted := false // inside of a cell with several lines
	for in.Scan() {
		line := in.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		// What has to stay together is small. The second limit is for files where it is not.
		if len(piece) >= 4*Piece || len(piece) >= Piece && !quoted && (same == nil || !same(piece[last:len(piece)-1], line)) {
			if err := emit(piece); err != nil {
				return err
			}
			piece = bytes.Clone(head)
		}
		if bytes.Count(line, []byte{'"'})%2 == 1 {
			quoted = !quoted
		}
		last = len(piece)
		piece = append(append(piece, line...), '\n')
	}
	if len(piece) > len(head) {
		if err := emit(piece); err != nil {
			return err
		}
	}
	return damaged(in.Err())
}

func damaged(err error) error {
	if err == nil {
		return nil
	}
	return ErrDamaged
}

// limited fails if one element is longer than allowed. The decoder would keep all of it in memory.
type limited struct {
	r    io.Reader
	left int
}

func (l *limited) Read(p []byte) (int, error) {
	if l.left <= 0 {
		return 0, ErrDamaged
	}
	if len(p) > l.left {
		p = p[:l.left]
	}
	n, err := l.r.Read(p)
	l.left -= n
	return n, err
}

// Array calls each with every element of the JSON array in r, or of the array with the name
// key in the object in r. Other members of the object go to other, which can be nil.
func Array(r io.Reader, key string, other func(name string, value json.RawMessage), each func(json.RawMessage) error) error {
	// The decoder reads ahead, by less than twice its longest element.
	const most = 4 * Longest
	in := &limited{r: r, left: most}
	d := json.NewDecoder(in)
	open := func() error {
		for d.More() {
			in.left = most
			var v json.RawMessage
			if err := d.Decode(&v); err != nil {
				return ErrDamaged
			}
			if err := each(v); err != nil {
				return err
			}
		}
		if _, err := d.Token(); err != nil {
			return ErrDamaged
		}
		return nil
	}
	t, err := d.Token()
	if err != nil {
		return ErrDamaged
	}
	if key == "" {
		if t != json.Delim('[') {
			return ErrDamaged
		}
		return open()
	}
	if t != json.Delim('{') {
		return ErrDamaged
	}
	for d.More() {
		in.left = most
		name, err := d.Token()
		if err != nil {
			return ErrDamaged
		}
		if name == key {
			if t, err := d.Token(); err != nil || t != json.Delim('[') {
				return ErrDamaged
			}
			if err := open(); err != nil {
				return err
			}
			continue
		}
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return ErrDamaged
		}
		if other != nil {
			other(name.(string), v)
		}
	}
	return nil
}

// Joiner collects JSON elements and emits them as arrays of a limited size.
type Joiner struct {
	Emit  func([]byte) error
	piece []byte
}

// Add takes one element.
func (j *Joiner) Add(v []byte) error {
	if len(j.piece) > 0 && len(j.piece)+len(v) > Piece {
		if err := j.Flush(); err != nil {
			return err
		}
	}
	if len(j.piece) == 0 {
		j.piece = append(j.piece, '[')
	} else {
		j.piece = append(j.piece, ',', '\n')
	}
	j.piece = append(j.piece, v...)
	return nil
}

// Flush emits what is left.
func (j *Joiner) Flush() error {
	if len(j.piece) == 0 {
		return nil
	}
	piece := append(j.piece, ']')
	j.piece = nil
	return j.Emit(piece)
}
