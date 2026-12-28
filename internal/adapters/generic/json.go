package generic

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// problem is the first error in a message. It never contains a value.
type problem struct{ position, reason string }

func (p *problem) Error() string { return strings.TrimSpace(p.position + " " + p.reason) }

// reader walks through a document in its own order, so that the first error it meets is the
// first one in the document. Decoding into structs would report a wrong type at the end
// before an impossible value at the start.
type reader struct{ d *jsontext.Decoder }

func newReader(body []byte) reader { return reader{jsontext.NewDecoder(bytes.NewReader(body))} }

// fail reports what was read last.
func (r reader) fail(reason string) error {
	return &problem{position(r.d.StackPointer()), reason}
}

// failAt reports a field of the object that was read last.
func (r reader) failAt(field, reason string) error {
	return &problem{position(r.d.StackPointer().AppendToken(field)), reason}
}

func (r reader) token() (jsontext.Token, error) {
	t, err := r.d.ReadToken()
	if err == nil {
		return t, nil
	}
	if syntax, ok := errors.AsType[*jsontext.SyntacticError](err); ok {
		reason := fmt.Sprintf("is not valid JSON, at byte %d", syntax.ByteOffset)
		if errors.Is(err, jsontext.ErrDuplicateName) {
			reason = "occurs twice"
		}
		return t, &problem{position(syntax.JSONPointer), reason}
	}
	return t, &problem{"", "the message is empty or ends too early"}
}

// end makes sure that nothing follows the document.
func (r reader) end() error {
	if _, err := r.d.ReadToken(); !errors.Is(err, io.EOF) {
		return &problem{"", "something follows the end of the message"}
	}
	return nil
}

// object calls field for each name. The callback reads the value, or returns unknownField.
func (r reader) object(field func(name string) error, required ...string) error {
	t, err := r.token()
	if err != nil {
		return err
	}
	if t.Kind() != jsontext.KindBeginObject {
		return r.fail("must be an object")
	}
	var seen []string
	for {
		if t, err = r.token(); err != nil {
			return err
		}
		if t.Kind() == jsontext.KindEndObject {
			break
		}
		name := t.String()
		if err := field(name); err != nil {
			return err
		}
		seen = append(seen, name)
	}
	for _, name := range required {
		if !slices.Contains(seen, name) {
			return r.failAt(name, "is missing")
		}
	}
	return nil
}

// unknownField names the field only if it looks like one, because a broken script may have
// put a value there.
func (r reader) unknownField() error {
	if p := r.d.StackPointer(); !harmlessName.MatchString(p.LastToken()) {
		return &problem{position(p.Parent()), "has an unknown field"}
	}
	return r.fail("is not a known field")
}

// array calls item before each element is read.
func (r reader) array(limit int, item func() error) error {
	t, err := r.token()
	if err != nil {
		return err
	}
	if t.Kind() != jsontext.KindBeginArray {
		return r.fail("must be an array")
	}
	for n := 0; r.d.PeekKind() != jsontext.KindEndArray; n++ {
		if n == limit {
			return &problem{position(r.d.StackPointer().Parent()), fmt.Sprintf("has more than %d items", limit)}
		}
		if err := item(); err != nil {
			return err
		}
	}
	_, err = r.token()
	return err
}

func (r reader) text(dst *string, pattern *regexp.Regexp, reason string) error {
	t, err := r.token()
	if err != nil {
		return err
	}
	if t.Kind() != jsontext.KindString || !pattern.MatchString(t.String()) {
		return r.fail(reason)
	}
	*dst = t.String()
	return nil
}

func (r reader) number(dst *float64, low, high float64) error {
	t, err := r.token()
	if err != nil {
		return err
	}
	if t.Kind() != jsontext.KindNumber {
		return r.fail("must be a number")
	}
	// Too large for a float64 is an error, but the result is still useful: it is too large.
	f, err := t.Float()
	if err != nil && !math.IsInf(f, 0) && math.Abs(f) != math.MaxFloat64 {
		return r.fail("must be a number")
	}
	if f < low || f > high {
		return r.fail(fmt.Sprintf("must be from %s to %s", plain(low), plain(high)))
	}
	*dst = f
	return nil
}

func plain(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// moment is a time and what the source said about its local time.
type moment struct {
	time.Time
	offset *int // minutes, nil for "Z", which says nothing about local time
}

var offsetPattern = regexp.MustCompile(`(Z|[+-](0\d|1[0-7]):[0-5]\d|[+-]18:00)$`)

func (r reader) moment(dst *moment, latest time.Time) error {
	t, err := r.token()
	if err != nil {
		return err
	}
	const reason = "must be a time with an offset, like 2026-06-01T07:00:00+02:00"
	var at time.Time
	if s := t.String(); t.Kind() != jsontext.KindString || !offsetPattern.MatchString(s) || at.UnmarshalText([]byte(s)) != nil {
		return r.fail(reason)
	}
	switch {
	case at.Unix() < 0:
		return r.fail("is before 1970")
	case at.After(latest):
		return r.fail("is in the future")
	}
	*dst = moment{Time: at}
	if !strings.HasSuffix(t.String(), "Z") {
		_, seconds := at.Zone()
		dst.offset = new(seconds / 60)
	}
	return nil
}

var harmlessName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,39}$`)

// position writes a JSON pointer like code: readings[3].start. It stops before a name that
// does not look like a field.
func position(p jsontext.Pointer) string {
	var b strings.Builder
	for token := range p.Tokens() {
		if _, err := strconv.ParseUint(token, 10, 32); err == nil {
			b.WriteString("[" + token + "]")
			continue
		}
		if !harmlessName.MatchString(token) {
			break
		}
		if b.Len() > 0 {
			b.WriteByte('.')
		}
		b.WriteString(token)
	}
	return b.String()
}
