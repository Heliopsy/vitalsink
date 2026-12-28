package garmin

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"math"
	"path"
	"strings"
	"time"

	"github.com/muktihari/fit/decoder"
	"github.com/muktihari/fit/profile/basetype"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"
	"github.com/muktihari/fit/profile/untyped/mesgnum"
)

// A day of recording every second has about 5 MB. More could be an attempt to fill the memory.
const maxFile = 64 << 20

// point is one entry of the workout curve. Missing values are left out.
type point struct {
	T       int      `json:"t"` // seconds since the start of the session
	HR      *float64 `json:"hr,omitempty"`
	Speed   *float64 `json:"speed,omitempty"`
	Power   *float64 `json:"power,omitempty"`
	Cadence *float64 `json:"cadence,omitempty"`
	Lat     *float64 `json:"lat,omitempty"`
	Lon     *float64 `json:"lon,omitempty"`
	Alt     *float64 `json:"alt,omitempty"`
}

// curve reads the records of a FIT file, or of all FIT files in a ZIP archive. Its errors
// are shown to the operator and never quote the file.
func curve(file []byte, start time.Time) (points []point, err error) {
	defer func() {
		// A broken file must not cost the summary of the activity.
		if recover() != nil {
			points, err = nil, errors.New("not readable")
		}
	}()
	if !bytes.HasPrefix(file, []byte("PK")) {
		return records(file, start)
	}
	archive, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		return nil, errors.New("not readable")
	}
	found := false
	for _, f := range archive.File {
		if !strings.EqualFold(path.Ext(f.Name), ".fit") {
			continue
		}
		found = true
		r, err := f.Open()
		if err != nil {
			return nil, errors.New("not readable")
		}
		b, err := io.ReadAll(io.LimitReader(r, maxFile+1))
		_ = r.Close()
		if err != nil {
			return nil, errors.New("not readable")
		}
		if len(b) > maxFile {
			return nil, errors.New("too large")
		}
		more, err := records(b, start)
		if err != nil {
			return nil, err
		}
		points = append(points, more...)
	}
	if !found {
		return nil, errors.New("no FIT file") // imported from another service as TCX or GPX
	}
	return points, nil
}

func records(file []byte, start time.Time) ([]point, error) {
	var points []point
	steps := false
	read := false
	for d := decoder.New(bytes.NewReader(file)); d.Next(); {
		fit, err := d.Decode()
		if err != nil {
			return nil, errors.New("not readable")
		}
		read = true
		for i := range fit.Messages {
			switch m := &fit.Messages[i]; m.Num {
			case mesgnum.Session:
				switch mesgdef.NewSession(m).Sport {
				case typedef.SportRunning, typedef.SportWalking, typedef.SportHiking:
					steps = true
				}
			case mesgnum.Record:
				if p, ok := newPoint(mesgdef.NewRecord(m), start); ok {
					points = append(points, p)
				}
			}
		}
	}
	if !read {
		return nil, errors.New("not readable")
	}
	if steps {
		// The file counts one foot. Everyone else, Garmin Connect included, counts steps.
		for i := range points {
			if c := points[i].Cadence; c != nil {
				*c *= 2
			}
		}
	}
	return points, nil
}

func newPoint(r *mesgdef.Record, start time.Time) (point, bool) {
	p := point{T: int(math.Round(r.Timestamp.Sub(start).Seconds()))}
	if r.Timestamp.IsZero() || p.T < 0 {
		return p, false
	}
	if r.HeartRate != basetype.Uint8Invalid && r.HeartRate > 0 {
		p.HR = new(float64(r.HeartRate))
	}
	if r.Power != basetype.Uint16Invalid {
		p.Power = new(float64(r.Power))
	}
	if r.Cadence != basetype.Uint8Invalid {
		c := float64(r.Cadence)
		if f := r.FractionalCadenceScaled(); !math.IsNaN(f) {
			c += f
		}
		p.Cadence = rounded(c, 1e2)
	}
	if p.Speed = rounded(r.EnhancedSpeedScaled(), 1e3); p.Speed == nil {
		p.Speed = rounded(r.SpeedScaled(), 1e3)
	}
	if p.Alt = rounded(r.EnhancedAltitudeScaled(), 1e1); p.Alt == nil {
		p.Alt = rounded(r.AltitudeScaled(), 1e1)
	}
	// Half a position is none.
	if lat, lon := rounded(r.PositionLatDegrees(), 1e6), rounded(r.PositionLongDegrees(), 1e6); lat != nil && lon != nil {
		p.Lat, p.Lon = lat, lon
	}
	return p, p != point{T: p.T}
}

// rounded returns nothing for the library's mark for a missing value, which is not a number.
func rounded(v, steps float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return new(math.Round(v*steps) / steps)
}
