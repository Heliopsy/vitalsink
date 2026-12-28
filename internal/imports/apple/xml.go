package apple

import (
	"bufio"
	"bytes"
	"errors"
	"html"
	"io"
	"slices"
	"strings"
)

// This package cuts the file into elements itself. encoding/xml stops at the first fault,
// and exports have them: iOS 16 wrote a broken document type and attributes twice. Here a
// fault costs only the element that has it. Document types are skipped, so no entity of
// theirs is ever expanded.

// element is one child of the root, as it is in the file.
type element struct {
	name string
	raw  []byte // valid until the next call
	head int    // length of its first tag
}

// tops are the children of HealthData. One inside another means that the outer one has
// lost its end. Only records are also found inside others.
var tops = []string{"Record", "Correlation", "Workout", "ActivitySummary", "ClinicalRecord", "Audiogram", "VisionPrescription"}

type splitter struct {
	r     *bufio.Reader
	root  string
	limit int

	buf  []byte // the element
	over bool   // it is longer than the limit

	tag  []byte // the tag that was read last
	name string
	kind int
	held bool // it is not used yet

	broken, long int  // elements that are left out
	complete     bool // the end of the root was there
}

const (
	opening = iota
	closing
	single
)

var errBroken = errors.New("broken tag")

// split skips everything in front of the root.
func split(r io.Reader, root string, limit int) (*splitter, error) {
	s := &splitter{r: bufio.NewReaderSize(r, 64<<10), root: root, limit: limit}
	for {
		if _, err := s.r.ReadSlice('<'); errors.Is(err, bufio.ErrBufferFull) {
			continue
		} else if err != nil {
			return nil, err
		}
		next, err := s.r.Peek(len(root) + 1)
		if err != nil {
			return nil, err
		}
		if string(next[:len(root)]) != root || !strings.ContainsRune(" \t\r\n>", rune(next[len(root)])) {
			continue
		}
		if err := s.rest(); err != nil && !errors.Is(err, errBroken) {
			return nil, err
		}
		return s, nil
	}
}

func (s *splitter) keep(b []byte) {
	if len(s.buf)+len(b) > s.limit {
		s.over = true
	}
	if !s.over {
		s.buf = append(s.buf, b...)
	}
}

// read keeps the text up to the next tag, and reads that tag. It leaves out comments.
func (s *splitter) read() error {
	for {
		text, err := s.r.ReadSlice('<')
		s.keep(bytes.TrimSuffix(text, []byte("<")))
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			return err
		}
		end := ""
		for _, special := range [][2]string{{"!--", "-->"}, {"![CDATA[", "]]>"}, {"?", "?>"}, {"!", ">"}} {
			if next, _ := s.r.Peek(len(special[0])); string(next) == special[0] {
				end = special[1]
				break
			}
		}
		if end == "" {
			return s.rest()
		}
		if err := s.skip(end); err != nil {
			return err
		}
	}
}

func (s *splitter) skip(end string) error {
	var last [3]byte
	for !strings.HasSuffix(string(last[:]), end) {
		b, err := s.r.ReadByte()
		if err != nil {
			return err
		}
		last = [3]byte{last[1], last[2], b}
	}
	return nil
}

// rest reads a tag after its "<".
func (s *splitter) rest() error {
	s.tag = append(s.tag[:0], '<')
	quote, before := byte(0), byte(0)
	for {
		b, err := s.r.ReadByte()
		if err != nil {
			return err
		}
		if b == '<' { // not allowed in a tag, not even in quotes
			_ = s.r.UnreadByte() // works, a byte was just read
			return errBroken
		}
		if len(s.tag) < s.limit {
			s.tag = append(s.tag, b)
		} else {
			s.over = true
		}
		switch {
		case b == quote:
			quote = 0
		case quote == 0 && (b == '"' || b == '\''):
			quote = b
		case quote == 0 && b == '>':
			s.name, s.kind = describe(s.tag)
			if before == '/' && s.kind == opening {
				s.kind = single // of a tag that is too long to keep
			}
			return nil
		}
		before = b
	}
}

func describe(tag []byte) (name string, kind int) {
	tag = bytes.TrimSuffix(tag[1:], []byte(">"))
	if rest, ok := bytes.CutPrefix(tag, []byte("/")); ok {
		tag, kind = rest, closing
	} else if rest, ok := bytes.CutSuffix(tag, []byte("/")); ok {
		tag, kind = rest, single
	}
	if i := bytes.IndexAny(tag, " \t\r\n"); i >= 0 {
		tag = tag[:i]
	}
	return string(tag), kind
}

// next returns io.EOF after the last element, and also when the file ends too early.
func (s *splitter) next() (element, error) {
	for {
		if !s.held {
			err := s.read()
			if errors.Is(err, errBroken) {
				s.broken++
				continue
			}
			if err != nil {
				return element{}, err
			}
		}
		s.held, s.over = false, len(s.tag) >= s.limit
		if s.kind == closing {
			if s.name == s.root {
				s.complete = true
				return element{}, io.EOF
			}
			continue // what is left of a broken element
		}
		s.buf = s.buf[:0]
		s.keep(s.tag)
		e := element{name: s.name, head: len(s.buf)}
		if s.kind != single {
			ok, err := s.finish(e.name)
			if err != nil {
				return element{}, err
			}
			if !ok {
				continue
			}
		}
		if s.over {
			s.long++
			continue
		}
		e.raw = s.buf
		return e, nil
	}
}

// finish reads up to the end tag of an element. It is false when there is none.
func (s *splitter) finish(name string) (bool, error) {
	for {
		err := s.read()
		if errors.Is(err, errBroken) {
			s.broken++
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if s.kind != closing && slices.Contains(tops, name) && slices.Contains(tops, s.name) && (s.name != "Record" || name == "Record") {
			s.broken++
			s.held = true
			return false, nil
		}
		s.keep(s.tag)
		if s.kind == closing && s.name == name {
			return true, nil
		}
	}
}

// attributes holds the names and values of a tag, in their order. An attribute can be there twice.
type attributes [][2]string

func (a attributes) get(name string) string {
	for _, v := range a {
		if v[0] == name {
			return v[1]
		}
	}
	return ""
}

func parseTag(tag []byte) attributes {
	var out attributes
	rest := string(tag)
	rest = rest[max(strings.IndexAny(rest, " \t\r\n"), 0):]
	for {
		name, value, ok := strings.Cut(rest, "=")
		value = strings.TrimLeft(value, " \t\r\n")
		if !ok || value == "" || value[0] != '"' && value[0] != '\'' {
			return out
		}
		value, rest, ok = strings.Cut(value[1:], value[:1])
		if !ok {
			return out
		}
		if strings.Contains(value, "&") {
			value = html.UnescapeString(value) // knows only single characters
		}
		out = append(out, [2]string{strings.TrimSpace(name), strings.ToValidUTF8(value, "\ufffd")})
	}
}

// inner calls each for every tag inside an element, after its first one.
func inner(e element, each func(name string, kind int, tag []byte)) {
	s := splitter{r: bufio.NewReaderSize(bytes.NewReader(e.raw[e.head:]), 4<<10), limit: len(e.raw) + 1}
	for {
		err := s.read()
		s.buf, s.over = s.buf[:0], false
		if errors.Is(err, errBroken) {
			continue
		}
		if err != nil {
			return
		}
		each(s.name, s.kind, s.tag)
	}
}
