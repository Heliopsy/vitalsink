package healthbridge

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/thereisnotime/vitalsink/internal/ingest"
)

type object = map[string]any

const made = "2026-06-03T06:00:00Z" // when the batches below were made

// message builds a valid batch as the app does, with everything read from one iPhone.
func message(change ...func(object)) []byte {
	window := object{"start_time": "2026-06-01T00:00:00Z", "end_time": made}
	b := object{
		"schema_id": batchSchema, "schema_version": "1.0.0", "generated_at": made, "export_window": window,
		"sources": []any{object{
			"source_key": "apple_health.phone", "name": "Apple Health on iPhone", "kind": "phone",
			"bundle_id": "com.example.bridge", "device_model": "iPhone",
		}},
		"health_types": []any{object{
			"type_code": "steps", "display_name": "Steps", "category": "activity", "default_unit": "count",
			"sensitivity": "low", "aliases": []any{"HKQuantityTypeIdentifierStepCount"},
		}},
		"samples": []any{}, "workouts": []any{}, "sleep_sessions": []any{}, "deleted_records": []any{},
		"sync": object{"sync_window": window, "cursors": []any{}},
	}
	for _, c := range change {
		c(b)
	}
	body, err := json.Marshal(b)
	if err != nil {
		panic(err)
	}
	return body
}

func set(key string, value any) func(object) { return func(b object) { b[key] = value } }

func reading(id, kind, start, end string, value float64, unit string, meta object) object {
	return object{
		"client_record_id": id, "source_key": "apple_health.phone", "type_code": kind,
		"start_time": start, "end_time": end, "value": value, "unit": unit, "metadata": meta,
	}
}

func night(id string, stages ...[3]string) object {
	list, start, end := []any{}, stages[0][1], stages[0][2]
	for _, s := range stages {
		list = append(list, object{"stage": s[0], "start_time": s[1], "end_time": s[2]})
		start, end = min(start, s[1]), max(end, s[2])
	}
	return object{
		"client_record_id": id, "source_key": "apple_health.phone.11111111-1111-4111-8111-111111111111",
		"start_time": start, "end_time": end, "stage_intervals": list,
	}
}

