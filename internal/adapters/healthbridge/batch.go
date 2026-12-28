package healthbridge

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The types follow schemas/health_bridge.batch.v1.schema.json of the app. A required field
// that is missing keeps its zero value, which no rule in check accepts.
type (
	batch struct {
		SchemaID      string       `json:"schema_id"`
		SchemaVersion string       `json:"schema_version"`
		GeneratedAt   utc          `json:"generated_at"`
		ExportWindow  span         `json:"export_window"`
		Sources       []source     `json:"sources"`
		HealthTypes   []healthType `json:"health_types"`
		Samples       []sample     `json:"samples"`
		Workouts      []workout    `json:"workouts"`
		Sleep         []sleep      `json:"sleep_sessions"`
		Deleted       []deleted    `json:"deleted_records"`
		Sync          struct {
			Window  span     `json:"sync_window"`
			Cursors []cursor `json:"cursors"`
		} `json:"sync"`
	}
	span struct {
		Start utc `json:"start_time"`
		End   utc `json:"end_time"`
	}
	source struct {
		Key    string           `json:"source_key"`
		Name   string           `json:"name"`
		Kind   string           `json:"kind"`
		Bundle optional[string] `json:"bundle_id"`
		Model  optional[string] `json:"device_model"`
	}
	healthType struct {
		Code        string   `json:"type_code"`
		Name        string   `json:"display_name"`
		Category    string   `json:"category"`
		Unit        string   `json:"default_unit"`
		Sensitivity string   `json:"sensitivity"`
		Aliases     []string `json:"aliases"`
	}
	sample struct {
		span
		ID       string                      `json:"client_record_id"`
		Source   string                      `json:"source_key"`
		Type     string                      `json:"type_code"`
		Value    *float64                    `json:"value"`
		Unit     string                      `json:"unit"`
		Metadata optional[map[string]string] `json:"metadata"`
	}
	workout struct {
		span
		ID       string            `json:"client_record_id"`
		Source   string            `json:"source_key"`
		Type     string            `json:"workout_type"`
		Duration *int64            `json:"duration_seconds"`
		Energy   optional[float64] `json:"energy_kcal"`
		Distance optional[float64] `json:"distance_meters"`
	}
	sleep struct {
		span
		ID     string  `json:"client_record_id"`
		Source string  `json:"source_key"`
		Stages []stage `json:"stage_intervals"`
	}
	stage struct {
		span
		Name string `json:"stage"`
	}
	deleted struct {
		Family string `json:"record_family"`
		Source string `json:"source_key"`
		ID     string `json:"client_record_id"`
		At     utc    `json:"deleted_at"`
	}
	cursor struct {
		Source string `json:"source_key"`
		Kind   string `json:"cursor_kind"`
		Value  string `json:"cursor_value"`
	}
)

// utc is a time in the only form the format allows: whole seconds and a Z.
type utc struct{ time.Time }

func (u *utc) UnmarshalJSON(b []byte) (err error) {
	const layout = `"2006-01-02T15:04:05Z"`
	if len(b) != len(layout) { // Parse alone would accept fractions
		return errors.New("not a UTC time")
	}
	if u.Time, err = time.Parse(layout, string(b)); err != nil {
		return errors.New("not a UTC time") // the original error quotes the input
	}
	return nil
}

// optional may be left out, but not be null.
type optional[T any] struct{ v *T }

func (o *optional[T]) UnmarshalJSONFrom(d *jsontext.Decoder) error {
	if d.PeekKind() == 'n' {
		return errors.New("null is not allowed")
	}
	o.v = new(T)
	return json.UnmarshalDecode(d, o.v)
}

func (o optional[T]) get() (v T) {
	if o.v != nil {
		v = *o.v
	}
	return v
}

var (
	versionPattern = regexp.MustCompile(`^1\.\d+\.\d+$`)
	sourcePattern  = regexp.MustCompile(`^(synthetic|apple_health)\.[a-z0-9_.-]+$`)
	recordPattern  = regexp.MustCompile(`^(synthetic|hk)-[a-z0-9-]+$`)
	typePattern    = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

	sourceKinds   = []string{"phone", "watch", "app", "manual"}
	sensitivities = []string{"low", "moderate", "high"}
	families      = []string{"sample", "workout", "sleep_session"}
	categories    = []string{
		"activity", "blood_respiratory", "body", "environmental", "fitness", "heart",
		"nutrition", "other", "provider_specific", "sleep", "workout",
	}
)

// decode returns only batches that follow the published rules. Its errors name a position,
// never a value.
func decode(body []byte) (*batch, error) {
	var b batch
	// Unlike version 1, this refuses doubled names, other capitals and invalid UTF-8.
	if err := json.Unmarshal(body, &b, json.RejectUnknownMembers(true)); err != nil {
		if e, ok := errors.AsType[*json.SemanticError](err); ok {
			return nil, fmt.Errorf("wrong field at byte %d", e.ByteOffset)
		}
		return nil, errors.New("not valid JSON")
	}
	if where := b.check(); where != "" {
		return nil, errors.New("invalid " + where)
	}
	return &b, nil
}

