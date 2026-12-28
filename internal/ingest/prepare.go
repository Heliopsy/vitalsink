package ingest

import (
	"bytes"
	"encoding/json"
	"maps"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type metric struct {
	id   int16
	unit string
}

type recordKey struct {
	source Source
	id     string
}

type readingRow struct {
	record     recordKey
	version    time.Time
	metric     int16
	start, end time.Time
	value      float64
	offset     *int16
}

type sessionRow struct {
	Session
	offset *int16
}

// prepared holds only valid items in the catalogue's units, each once, and only
// the newest version of each record.
type prepared struct {
	readings  []readingRow
	sessions  []sessionRow
	deletions []Deletion
	snapshots []Snapshot
	versions  map[recordKey]time.Time
	result    Result
}

var stageNames = map[string]bool{
	Awake: true, AwakeInBed: true, OutOfBed: true, InBed: true, UnknownStage: true,
	Sleeping: true, Light: true, Deep: true, REM: true,
}

func prepare(b Batch, metrics map[string]metric, now time.Time) prepared {
	p := prepared{versions: map[recordKey]time.Time{}, result: Result{Unknown: map[string]int{}}}
	for name, n := range b.Unknown {
		p.unknown(name, n)
	}
	reject := func(id, reason string) {
		p.result.Rejected = append(p.result.Rejected, Rejection{id, reason})
	}

	readings := make([]readingRow, 0, len(b.Readings))
	for _, r := range b.Readings {
		m, ok := metrics[r.Metric]
		if !ok {
			p.unknown(r.Metric, 1)
			continue
		}
		value, ok := convert(r.Metric, r.Value, r.Unit, m.unit)
		if !ok {
			p.unknown(r.Metric+" ["+r.Unit+"]", 1)
			continue
		}
		r.Version, r.Start, r.End = micro(r.Version), micro(r.Start), micro(r.End)
		reason := checkItem(r.Record, r.Start, r.End, r.OffsetMinutes, now)
		// No metric comes near the limit. It keeps sums from overflowing.
		if reason == "" && !(math.Abs(value) <= 1e9) { // also true for NaN
			reason = "impossible value"
		}
		if reason != "" {
			reject(r.ID, reason)
			continue
		}
		readings = append(readings, readingRow{p.see(r.Record), r.Version, m.id, r.Start, r.End, value, small(r.OffsetMinutes)})
	}

	sessions := make([]sessionRow, 0, len(b.Sessions))
	for _, s := range b.Sessions {
		if s.Kind != Sleep && s.Kind != Workout {
			p.unknown("session "+s.Kind, 1)
			continue
		}
		s.Version, s.Start, s.End = micro(s.Version), micro(s.Start), micro(s.End)
		reason := checkItem(s.Record, s.Start, s.End, s.OffsetMinutes, now)
		if reason == "" && (!validText(s.Activity) || !validDetails(s.Details)) {
			reason = "invalid text"
		}
		if reason != "" {
			reject(s.ID, reason)
			continue
		}
		stages := make([]Stage, 0, len(s.Stages))
		for _, st := range s.Stages {
			st.Start, st.End = micro(st.Start), micro(st.End)
			switch {
			case !stageNames[st.Name]:
				reject(s.ID, "unknown sleep stage")
			case !validPeriod(st.Start, st.End, now):
				reject(s.ID, "impossible time")
			default:
				stages = append(stages, st)
			}
		}
		s.Stages = stages
		p.see(s.Record)
		sessions = append(sessions, sessionRow{s, small(s.OffsetMinutes)})
	}

	for _, d := range b.Deletions {
		if d.Provider == "" || d.RecordID == "" || !validText(d.Provider) || !validText(d.RecordID) {
			reject(d.RecordID, "invalid record")
			continue
		}
		p.deletions = append(p.deletions, d)
	}

	for _, s := range b.Snapshots {
		s.Start, s.End, s.Version = micro(s.Start), micro(s.End), micro(s.Version)
		p.snapshots = append(p.snapshots, s)
	}

	p.addReadings(readings)
	p.addSessions(sessions)
	p.result.Found = len(p.readings) + len(p.sessions)
	return p
}

// see remembers the newest version of each record in the batch.
func (p *prepared) see(r Record) recordKey {
	k := recordKey{r.Source, r.ID}
	if v, ok := p.versions[k]; !ok || r.Version.After(v) {
		p.versions[k] = r.Version
	}
	return k
}

// addReadings keeps the last of several values for the same key, as if they had come one by one.
func (p *prepared) addReadings(rows []readingRow) {
	type key struct {
		record recordKey
		metric int16
		start  int64
	}
	seen := make(map[key]int, len(rows))
	for _, r := range rows {
		if r.version.Before(p.versions[r.record]) {
			continue
		}
		k := key{r.record, r.metric, r.start.UnixMicro()}
		if i, ok := seen[k]; ok {
			p.readings[i] = r
			continue
		}
		seen[k] = len(p.readings)
		p.readings = append(p.readings, r)
	}
}

// addSessions joins the parts of a split record, like the upsert does across messages.
func (p *prepared) addSessions(rows []sessionRow) {
	seen := map[recordKey]int{}
	for _, s := range rows {
		k := recordKey{s.Source, s.ID}
		if s.Version.Before(p.versions[k]) {
			continue
		}
		i, ok := seen[k]
		if !ok {
			seen[k] = len(p.sessions)
			p.sessions = append(p.sessions, s)
			continue
		}
		old := p.sessions[i]
		if old.Start.Before(s.Start) {
			s.Start = old.Start
		}
		if old.End.After(s.End) {
			s.End = old.End
		}
		if s.Activity == "" {
			s.Activity = old.Activity
		}
		if s.offset == nil {
			s.offset = old.offset
		}
		s.Details = joinDetails(old.Details, s.Details)
		s.Stages = append(old.Stages, s.Stages...)
		p.sessions[i] = s
	}
	for i := range p.sessions {
		p.sessions[i].Stages = lastPerStart(p.sessions[i].Stages)
	}
}

// joinDetails adds what only the older part has.
func joinDetails(old, details json.RawMessage) json.RawMessage {
	if details == nil {
		return old
	}
	var a, b map[string]json.RawMessage
	if json.Unmarshal(old, &a) != nil || json.Unmarshal(details, &b) != nil || a == nil || b == nil {
		return details
	}
	maps.Copy(a, b)
	joined, err := json.Marshal(a)
	if err != nil {
		return details
	}
	return joined
}

func lastPerStart(stages []Stage) []Stage {
	seen := map[int64]int{}
	out := stages[:0:0]
	for _, st := range stages {
		if i, ok := seen[st.Start.UnixMicro()]; ok {
			out[i] = st
			continue
		}
		seen[st.Start.UnixMicro()] = len(out)
		out = append(out, st)
	}
	return out
}

// unknown counts a type. Its name comes from outside and ends up on the operator's terminal.
func (p *prepared) unknown(name string, n int) {
	name = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || r == utf8.RuneError {
			return '?'
		}
		return r
	}, name)
	if r := []rune(name); len(r) > 100 {
		name = string(r[:100])
	}
	p.result.Unknown[name] += n
}

