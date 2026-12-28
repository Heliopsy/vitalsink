package healthbridge

import (
	"cmp"
	"encoding/json/v2"
	"slices"
	"time"

	"github.com/thereisnotime/vitalsink/internal/ingest"
)

const (
	batchSchema = "health_bridge.batch.v1"
	provider    = "apple_health"
)

// Parser reads the batches of the app.
var Parser = ingest.Parser{Version: "1", Parse: parse}

// dailyTotals is a source of its own. HealthKit has removed the overlap of iPhone and Watch
// from these totals, and next to the single readings they would count twice.
var dailyTotals = ingest.Source{Provider: provider, Device: "all devices", App: "daily totals"}

// metrics lists the types that mean the same as a metric of the catalogue. The others are
// counted as unknown, see docs/iphone.md.
var metrics = map[string]string{
	"active_energy":               "active_energy", // older name of energy
	"basal_energy":                "resting_energy",
	"blood_glucose":               "blood_glucose",
	"blood_pressure_diastolic":    "blood_pressure_diastolic",
	"blood_pressure_systolic":     "blood_pressure_systolic",
	"body_fat_percentage":         "body_fat",
	"body_mass":                   "weight", // older name of weight
	"body_temperature":            "body_temperature",
	"distance_walking_running":    "distance",
	"energy":                      "active_energy",
	"flights_climbed":             "floors",
	"heart_rate":                  "heart_rate",
	"heart_rate_variability_sdnn": "hrv_sdnn",
	"height":                      "height",
	"hydration":                   "hydration",
	"lean_body_mass":              "lean_mass",
	"oxygen_saturation":           "oxygen_saturation",
	"respiratory_rate":            "respiratory_rate",
	"resting_heart_rate":          "resting_heart_rate",
	"steps":                       "steps",
	"vo2_max":                     "vo2_max",
	"weight":                      "weight",
}

func parse(m ingest.Message) (ingest.Batch, error) {
	b, err := decode(m.Body)
	if err != nil {
		return ingest.Batch{}, err
	}
	// The app gives records no version, but it notes when it read them. A phone whose clock
	// is ahead must not block its own later corrections.
	version := b.GeneratedAt.Time
	if version.After(m.ReceivedAt) {
		version = m.ReceivedAt
	}
	sources := map[string]ingest.Source{}
	for _, s := range b.Sources {
		sources[phone(s.Key)] = ingest.Source{Provider: provider, Device: s.Model.get(), App: s.Bundle.get()}
	}
	// record leaves out the installation id, so a new installation or phone continues the
	// same source.
	record := func(key, id string) ingest.Record {
		src, ok := sources[phone(key)]
		if !ok {
			src.Provider = provider
		}
		return ingest.Record{Source: src, ID: id, Version: version}
	}

	out := ingest.Batch{Unknown: map[string]int{}}
	for _, s := range b.Samples {
		metric, ok := metrics[s.Type]
		if !ok {
			out.Unknown[s.Type]++
			continue
		}
		r := ingest.Reading{
			Record: record(s.Source, s.ID), Metric: metric, Unit: unit(metric, s.Unit), Value: *s.Value,
			Start: s.Start.Time, End: s.End.Time,
		}
		meta := s.Metadata.get()
		switch {
		case isDailyTotal(meta):
			r.Source, r.OffsetMinutes = dailyTotals, offset(meta["calendar_day"], r.Start)
		case meta["healthkit_source_bundle_id"] != "":
			r.Source.Device = cmp.Or(meta["healthkit_device_model"], meta["healthkit_device_name"])
			r.Source.App = meta["healthkit_source_bundle_id"]
		}
		out.Readings = append(out.Readings, r)
	}
	for _, w := range b.Workouts {
		totals := map[string]float64{"duration_s": float64(*w.Duration)} // without pauses
		if w.Energy.v != nil {
			totals["energy_kcal"] = *w.Energy.v
		}
		if w.Distance.v != nil {
			totals["distance_m"] = *w.Distance.v
		}
		details, err := json.Marshal(map[string]any{"totals": totals}, json.Deterministic(true))
		if err != nil {
			return ingest.Batch{}, err
		}
		out.Sessions = append(out.Sessions, ingest.Session{
			Record: record(w.Source, w.ID), Kind: ingest.Workout, Activity: w.Type,
			Start: w.Start.Time, End: w.End.Time, Details: details,
		})
	}
	for _, s := range b.Sleep {
		out.Sessions = append(out.Sessions, ingest.Session{
			Record: record(s.Source, s.ID), Kind: ingest.Sleep,
			Start: s.Start.Time, End: s.End.Time, Stages: timeline(s.Stages),
		})
	}
	for _, d := range b.Deleted {
		out.Deletions = append(out.Deletions, ingest.Deletion{Provider: provider, RecordID: d.ID})
	}
	// After a new installation the app sends all nights again under new ids and cannot name
	// the old ones. It marks such a batch. Without any night the mark means nothing.
	for _, c := range b.Sync.Cursors {
		if c.Kind == "anchored_sleep_baseline_reset" && len(b.Sleep) > 0 {
			r := record(c.Source, "")
			out.Snapshots = append(out.Snapshots, ingest.Snapshot{
				Source: r.Source, Kind: ingest.Sleep, Version: version,
				Start: b.Sync.Window.Start.Time, End: b.Sync.Window.End.Time,
			})
		}
	}
	return out, nil
}

