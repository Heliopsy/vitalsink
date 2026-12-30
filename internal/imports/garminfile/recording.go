package garminfile

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/muktihari/fit/decoder"
	"github.com/muktihari/fit/profile/basetype"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"
	"github.com/muktihari/fit/profile/untyped/fieldnum"
	"github.com/muktihari/fit/profile/untyped/mesgnum"
	"github.com/muktihari/fit/proto"

	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Types of recordings. The profile of Garmin has the first two. The last one is not in it.
const (
	monitoringA = typedef.FileMonitoringA
	monitoringB = typedef.FileMonitoringB
	hrvStatus   = typedef.File(68)
	nightly     = typedef.File(49)
)

// typeName says what is in a recording that is only kept.
func typeName(t typedef.File) string {
	switch t {
	case typedef.FileActivity:
		return "recordings of workouts, which the live connection shows"
	case typedef.FileWeight:
		return "recordings of the scale"
	case nightly:
		return "recordings of the night"
	case typedef.FileInvalid:
		return "recordings that cannot be read"
	}
	return fmt.Sprintf("recordings of type %d, which Garmin does not describe", byte(t))
}

func fileType(body []byte) (t typedef.File) {
	defer func() {
		if recover() != nil {
			t = typedef.FileInvalid
		}
	}()
	id, err := decoder.New(bytes.NewReader(body)).PeekFileId()
	if err != nil {
		return typedef.FileInvalid
	}
	return id.Type
}

// recording reads what the watch has measured over a day or a night. All times are in UTC.
func (p *parser) recording(body []byte) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("not readable")
		}
	}()
	sum := sha256.Sum256(body)
	// A recording is never changed, and nothing in it names it.
	id := "fit:" + hex.EncodeToString(sum[:12])
	var last uint32 // the last full time, in seconds as the watch counts
	var offset *int // local time minus UTC, once the watch has said it
	read := false
	for d := decoder.New(bytes.NewReader(body)); d.Next(); {
		fit, err := d.Decode()
		if err != nil {
			return errors.New("not readable")
		}
		read = true
		for i := range fit.Messages {
			m := &fit.Messages[i]
			if t := m.FieldValueByNum(proto.FieldNumTimestamp).Uint32(); t != basetype.Uint32Invalid {
				last = t
			}
			switch m.Num {
			case mesgnum.MonitoringInfo:
				offset = zone(mesgdef.NewMonitoringInfo(m))
			case mesgnum.Monitoring:
				// Most have only the lower half of the time.
				if low := m.FieldValueByNum(fieldnum.MonitoringTimestamp16).Uint16(); low != basetype.Uint16Invalid {
					last += uint32(low - uint16(last)) //nolint:gosec // the overflow is how Garmin describes it
				}
				if v := m.FieldValueByNum(fieldnum.MonitoringHeartRate).Uint8(); v != basetype.Uint8Invalid && v > 0 {
					p.measured(id, "heart_rate", "bpm", float64(v), fitTime(last), offset)
				}
			case mesgnum.StressLevel:
				// Negative means not measured, for example in motion.
				if s := mesgdef.NewStressLevel(m); s.StressLevelValue >= 0 && s.StressLevelValue <= 100 {
					p.measured(id, "stress", "points", float64(s.StressLevelValue), s.StressLevelTime, offset)
				}
				if v, ok := bodyBattery(m); ok {
					p.measured(id, "body_battery", "points", v, mesgdef.NewStressLevel(m).StressLevelTime, offset)
				}
			case mesgnum.RespirationRate:
				r := mesgdef.NewRespirationRate(m)
				if v := r.RespirationRateScaled(); v > 0 && r.RespirationRate != basetype.Sint16Invalid {
					p.measured(id, "respiratory_rate", "breaths/min", v, r.Timestamp, offset)
				}
			case mesgnum.Spo2Data:
				if s := mesgdef.NewSpo2Data(m); s.ReadingSpo2 > 0 && s.ReadingSpo2 <= 100 {
					p.measured(id, "oxygen_saturation", "%", float64(s.ReadingSpo2), s.Timestamp, offset)
				}
			case mesgnum.HrvValue:
				h := mesgdef.NewHrvValue(m)
				if v := h.ValueScaled(); v > 0 && !math.IsNaN(v) {
					p.measured(id, "hrv_rmssd", "ms", math.Round(v), h.Timestamp, offset)
				}
			}
		}
	}
	if !read {
		return errors.New("not readable")
	}
	return nil
}

func (p *parser) measured(id, metric, unit string, v float64, at time.Time, offset *int) {
	if at.Year() < 2000 { // since the watch was started, without a clock
		p.Unknown["recordings (time not clear)"]++
		return
	}
	p.Readings = append(p.Readings, ingest.Reading{Record: ingest.Record{Source: source, ID: id, Version: recorded},
		Metric: metric, Unit: unit, Value: v, Start: at, End: at, OffsetMinutes: offset})
}

// recorded is the version of every recording, because there is never a second one.
var recorded = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// The clock of the watch starts at the end of 1989.
var watchStart = time.Date(1989, 12, 31, 0, 0, 0, 0, time.UTC)

func fitTime(s uint32) time.Time { return watchStart.Add(time.Duration(s) * time.Second) }

func zone(m *mesgdef.MonitoringInfo) *int {
	if m.Timestamp.IsZero() || m.LocalTimestamp.IsZero() {
		return nil
	}
	return offsetOf(fieldTime(m.LocalTimestamp), m.Timestamp)
}

// fieldTime takes away the zone that the library has given to a local time.
func fieldTime(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
}

// offsetOf returns nothing for what cannot be a time zone.
func offsetOf(local, utc time.Time) *int {
	d := local.Sub(utc)
	if d%(15*time.Minute) != 0 || d < -12*time.Hour || d > 14*time.Hour {
		return nil
	}
	return new(int(d / time.Minute))
}
