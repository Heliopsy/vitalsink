package google

import (
	"encoding/json"
	"errors"
	"io"
	"path"
	"strings"

	"github.com/heliopsy/vitalsink/internal/imports/split"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// stream is one file of the folder "All Data". Its name can be cut off, so the origin comes
// from the content: derived:com.google.step_count.delta:com.google.android.gms:merge_step_deltas
type stream struct{ name, origin string }

func (s stream) parts() (kind, dataType, app, title string) {
	p := append(strings.SplitN(s.origin, ":", 4), "", "", "", "")
	return p[0], p[1], p[2], p[3]
}

// merged streams are what Google made of all others of the same type.
func (s stream) merged() bool {
	kind, _, _, title := s.parts()
	return kind == "derived" && strings.HasPrefix(title, "merge_")
}

func (r *reader) fit(name string, p place, ext string, points *[]string) error {
	switch folder := strings.ToLower(p.folder); {
	case folder == "all data" && ext == ".json":
		*points = append(*points, name)
	case folder == "all sessions" && ext == ".json":
		return r.open(name, "session", func(f io.Reader) error {
			b, err := io.ReadAll(io.LimitReader(f, split.Longest+1))
			if err != nil || len(b) > split.Longest {
				return r.keep(name, "session", "damaged or too long")
			}
			return r.emit(ingest.Message{Kind: kindSession, Body: b})
		})
	case folder == "daily activity metrics":
		return r.keep(name, p.folder, "the same values once more")
	case folder == "activities":
		return r.keep(name, p.folder, "routes, not read yet")
	default:
		return r.keep(name, p.folder, "")
	}
	return r.ctx.Err()
}

// points reads one stream per type if Google has merged it, else those that apps recorded.
// Reading more would hold the same steps several times.
func (r *reader) points(names []string) error {
	var all []stream
	merged := map[string]bool{}
	for _, name := range names {
		s, damaged := stream{name: name}, true
		if err := r.open(name, path.Base(name), func(f io.Reader) (err error) {
			s.origin, err = origin(f)
			if damaged = err != nil; errors.Is(err, split.ErrDamaged) {
				return nil // it is kept as it is
			}
			return err
		}); err != nil {
			return err
		}
		if damaged {
			if err := r.keep(name, "Google Fit data", ""); err != nil {
				return err
			}
			continue
		}
		all = append(all, s)
		if _, dataType, _, _ := s.parts(); s.merged() {
			merged[dataType] = true
		}
	}
	for _, s := range all {
		kind, dataType, _, _ := s.parts()
		short := strings.TrimPrefix(dataType, "com.google.")
		var err error
		switch {
		case s.origin == "":
			err = r.keep(s.name, "Google Fit data", "")
		case fitTypes[dataType].metric == "":
			err = r.keep(s.name, short, notShown["fit/"+short])
		case s.merged(), kind == "raw" && !merged[dataType]:
			err = r.stream(s, short)
		default:
			err = r.keep(s.name, short, "the same values once more")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

var errFound = errors.New("found")

// origin reads the start of a file.
func origin(f io.Reader) (string, error) {
	var name string
	err := split.Array(f, "Data Points", func(key string, v json.RawMessage) {
		if key == "Data Source" {
			_ = json.Unmarshal(v, &name) // stays empty, which is not understood
		}
	}, func(json.RawMessage) error { return errFound })
	if errors.Is(err, errFound) {
		err = nil
	}
	return name, err
}

// fitPoints is a message with some points of one stream.
type fitPoints struct {
	Origin string            `json:"origin"`
	Points []json.RawMessage `json:"points"`
}

func (r *reader) stream(s stream, kind string) error {
	m, size := fitPoints{Origin: s.origin}, 0
	flush := func() error {
		if len(m.Points) == 0 {
			return nil
		}
		body, err := json.Marshal(m) // also takes out the spaces
		if err != nil {
			return err
		}
		m.Points, size = nil, 0
		return r.emit(ingest.Message{Kind: kindPoints, Body: body})
	}
	return r.open(s.name, kind, func(f io.Reader) error {
		err := split.Array(f, "Data Points", nil, func(v json.RawMessage) error {
			m.Points = append(m.Points, v)
			if size += len(v); size >= 2*split.Piece {
				return flush()
			}
			return nil
		})
		if err != nil && !errors.Is(err, split.ErrDamaged) {
			return err
		}
		return errors.Join(flush(), err)
	})
}
