package web

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"os"
)

// Streets come from one PMTiles file that the operator put on this server. The browser asks
// for parts of the file, so no address or log says which place somebody looks at.

const streetPath = "/map/streets"

// streets is what the start of the file says. nil if there is none.
type streets struct {
	address                  string // changes with the file
	west, south, east, north float64
}

// readStreets checks that the browser can show the file.
// See https://github.com/protomaps/PMTiles/blob/main/spec/v3/spec.md
func readStreets(r io.Reader) (*streets, error) {
	b := make([]byte, 127)
	if _, err := io.ReadFull(r, b); err != nil || string(b[:7]) != "PMTiles" || b[7] != 3 {
		return nil, errors.New("not a PMTiles file of version 3")
	}
	if b[99] != 1 {
		return nil, errors.New("the file holds pictures, not vector tiles")
	}
	if b[97] < 1 || b[97] > 2 || b[98] < 1 || b[98] > 2 {
		return nil, errors.New("the file is not compressed with gzip")
	}
	at := func(i int) float64 { return float64(int32(binary.LittleEndian.Uint32(b[i:]))) / 1e7 } //nolint:gosec // it is a signed number
	return &streets{west: at(102), south: at(106), east: at(110), north: at(114)}, nil
}

// openStreets returns the file, or nil without one. It is opened each time, so that the operator
// can add or replace it while the server runs.
func (a *app) openStreets() (*os.File, *streets, fs.FileInfo, error) {
	if a.cfg.MapFile == "" {
		return nil, nil, nil, nil
	}
	f, err := os.Open(a.cfg.MapFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil, nil
	}
	if err != nil {
		return nil, nil, nil, err
	}
	s, err := readStreets(f)
	info, statErr := f.Stat()
	if err = errors.Join(err, statErr); err != nil {
		_ = f.Close()
		return nil, nil, nil, err
	}
	s.address = fmt.Sprintf("%s?v=%x-%x", streetPath, info.ModTime().Unix(), info.Size())
	return f, s, info, nil
}

// streets returns nil if there is no usable file. The maps then look as if none was set.
func (a *app) streets() *streets {
	f, s, _, err := a.openStreets()
	if err != nil {
		slog.Warn("the map file cannot be used", "error", err)
		return nil
	}
	if f != nil {
		_ = f.Close()
	}
	return s
}

func (a *app) streetFile(w http.ResponseWriter, r *http.Request, _ visitor) error {
	f, _, info, err := a.openStreets()
	if err != nil {
		return err
	}
	if f == nil {
		http.NotFound(w, r)
		return nil
	}
	defer func() { _ = f.Close() }()
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("ETag", fmt.Sprintf(`"%x-%x"`, info.ModTime().Unix(), info.Size()))
	// Only in the browser of this person, and not for long: what it keeps shows where they looked.
	h.Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "", info.ModTime(), f)
	return nil
}

// streetView is what a page needs to put its routes on streets.
type streetView struct {
	ground
	File, Unit  string
	Lat, Lon    float64
	East, North float64 // degrees for one step of the lines
	Lines       []trackLine
}

// under returns nil if the file does not reach the middle of the ground. scale is the steps for
// one meter.
func (s *streets) under(g ground, scale float64, show region) *streetView {
	if s == nil || g.lon < s.west || g.lon > s.east || g.lat < s.south || g.lat > s.north {
		return nil
	}
	const degree = 111320.0
	v := &streetView{ground: ground{lat: g.lat, lon: g.lon, narrow: g.narrow, scale: scale}, File: s.address, Unit: "metric",
		Lat: g.lat, Lon: g.lon, East: 1 / (degree * scale * math.Max(g.narrow, 0.01)), North: 1 / (degree * scale)}
	if show.US {
		v.Unit = "imperial"
	}
	return v
}
