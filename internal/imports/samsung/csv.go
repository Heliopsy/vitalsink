package samsung

import (
	"bufio"
	"errors"
	"io"
	"strings"
)

const (
	// The widest tables have about 80 short columns.
	maxLine    = 256 << 10
	maxColumns = 1000
	// A note can have line breaks. More than this is a quote that nobody closed.
	maxJoined = 50
)

// lines reads any mix of \n, \r\n and \r, and never keeps more than maxLine of a line.
type lines struct {
	r      *bufio.Reader
	back   []string
	afterR bool
	long   int // lines that were too long and are left out
}

func newLines(r io.Reader) *lines {
	l := &lines{r: bufio.NewReaderSize(r, 64<<10)}
	if b, _ := l.r.Peek(3); string(b) == "\ufeff" {
		_, _ = l.r.Discard(3)
	}
	return l
}

func (l *lines) next() (string, error) {
	if len(l.back) > 0 {
		s := l.back[0]
		l.back = l.back[1:]
		return s, nil
	}
	var line []byte
	size := 0
	for {
		b, err := l.r.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) && size > 0 && size <= maxLine {
				return string(line), nil
			}
			if errors.Is(err, io.EOF) && size > maxLine {
				l.long++
			}
			return "", err
		}
		if b == '\n' && l.afterR {
			l.afterR = false
			continue
		}
		l.afterR = b == '\r'
		if b != '\n' && b != '\r' {
			if size++; size <= maxLine {
				line = append(line, b)
			}
			continue
		}
		if size > maxLine {
			l.long++
		} else if size > 0 {
			return string(line), nil
		}
		line, size = line[:0], 0
	}
}

// row returns the cells of the next row. A quote that is never closed costs only its own
// row, encoding/csv would read on to the end of the file.
func (l *lines) row() ([]string, error) {
	first, err := l.next()
	if err != nil {
		return nil, err
	}
	cells, ok := split(first)
	if ok {
		return cells, nil
	}
	joined, more := first, []string(nil)
	for len(more) < maxJoined && len(joined) < maxLine {
		line, err := l.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		more, joined = append(more, line), joined+"\n"+line
		if cells, ok = split(joined); ok {
			return cells, nil
		}
	}
	l.back = append(more, l.back...)
	return strings.Split(first, ","), nil
}

// split is false when a quoted cell does not end.
func split(s string) ([]string, bool) {
	var cells []string
	for {
		if !strings.HasPrefix(s, `"`) {
			cell, rest, more := strings.Cut(s, ",")
			cells = append(cells, cell)
			if !more {
				return cells, true
			}
			s = rest
			continue
		}
		var cell strings.Builder
		for s = s[1:]; ; {
			part, rest, closed := strings.Cut(s, `"`)
			if !closed {
				return nil, false
			}
			cell.WriteString(part)
			if s = rest; !strings.HasPrefix(s, `"`) {
				break
			}
			cell.WriteByte('"')
			s = s[1:]
		}
		tail, rest, more := strings.Cut(s, ",")
		cells = append(cells, cell.String()+tail)
		if !more {
			return cells, true
		}
		s = rest
	}
}
