package readapi

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// Session is one sleep or workout. Shown is false when the web app leaves it out, because
// a preferred session of another source covers the same time.
type Session struct {
	ID            string             `json:"id"`
	Kind          string             `json:"kind"`
	Activity      string             `json:"activity,omitempty"`
	Start         string             `json:"start"`
	End           string             `json:"end"`
	OffsetMinutes *int16             `json:"offset_minutes"`
	Day           string             `json:"day"`
	Shown         bool               `json:"shown"`
	Source        Source             `json:"source"`
	Totals        map[string]float64 `json:"totals"`
	StageMinutes  map[string]float64 `json:"stage_minutes,omitempty"`
	Stages        []Stage            `json:"stages,omitempty"`
	Curve         json.RawMessage    `json:"curve,omitempty"`

	start, end time.Time
	day        time.Time
	hasCurve   bool
}

// Stage is one part of a night.
type Stage struct {
	Stage string `json:"stage"`
	Start string `json:"start"`
	End   string `json:"end"`
}

// The metric whose shown source is preferred for each kind, as in the web app.
var preferredBy = map[string]string{"sleep": "sleep_duration", "workout": "workout_duration"}

func (a *api) sessions(r request) (any, error) {
	curve := false
	switch r.query.Get("include") {
	case "":
	case "curve":
		curve = true
	default:
		return nil, badRequest("include can only be curve")
	}
	most := maxSessionDays
	if curve {
		most = maxCurveDays
	}
	from, to, err := r.period(most)
	if err != nil {
		return nil, err
	}
	kinds := []string{"sleep", "workout"}
	switch k := r.query.Get("kind"); k {
	case "":
	case "sleep", "workout":
		kinds = []string{k}
	default:
		return nil, badRequest("kind must be sleep or workout")
	}
	// A night belongs to the day it ends, a workout to the day it starts.
	const local = `local_day(CASE s.kind WHEN 'sleep' THEN s.end_at ELSE s.start_at END, s.offset_minutes, t.time_zone)`
	rows, _ := r.tx.Query(r.ctx, `SELECT s.id, s.kind, coalesce(s.activity, ''), s.start_at, s.end_at, s.offset_minutes, `+local+`,
			o.id, o.provider, o.device, o.app, coalesce(s.details->'totals', '{}'), coalesce(jsonb_typeof(s.details->'curve') = 'array', false),
			CASE WHEN $4 THEN s.details->'curve' END, g.names, g.minutes
		FROM session s JOIN tenant t ON t.id = s.tenant_id JOIN source o ON o.tenant_id = s.tenant_id AND o.id = s.source_id
		CROSS JOIN LATERAL (SELECT array_agg(stage ORDER BY stage) AS names, array_agg(m ORDER BY stage) AS minutes FROM (
			SELECT stage, sum(extract(epoch FROM end_at - start_at))::float8 / 60 AS m FROM session_stage g
			WHERE g.tenant_id = s.tenant_id AND g.session_id = s.id AND g.deleted_at IS NULL GROUP BY stage) x) g
		WHERE s.kind = ANY($3) AND s.deleted_at IS NULL
			AND s.end_at >= ($1::date - 1)::timestamp AT TIME ZONE 'UTC' AND s.start_at < ($2::date + 2)::timestamp AT TIME ZONE 'UTC'
			AND `+local+` BETWEEN $1 AND $2
		ORDER BY s.start_at, s.id`, from, to, kinds, curve)
	var all []Session
	var s Session
	var id int64
	var totals, points []byte
	var names []string
	var minutes []float64
	_, err = pgx.ForEachRow(rows, []any{&id, &s.Kind, &s.Activity, &s.start, &s.end, &s.OffsetMinutes, &s.day,
		&s.Source.ID, &s.Source.Provider, &s.Source.Device, &s.Source.App, &totals, &s.hasCurve, &points, &names, &minutes}, func() error {
		n := s
		n.ID = strconv.FormatInt(id, 10)
		n.Start, n.End, n.Day = utc(s.start), utc(s.end), day(s.day)
		if s.OffsetMinutes != nil {
			v := *s.OffsetMinutes
			n.OffsetMinutes = &v
		}
		n.Totals = numbers(totals)
		if s.Kind == "sleep" {
			n.StageMinutes = map[string]float64{}
			for i, name := range names {
				n.StageMinutes[name] = minutes[i]
			}
		}
		if curve && s.Kind == "workout" && n.hasCurve {
			n.Curve = append(json.RawMessage(nil), points...)
		}
		all = append(all, n)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if curve {
		if err := a.addStages(r, all); err != nil {
			return nil, err
		}
	}
	if err := a.markShown(r, all, from, to); err != nil {
		return nil, err
	}
	if all == nil {
		all = []Session{}
	}
	return struct {
		Sessions []Session `json:"sessions"`
	}{all}, nil
}

// numbers keeps the totals that are numbers. A source could send anything.
func numbers(body []byte) map[string]float64 {
	var all map[string]any
	out := map[string]float64{}
	if json.Unmarshal(body, &all) != nil {
		return out
	}
	for k, v := range all {
		if f, ok := v.(float64); ok {
			out[k] = f
		}
	}
	return out
}

func (a *api) addStages(r request, all []Session) error {
	var ids []int64
	at := map[int64]int{}
	for i, s := range all {
		if s.Kind == "sleep" {
			id, _ := strconv.ParseInt(s.ID, 10, 64)
			ids, at[id] = append(ids, id), i
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, _ := r.tx.Query(r.ctx, `SELECT session_id, stage, start_at, end_at FROM session_stage
		WHERE session_id = ANY($1) AND deleted_at IS NULL ORDER BY session_id, start_at`, ids)
	var id int64
	var g Stage
	var from, to time.Time
	_, err := pgx.ForEachRow(rows, []any{&id, &g.Stage, &from, &to}, func() error {
		g.Start, g.End = utc(from), utc(to)
		all[at[id]].Stages = append(all[at[id]].Stages, g)
		return nil
	})
	return err
}

// markShown follows the web app: of sessions that share more than half of the shorter one,
// only the first is shown, preferring a heart rate curve, then the source shown for the day,
// then the longer one.
func (a *api) markShown(r request, all []Session, from, to time.Time) error {
	shown := map[string]int64{} // kind and day to source
	rows, _ := r.tx.Query(r.ctx, `SELECT metric, day, source_id FROM combined_day
		WHERE metric = ANY($1) AND day BETWEEN $2::date - 1 AND $3::date + 1`, []string{preferredBy["sleep"], preferredBy["workout"]}, from, to)
	var metric string
	var d time.Time
	var source int64
	if _, err := pgx.ForEachRow(rows, []any{&metric, &d, &source}, func() error {
		shown[metric+day(d)] = source
		return nil
	}); err != nil {
		return err
	}
	rank := func(b bool) int {
		if b {
			return 0
		}
		return 1
	}
	order := make([]int, len(all))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int {
		x, y := all[i], all[j]
		return cmp.Or(rank(x.hasCurve)-rank(y.hasCurve),
			rank(shown[preferredBy[x.Kind]+x.Day] == x.Source.ID)-rank(shown[preferredBy[y.Kind]+y.Day] == y.Source.ID),
			cmp.Compare(y.end.Sub(y.start), x.end.Sub(x.start)), cmp.Compare(x.ID, y.ID))
	})
	var kept []int
	for _, i := range order {
		s := all[i]
		same := func(j int) bool {
			o := all[j]
			if o.Kind != s.Kind {
				return false
			}
			shorter := min(s.end.Sub(s.start), o.end.Sub(o.start))
			overlap := earlier(s.end, o.end).Sub(later(s.start, o.start))
			return overlap > shorter/2
		}
		if !slices.ContainsFunc(kept, same) {
			all[i].Shown = true
			kept = append(kept, i)
		}
	}
	return nil
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