// check returns the first part that breaks a rule.
func (b *batch) check() string {
	switch {
	case b.SchemaID != batchSchema || !versionPattern.MatchString(b.SchemaVersion):
		return "schema"
	case b.GeneratedAt.IsZero():
		return "generated_at"
	case !b.ExportWindow.valid():
		return "export_window"
	case !b.Sync.Window.valid() || !b.ExportWindow.holds(b.Sync.Window):
		return "sync_window"
	case len(b.Sources) == 0 || len(b.HealthTypes) == 0 || b.Samples == nil || b.Workouts == nil ||
		b.Sleep == nil || b.Deleted == nil || b.Sync.Cursors == nil:
		return "lists"
	}
	return cmp.Or(
		first("sources", b.Sources, func(s source) bool {
			return sourcePattern.MatchString(s.Key) && s.Name != "" && slices.Contains(sourceKinds, s.Kind)
		}),
		first("health_types", b.HealthTypes, func(h healthType) bool {
			aliases := slices.Compact(slices.Sorted(slices.Values(h.Aliases)))
			return typePattern.MatchString(h.Code) && h.Name != "" && h.Unit != "" &&
				slices.Contains(categories, h.Category) && slices.Contains(sensitivities, h.Sensitivity) &&
				h.Aliases != nil && len(aliases) == len(h.Aliases) && !slices.Contains(aliases, "")
		}),
		first("samples", b.Samples, func(s sample) bool {
			return s.valid() && validRecord(s.Source, s.ID) && typePattern.MatchString(s.Type) && s.Value != nil && s.Unit != ""
		}),
		first("workouts", b.Workouts, func(w workout) bool {
			return w.valid() && validRecord(w.Source, w.ID) && w.Type != "" && w.Duration != nil &&
				*w.Duration >= 0 && *w.Duration <= w.End.Unix()-w.Start.Unix() &&
				w.Energy.get() >= 0 && w.Distance.get() >= 0
		}),
		first("sleep_sessions", b.Sleep, func(s sleep) bool {
			return s.valid() && validRecord(s.Source, s.ID) && s.Stages != nil &&
				!slices.ContainsFunc(s.Stages, func(g stage) bool {
					_, known := stages[g.Name]
					return !known || !g.valid() || !s.holds(g.span)
				})
		}),
		first("deleted_records", b.Deleted, func(d deleted) bool {
			return validRecord(d.Source, d.ID) && slices.Contains(families, d.Family) && !d.At.IsZero()
		}),
		first("cursors", b.Sync.Cursors, func(c cursor) bool {
			return sourcePattern.MatchString(c.Source) && c.Kind != "" && c.Value != ""
		}),
	)
}

// first names the first item that is not valid.
func first[T any](name string, items []T, valid func(T) bool) string {
	if i := slices.IndexFunc(items, func(v T) bool { return !valid(v) }); i >= 0 {
		return fmt.Sprintf("%s[%d]", name, i)
	}
	return ""
}

func validRecord(source, id string) bool {
	return sourcePattern.MatchString(source) && recordPattern.MatchString(id)
}

func (s span) valid() bool {
	return !s.Start.IsZero() && !s.End.IsZero() && !s.End.Before(s.Start.Time)
}

func (s span) holds(o span) bool { return !o.Start.Before(s.Start.Time) && !o.End.After(s.End.Time) }

// receipt confirms a batch. The app compares each number with its own count of distinct
// records and keeps the batch in its queue if one differs. So these are the records it
// sent, not the rows that were stored.
type receipt struct {
	Status      string `json:"status"`
	Source      string `json:"source"`
	Sources     int    `json:"source_count"`
	HealthTypes int    `json:"health_type_count"`
	Samples     int    `json:"sample_count"`
	Workouts    int    `json:"workout_count"`
	Sleep       int    `json:"sleep_session_count"`
	Deleted     int    `json:"deleted_record_count"`
	Cursors     int    `json:"sync_cursor_count"`
}

func (b *batch) receipt() receipt {
	return receipt{
		Status: "succeeded", Source: "receiver",
		Sources:     distinct(b.Sources, func(s source) [3]string { return [3]string{phone(s.Key)} }),
		HealthTypes: distinct(b.HealthTypes, func(h healthType) [3]string { return [3]string{h.Code} }),
		Samples:     distinct(b.Samples, func(s sample) [3]string { return [3]string{phone(s.Source), s.Type, s.ID} }),
		Workouts:    distinct(b.Workouts, func(w workout) [3]string { return [3]string{phone(w.Source), w.ID} }),
		Sleep:       distinct(b.Sleep, func(s sleep) [3]string { return [3]string{phone(s.Source), s.ID} }),
		Deleted:     distinct(b.Deleted, func(d deleted) [3]string { return [3]string{phone(d.Source), d.Family, d.ID} }),
		Cursors:     distinct(b.Sync.Cursors, func(c cursor) [3]string { return [3]string{phone(c.Source), c.Kind} }),
	}
}

func distinct[T any](items []T, key func(T) [3]string) int {
	seen := make(map[[3]string]bool, len(items))
	for _, v := range items {
		seen[key(v)] = true
	}
	return len(seen)
}

// phone drops the installation id. The app uses both forms for itself, and counts them as one.
func phone(key string) string {
	if strings.HasPrefix(key, "apple_health.phone.") {
		return "apple_health.phone"
	}
	return key
}