func parsed(t *testing.T, body []byte) ingest.Batch {
	t.Helper()
	b, err := parse(ingest.Message{Body: body, ReceivedAt: time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The files come from the app's repository, see testdata/README.md.
//
// spec: iphone-ingest/Published format
func TestSampleFilesOfTheApp(t *testing.T) {
	t.Parallel()
	for file, want := range map[string]struct {
		receipt                               receipt
		readings, sessions, stages, deletions int
	}{
		"health_bridge_batch_v1.synthetic.json":          {receipt{"succeeded", "receiver", 2, 4, 3, 1, 1, 1, 2}, 3, 2, 5, 1},
		"health_bridge_batch_v1.apple-health-smoke.json": {receipt{"succeeded", "receiver", 1, 1, 1, 0, 0, 1, 1}, 1, 0, 0, 1},
	} {
		body, err := os.ReadFile("testdata/" + file) //nolint:gosec // fixed names
		if err != nil {
			t.Fatal(err)
		}
		b, err := decode(body)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if got := b.receipt(); got != want.receipt {
			t.Errorf("%s: got %+v", file, got)
		}
		p := parsed(t, body)
		n := 0
		for _, s := range p.Sessions {
			n += len(s.Stages)
		}
		if len(p.Readings) != want.readings || len(p.Sessions) != want.sessions || n != want.stages ||
			len(p.Deletions) != want.deletions || len(p.Unknown) != 0 {
			t.Errorf("%s: got %d readings, %d sessions, %d stages, %d deletions, unknown %v",
				file, len(p.Readings), len(p.Sessions), n, len(p.Deletions), p.Unknown)
		}
	}
}

// spec: iphone-ingest/Published format
func TestInvalidBatchesAreRefused(t *testing.T) {
	t.Parallel()
	const from, to = "2026-06-01T10:00:00Z", "2026-06-01T11:00:00Z"
	item := func(list string, base object, key string, value any) func(object) {
		return func(b object) {
			bad := maps.Clone(base)
			if bad[key] = value; value == nil {
				delete(bad, key)
			}
			b[list] = []any{base, bad}
		}
	}
	sample := reading("hk-1", "steps", from, to, 1, "count", object{})
	workout := object{
		"client_record_id": "hk-2", "source_key": "apple_health.phone", "workout_type": "running",
		"start_time": from, "end_time": to, "duration_seconds": 3600,
	}
	sleep := night("hk-3", [3]string{"core", from, to})
	gone := object{"record_family": "sample", "source_key": "apple_health.phone", "client_record_id": "hk-4", "deleted_at": to}
	valid := message(set("samples", []any{sample}), set("workouts", []any{workout}), set("sleep_sessions", []any{sleep}), set("deleted_records", []any{gone}))
	if _, err := decode(valid); err != nil {
		t.Fatalf("valid batch: %v", err)
	}
	null := jsontext.Value("null")
	for name, body := range map[string][]byte{
		"not JSON":             []byte("steps"),
		"empty":                nil,
		"doubled name":         []byte(strings.Replace(string(valid), `{`, `{"schema_id":"health_bridge.batch.v1",`, 1)),
		"other capitals":       []byte(strings.Replace(string(valid), `"schema_id"`, `"Schema_ID"`, 1)),
		"text after the end":   append(slices.Clone(valid), "{}"...),
		"version 2":            message(set("schema_version", "2.0.0")),
		"other schema":         message(set("schema_id", "health_bridge.delivery.v1")),
		"unknown field":        message(set("extra", 1)),
		"no list":              message(func(b object) { delete(b, "workouts") }),
		"list is null":         message(set("workouts", nil)),
		"no source":            message(set("sources", []any{})),
		"no type":              message(set("health_types", []any{})),
		"time with offset":     message(set("generated_at", "2026-06-03T06:00:00+02:00")),
		"time with fraction":   message(set("generated_at", "2026-06-03T06:00:00.5Z")),
		"no such day":          message(set("generated_at", "2026-02-30T06:00:00Z")),
		"sync outside export":  message(set("export_window", object{"start_time": from, "end_time": to})),
		"reversed window":      message(set("export_window", object{"start_time": to, "end_time": from})),
		"sample without value": message(item("samples", sample, "value", nil)),
		"value as text":        message(item("samples", sample, "value", "1")),
		"bad record id":        message(item("samples", sample, "client_record_id", "HK 1")),
		"bad source":           message(item("samples", sample, "source_key", "other.phone")),
		"ends before start":    message(item("samples", sample, "end_time", "2026-06-01T09:00:00Z")),
		"metadata is null":     message(item("samples", sample, "metadata", null)),
		"metadata not text":    message(item("samples", sample, "metadata", object{"a": 1})),
		"workout too long":     message(item("workouts", workout, "duration_seconds", 3601)),
		"negative energy":      message(item("workouts", workout, "energy_kcal", -1)),
		"energy is null":       message(item("workouts", workout, "energy_kcal", null)),
		"no duration":          message(item("workouts", workout, "duration_seconds", nil)),
		"no stages":            message(item("sleep_sessions", sleep, "stage_intervals", nil)),
		"unknown stage":        message(item("sleep_sessions", sleep, "stage_intervals", []any{object{"stage": "nap", "start_time": from, "end_time": to}})),
		"stage outside":        message(item("sleep_sessions", sleep, "stage_intervals", []any{object{"stage": "rem", "start_time": from, "end_time": made}})),
		"unknown family":       message(item("deleted_records", gone, "record_family", "food")),
	} {
		_, err := decode(body)
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "HK 1") || strings.Contains(err.Error(), "nap") {
			t.Errorf("%s: the error quotes the batch", name)
		}
	}
}

// iPhone, Watch and the merged day totals overlap, so they must stay apart.
//
// spec: iphone-ingest/Published format
func TestStepsHaveThreeSources(t *testing.T) {
	t.Parallel()
	from := func(model, app string) object {
		return object{"sample_kind": "raw_quantity", "healthkit_device_model": model, "healthkit_source_bundle_id": app, "healthkit_source_name": "Private Name"}
	}
	b := parsed(t, message(set("samples", []any{
		reading("hk-step-sample-1", "steps", "2026-06-02T08:00:00Z", "2026-06-02T08:10:00Z", 500, "count", from("iPhone", "com.apple.health.A")),
		reading("hk-step-sample-2", "steps", "2026-06-02T08:00:00Z", "2026-06-02T08:10:00Z", 520, "count", from("Watch", "com.apple.health.B")),
		reading("hk-daily-activity-steps-20260602", "steps", "2026-06-01T22:00:00Z", "2026-06-02T22:00:00Z", 530, "count",
			object{"aggregation": "daily_sum", "sample_kind": "daily_aggregate", "calendar_day": "2026-06-02", "time_zone_identifier": "Europe/Berlin"}),
		reading("hk-quantity-heart-rate-1", "heart_rate", "2026-06-02T08:00:00Z", "2026-06-02T08:00:00Z", 60, "bpm", object{}),
		reading("hk-quantity-dietary-protein-1", "dietary_protein", "2026-06-02T08:00:00Z", "2026-06-02T08:00:00Z", 10, "g", object{}),
	})))
	want := []ingest.Source{
		{Provider: "apple_health", Device: "iPhone", App: "com.apple.health.A"},
		{Provider: "apple_health", Device: "Watch", App: "com.apple.health.B"},
		dailyTotals,
		{Provider: "apple_health", Device: "iPhone", App: "com.example.bridge"}, // no origin given
	}
	for i, r := range b.Readings {
		if r.Source != want[i] {
			t.Errorf("reading %d: got %+v", i, r.Source)
		}
	}
	if len(b.Readings) != 4 || b.Unknown["dietary_protein"] != 1 {
		t.Fatalf("got %d readings, unknown %v", len(b.Readings), b.Unknown)
	}
	if b.Readings[0].OffsetMinutes != nil {
		t.Error("a single reading has no offset in this format")
	}
	if o := b.Readings[2].OffsetMinutes; o == nil || *o != 120 {
		t.Errorf("offset of the day total: got %v, want 120", o)
	}
}

func TestVersionIsNeverInTheFuture(t *testing.T) {
	t.Parallel()
	received := time.Date(2026, 6, 3, 5, 0, 0, 0, time.UTC) // the phone is an hour ahead
	b, err := parse(ingest.Message{ReceivedAt: received, Body: message(set("samples", []any{
		reading("hk-1", "steps", "2026-06-02T08:00:00Z", "2026-06-02T08:10:00Z", 1, "count", object{}),
	}))})
	if err != nil || !b.Readings[0].Version.Equal(received) {
		t.Fatalf("got %v, %v", b.Readings, err)
	}
}

// iPhone and Watch describe the same night. Two stages start at the same second.
func TestOverlappingStagesBecomeOneTimeline(t *testing.T) {
	t.Parallel()
	at := func(clock string) string { return "2026-06-02T" + clock + ":00Z" }
	b := parsed(t, message(set("sleep_sessions", []any{night("hk-sleep-1",
		[3]string{"in_bed", at("00:00"), at("06:00")},
		[3]string{"core", at("00:00"), at("02:00")},
		[3]string{"deep", at("01:00"), at("01:30")},
		[3]string{"awake", at("01:20"), at("01:40")},
		[3]string{"rem", at("03:00"), at("05:00")},
	)})))
	var got []string
	for _, s := range b.Sessions[0].Stages {
		got = append(got, s.Name+" "+s.Start.Format("15:04")+"-"+s.End.Format("15:04"))
	}
	want := []string{
		"light 00:00-01:00", "deep 01:00-01:20", "awake 01:20-01:40", "light 01:40-02:00",
		"in_bed 02:00-03:00", "rem 03:00-05:00", "in_bed 05:00-06:00",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
}