// unit translates the app's spelling. What is left over is counted as unknown by ingest.
func unit(metric, u string) string {
	switch {
	case metric == "respiratory_rate" && (u == "brpm" || u == "count/min"):
		return "breaths/min"
	case u == "count/min":
		return "bpm"
	case u == "°C":
		return "degC"
	}
	return u
}

// isDailyTotal uses the same three marks as the app's own receiver.
func isDailyTotal(meta map[string]string) bool {
	return meta["aggregation"] == "daily_sum" || meta["sample_kind"] == "daily_aggregate" ||
		meta["healthkit_query"] == "HKStatisticsCollectionQuery"
}

// offset derives local time minus UTC from a day total, which starts at local midnight of
// calendar_day. In the few places where clocks change at midnight it can be an hour off,
// but stays on the same day.
func offset(day string, start time.Time) *int {
	midnight, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return nil
	}
	minutes := int(midnight.Sub(start).Minutes())
	if minutes < -18*60 || minutes > 18*60 {
		return nil
	}
	return &minutes
}

// stages maps the app's names. The number decides which one counts where several overlap,
// because iPhone, Watch and other apps can describe the same night. Awake is highest, as in
// the summaries, and lying in bed says least.
var stages = map[string]struct {
	name string
	rank int
}{
	"awake": {ingest.Awake, 5}, "deep": {ingest.Deep, 4}, "rem": {ingest.REM, 3},
	"core": {ingest.Light, 2}, "in_bed": {ingest.InBed, 1},
}

// timeline turns overlapping intervals into stages that follow each other. A session holds
// one stage per start time, so otherwise some would be lost.
func timeline(intervals []stage) []ingest.Stage {
	var cuts []time.Time
	for _, g := range intervals {
		cuts = append(cuts, g.Start.Time, g.End.Time)
	}
	slices.SortFunc(cuts, time.Time.Compare)
	cuts = slices.CompactFunc(cuts, time.Time.Equal)
	intervals = slices.SortedFunc(slices.Values(intervals), func(a, b stage) int { return a.Start.Compare(b.Start.Time) })

	var out []ingest.Stage
	var open []stage
	for i := 0; i+1 < len(cuts); i++ {
		from, to := cuts[i], cuts[i+1]
		for len(intervals) > 0 && !intervals[0].Start.After(from) {
			open, intervals = append(open, intervals[0]), intervals[1:]
		}
		open = slices.DeleteFunc(open, func(g stage) bool { return !g.End.After(from) })
		if len(open) == 0 {
			continue // a gap stays a gap
		}
		top := slices.MaxFunc(open, func(a, b stage) int { return stages[a.Name].rank - stages[b.Name].rank })
		name := stages[top.Name].name
		if n := len(out); n > 0 && out[n-1].Name == name && out[n-1].End.Equal(from) {
			out[n-1].End = to
			continue
		}
		out = append(out, ingest.Stage{Name: name, Start: from, End: to})
	}
	return out
}