// checkItem returns why an item cannot be stored, or nothing.
func checkItem(r Record, start, end time.Time, offset *int, now time.Time) string {
	switch {
	case r.ID == "" || r.Source.Provider == "" || !validText(r.ID) ||
		!validText(r.Source.Provider) || !validText(r.Source.Device) || !validText(r.Source.App):
		return "invalid record"
	case !inRange(r.Version, now), !validPeriod(start, end, now):
		return "impossible time"
	case offset != nil && (*offset < -1080 || *offset > 1080):
		return "impossible offset"
	}
	return ""
}

func validPeriod(start, end, now time.Time) bool {
	return inRange(start, now) && inRange(end, now) && !end.Before(start)
}

// inRange accepts what ensure_month does. Two months can be as short as 59 days, and the
// clock of the database may differ a little.
func inRange(t, now time.Time) bool {
	return t.Unix() >= 0 && t.Before(now.AddDate(0, 0, 58))
}

// validText refuses what PostgreSQL cannot store or index.
func validText(s string) bool {
	return len(s) <= 500 && utf8.ValidString(s) && !strings.Contains(s, "\x00")
}

func validDetails(d json.RawMessage) bool {
	return d == nil || json.Valid(d) && utf8.Valid(d) && !bytes.Contains(d, []byte(`\u0000`))
}

// micro cuts to the precision of PostgreSQL, so that equal times stay equal.
func micro(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

func small(minutes *int) *int16 {
	if minutes == nil {
		return nil
	}
	return new(int16(*minutes)) //nolint:gosec // checkItem limits it
}
