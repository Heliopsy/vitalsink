package healthlog_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/adapters"
	"github.com/heliopsy/vitalsink/internal/adapters/healthlog"
	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/summary"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

// phone behaves like the app: same addresses, headers, envelope and compression.
type phone struct {
	owner, admin, app *pgxpool.Pool
	server            *httptest.Server
	tenant, token     string
}

func newPhone(t *testing.T) *phone {
	t.Helper()
	d := testdb.New(t)
	p := &phone{owner: testdb.Pool(t, d.OwnerURL), admin: testdb.Pool(t, d.AdminURL), app: testdb.Pool(t, d.AppURL)}
	if err := identity.CreateTenant(t.Context(), p.admin, "anna", "America/New_York"); err != nil {
		t.Fatal(err)
	}
	var err error
	if p.tenant, err = identity.TenantID(t.Context(), p.admin, "anna"); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	in := &ingest.Ingester{Pool: p.app, Parsers: adapters.Parsers}
	if err := adapters.Mount(mux, []string{"healthlog-sync"}, p.app, in); err != nil {
		t.Fatal(err)
	}
	p.server = httptest.NewServer(mux)
	t.Cleanup(p.server.Close)
	return p
}

type reply struct {
	status  int
	header  http.Header
	Data    json.RawMessage `json:"data"`
	Error   *string         `json:"error"`
	Meta    struct{ ErrorCode string }
	results []string // "record 0 inserted"
}

func (p *phone) call(t *testing.T, method, path string, body []byte, header map[string]string) reply {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, p.server.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if p.token != "" {
		req.Header.Set("Authorization", "Bearer "+p.token)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	r := reply{status: res.StatusCode, header: res.Header}
	keys := map[string]any{}
	if json.Unmarshal(raw, &r) != nil || json.Unmarshal(raw, &keys) != nil {
		t.Fatalf("%s: status %d without an envelope", path, r.status)
	}
	// The app checks for both keys before it believes a 401.
	if _, ok := keys["data"]; !ok || (r.status == http.StatusOK) != (r.Error == nil) {
		t.Fatalf("%s: status %d, envelope %v", path, r.status, keys)
	}
	return r
}

func (p *phone) pair(t *testing.T) reply {
	t.Helper()
	code, err := identity.CreateCode(t.Context(), p.admin, "anna", healthlog.Name, "phone")
	if err != nil {
		t.Fatal(err)
	}
	p.token = ""
	r := p.call(t, "POST", "/api/health-connect/pair", []byte(`{"code":"`+code+`","installId":"6f1c2d3e-4a5b-4c6d-8e9f-0a1b2c3d4e5f","deviceModel":"Example One","appVersion":"0.6.1"}`), nil)
	var pairing struct{ Token string }
	if err := json.Unmarshal(r.Data, &pairing); err != nil || r.status != 200 || pairing.Token == "" {
		t.Fatalf("pair: status %d, %v", r.status, err)
	}
	p.token = pairing.Token
	return r
}

func zipped(t *testing.T, body string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if _, err := io.WriteString(z, body); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// batch sends a body with the hash of its content as key, as the app does.
func (p *phone) batch(t *testing.T, body string) reply {
	t.Helper()
	sum := sha256.Sum256([]byte(body))
	return p.batchWithKey(t, body, hex.EncodeToString(sum[:]))
}

func (p *phone) batchWithKey(t *testing.T, body, key string) reply {
	t.Helper()
	r := p.call(t, "POST", "/api/health-connect/batch", zipped(t, body), map[string]string{"Content-Encoding": "gzip", "Idempotency-Key": key})
	var answer struct {
		Results []struct {
			Kind, Status, Reason string
			Index                int
		}
	}
	if r.status == 200 {
		if err := json.Unmarshal(r.Data, &answer); err != nil {
			t.Fatal(err)
		}
	}
	for _, i := range answer.Results {
		r.results = append(r.results, strings.TrimSpace(fmt.Sprintf("%s %d %s %s", i.Kind, i.Index, i.Status, i.Reason)))
	}
	return r
}

func (p *phone) sync(t *testing.T, body string, want ...string) {
	t.Helper()
	if r := p.batch(t, body); r.status != 200 || !slices.Equal(r.results, want) {
		t.Fatalf("status %d, got %q, want %q", r.status, r.results, want)
	}
}

func (p *phone) rows(t *testing.T, sql string, want ...string) {
	t.Helper()
	var got []string
	err := db.InTenant(t.Context(), p.app, p.tenant, func(tx pgx.Tx) error {
		rows, err := tx.Query(t.Context(), sql)
		if err != nil {
			return err
		}
		got, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

const (
	readings = `SELECT concat_ws(' ', m.name, to_char(start_at AT TIME ZONE 'UTC', 'MM-DD HH24:MI'), round(value::numeric, 3)::float8, offset_minutes)
		FROM reading r JOIN metric m ON m.id = r.metric_id WHERE deleted_at IS NULL ORDER BY 1`
)

// rec is one record as the app encodes it: metadata first, then rest.
func rec(id, kind, modified, rest string) string {
	return `{"id":"` + id + `","type":"` + kind + `","package":"com.example.health","deviceType":1,
		"device":{"manufacturer":"Example","model":"Watch"},"lastModified":"` + modified + `","recordingMethod":2,` + rest + `}`
}

func spot(id, kind, fields string) string {
	return rec(id, kind, "2026-06-02T06:00:00.123Z", `"time":"2026-06-01T06:40:00Z","zoneOffsetSeconds":7200,"fields":`+fields)
}

func pulse(id, modified string, samples ...string) string {
	return rec(id, "HeartRateRecord", modified, `"start":"2026-06-01T08:00:00Z","end":"2026-06-01T09:00:00Z","startZoneOffsetSeconds":7200,"endZoneOffsetSeconds":7200,
		"samples":[`+strings.Join(samples, ",")+`]`)
}

func beat(minute, bpm int) string {
	return fmt.Sprintf(`{"time":"2026-06-01T08:%02d:00Z","bpm":%d.0}`, minute, bpm)
}

func day(metric, date, value, computed string) string {
	return `{"metric":"` + metric + `","day":"` + date + `","value":` + value + `,"computedAt":"` + computed + `"}`
}

func batch(records, aggregates, deletes []string) string {
	return `{"phase":"backfill","records":[` + strings.Join(records, ",") + `],"aggregates":[` + strings.Join(aggregates, ",") +
		`],"deletes":[` + strings.Join(deletes, ",") + `]}`
}

func records(r ...string) string { return batch(r, nil, nil) }

const (
	v1 = "2026-06-02T06:00:00Z"
	v2 = "2026-06-02T07:00:00Z"
)

// The whole way of a first sync: version, pair, state, batch, rows, summaries.
//
// spec: android-ingest/Compatible with an unchanged app
// spec: android-ingest/Full heart rate detail
func TestFirstSync(t *testing.T) {
	t.Parallel()
	p := newPhone(t)
	if r := p.call(t, "GET", "/api/version", nil, nil); r.status != 200 || !strings.Contains(string(r.Data), `"health-connect.sync"`) {
		t.Fatalf("version: %d %s", r.status, r.Data)
	}
	if r := p.call(t, "POST", "/api/health-connect/pair", []byte(`{"code":"AAAAA-AAAAA-AAAAA"}`), nil); r.status != 401 {
		t.Fatalf("wrong code: %d", r.status)
	}
	if r := p.call(t, "GET", "/api/health-connect/state", nil, nil); r.status != 401 {
		t.Fatalf("state before pairing: %d", r.status)
	}
	p.pair(t)

	var state struct {
		WantedTypes, WantedAggregates, Capabilities []string
		RawHeartRateFrom, RawDenseFrom              string
		HistoryFrom                                 *string
		StoresRoutes                                bool
		Limits                                      map[string]int
	}
	if err := json.Unmarshal(p.call(t, "GET", "/api/health-connect/state", nil, nil).Data, &state); err != nil {
		t.Fatal(err)
	}
	if state.RawHeartRateFrom != "1970-01-01T00:00:00Z" || state.RawDenseFrom != state.RawHeartRateFrom || state.HistoryFrom != nil {
		t.Errorf("the app would leave out or average the older history: %+v", state)
	}
	// Listing either would allow the app to send hourly averages.
	if slices.Contains(state.WantedAggregates, "HEART_RATE_BPM") || slices.Contains(state.WantedAggregates, "OXYGEN_SATURATION_PCT") {
		t.Errorf("hourly averages are wanted: %v", state.WantedAggregates)
	}
	if !state.StoresRoutes || !slices.Contains(state.Capabilities, "gzip") || state.Limits["maxItems"] != 500 {
		t.Errorf("got %+v", state)
	}

	span := `"start":"2026-06-01T21:00:00Z","end":"2026-06-02T05:00:00Z","startZoneOffsetSeconds":7200,"endZoneOffsetSeconds":7200,`
	recs := []string{
		spot("weight", "WeightRecord", `{"weight":82350.0}`),
		spot("fat", "BodyFatRecord", `{"percentage":21.5}`),
		spot("lean", "LeanBodyMassRecord", `{"mass":60000.0}`),
		spot("bone", "BoneMassRecord", `{"mass":3100.0}`),
		rec("height", "HeightRecord", v1, `"time":"2026-06-01T06:40:00Z","height":1.8`),
		spot("pressure", "BloodPressureRecord", `{"systolic":128.0,"diastolic":82.0,"body_position":2,"measurement_location":1}`),
		spot("resting", "RestingHeartRateRecord", `{"beats_per_minute":52}`),
		spot("hrv", "HeartRateVariabilityRmssdRecord", `{"heart_rate_variability_millis":41.5}`),
		spot("oxygen", "OxygenSaturationRecord", `{"percentage":97.0}`),
		spot("breath", "RespiratoryRateRecord", `{"rate":14.5}`),
		spot("glucose", "BloodGlucoseRecord", `{"level":5.4,"relation_to_meal":2,"specimen_source":3,"meal_type":1}`),
		spot("temperature", "BodyTemperatureRecord", `{"temperature":36.6,"measurement_location":1}`),
		spot("vo2", "Vo2MaxRecord", `{"vo2_milliliters_per_minute_kilogram":45.0,"measurement_method":0}`),
		pulse("pulse", v1, beat(0, 60), beat(1, 70)),
		rec("skin", "SkinTemperatureRecord", v1, span+`"deltas":[{"time":"2026-06-01T22:00:00Z","delta":-0.4}]`),
		rec("night", "SleepSessionRecord", v1, span+`"title":"Night","stages":[
			{"start":"2026-06-01T21:00:00Z","end":"2026-06-01T21:30:00Z","stage":1},
			{"start":"2026-06-01T21:30:00Z","end":"2026-06-02T01:00:00Z","stage":5},
			{"start":"2026-06-02T01:00:00Z","end":"2026-06-02T05:00:00Z","stage":6}]`),
		rec("run", "ExerciseSessionRecord", v1, `"start":"2026-06-01T16:00:00Z","end":"2026-06-01T16:30:00Z","startZoneOffsetSeconds":7200,
			"exerciseType":56,"title":"Lunch","totals":{"energyKcal":300.5,"distanceM":5000.0,"steps":5200,"pauseSec":60},
			"samples":[{"time":"2026-06-01T16:00:00Z","bpm":120.0}],"route":[{"time":"2026-06-01T16:00:00Z","lat":1.5,"lon":2.5}]`),
	}
	aggregates := []string{
		day("STEPS_COUNT_TOTAL", "2026-06-01", "9123.0", v1),
		day("DISTANCE_TOTAL", "2026-06-01", "7000.5", v1),
		day("FLOORS_CLIMBED_TOTAL", "2026-06-01", "12.0", v1),
		day("ACTIVE_CALORIES_TOTAL", "2026-06-01", "450000.0", v1),
		day("BASAL_CALORIES_TOTAL", "2026-06-01", "1650000.0", v1),
		day("HYDRATION_VOLUME_TOTAL", "2026-06-01", "1.5", v1),
	}
	var want []string
	for i := range recs {
		want = append(want, fmt.Sprintf("record %d inserted", i))
	}
	for i := range aggregates {
		want = append(want, fmt.Sprintf("aggregate %d inserted", i))
	}
	p.sync(t, batch(recs, aggregates, nil), want...)

	// Every type we ask for is in this message or has no metric.
	for _, wanted := range slices.Concat(state.WantedTypes, state.WantedAggregates) {
		if !strings.Contains(strings.Join(slices.Concat(recs, aggregates), "")+strings.Join(withoutMetric, ""), `"`+wanted+`"`) {
			t.Errorf("%s is not tested", wanted)
		}
	}
	p.rows(t, "SELECT concat_ws(' ', status, rejected, unknown) FROM raw_message", "parsed 0")
	p.rows(t, readings,
		"active_energy 06-01 00:00 450 0",
		"blood_glucose 06-01 06:40 5.4 120",
		"blood_pressure_diastolic 06-01 06:40 82 120",
		"blood_pressure_systolic 06-01 06:40 128 120",
		"body_fat 06-01 06:40 21.5 120",
		"body_temperature 06-01 06:40 36.6 120",
		"bone_mass 06-01 06:40 3.1 120",
		"distance 06-01 00:00 7000.5 0",
		"floors 06-01 00:00 12 0",
		"heart_rate 06-01 08:00 60 120",
		"heart_rate 06-01 08:01 70 120",
		"height 06-01 06:40 1.8",
		"hrv_rmssd 06-01 06:40 41.5 120",
		"hydration 06-01 00:00 1500 0",
		"lean_mass 06-01 06:40 60 120",
		"oxygen_saturation 06-01 06:40 97 120",
		"respiratory_rate 06-01 06:40 14.5 120",
		"resting_energy 06-01 00:00 1650 0",
		"resting_heart_rate 06-01 06:40 52 120",
		"skin_temperature_change 06-01 22:00 -0.4 120",
		"steps 06-01 00:00 9123 0",
		"vo2_max 06-01 06:40 45 120",
		"weight 06-01 06:40 82.35 120",
	)
	p.rows(t, "SELECT DISTINCT concat_ws('/', provider, device, app) FROM source ORDER BY 1",
		"health-connect//", "health-connect/Example Watch/com.example.health")
	p.rows(t, "SELECT concat_ws(' ', activity, details->>'title', details->'totals'->>'distance_m', jsonb_array_length(details->'curve'), jsonb_array_length(details->'route')) FROM session WHERE kind = 'workout'",
		"running Lunch 5000 1 1")

	if err := summary.Rebuild(t.Context(), p.app); err != nil {
		t.Fatal(err)
	}
	// The totals keep their day although the tenant's zone is behind UTC. The sleep counts
	// for the day it ends, without the 30 minutes awake.
	p.rows(t, `SELECT concat_ws(' ', m.name, day, s.sum, s.count) FROM summary s JOIN metric m ON m.id = s.metric_id
		WHERE hour_at IS NULL AND m.name IN ('steps', 'heart_rate', 'sleep_duration', 'workout_duration', 'hydration') ORDER BY 1`,
		"heart_rate 2026-06-01 130 2", "hydration 2026-06-01 1500 1", "sleep_duration 2026-06-02 450 1",
		"steps 2026-06-01 9123 1", "workout_duration 2026-06-01 30 1")
}

// withoutMetric has one of each type that is only kept, as both versions of the app encode them.
var withoutMetric = func() []string {
	at := `"time":"2026-06-01T06:40:00Z","zoneOffsetSeconds":7200`
	span := `"start":"2026-06-01T10:00:00Z","end":"2026-06-01T10:20:00Z","startZoneOffsetSeconds":7200,"endZoneOffsetSeconds":7200`
	return []string{
		spot("water", "BodyWaterMassRecord", `{"body_water_mass":40000.0}`),
		rec("meal", "NutritionRecord", v1, span+`,"name":"Porridge","mealType":1,"fields":{"energy":420000.0,"protein":12.5}`),
		rec("calm", "MindfulnessSessionRecord", v1, span+`,"title":"Breathing"`),
		rec("flow", "MenstruationFlowRecord", v1, at+`,"flow":2`),
		rec("period", "MenstruationPeriodRecord", v1, span),
		rec("spotting", "IntermenstrualBleedingRecord", v1, at),
		rec("basal", "BasalBodyTemperatureRecord", v1, at+`,"temperature":36.4`),
		rec("ovulation", "OvulationTestRecord", v1, at+`,"result":3`),
		rec("mucus", "CervicalMucusRecord", v1, at+`,"appearance":2`),
		rec("activity", "SexualActivityRecord", v1, at+`,"protectionUsed":0`),
		day("WHEELCHAIR_PUSHES_COUNT_TOTAL", "2026-06-01", "300.0", v1),
	}
}()

// spec: android-ingest/Everything the app can send
func TestAskForEverything(t *testing.T) {
	t.Parallel()
	p := newPhone(t)
	p.pair(t)
	var state struct{ WantedTypes, WantedAggregates []string }
	if err := json.Unmarshal(p.call(t, "GET", "/api/health-connect/state", nil, nil).Data, &state); err != nil {
		t.Fatal(err)
	}
	// What RecordEncoder and HealthConnectSource of the app know, the same in 0.5.1 and 0.6.1.
	// Screen time is left out on purpose, and hourly averages would replace single readings.
	if want := []string{
		"BasalBodyTemperatureRecord", "BloodGlucoseRecord", "BloodPressureRecord", "BodyFatRecord", "BodyTemperatureRecord",
		"BodyWaterMassRecord", "BoneMassRecord", "CervicalMucusRecord", "ExerciseSessionRecord", "HeartRateRecord",
		"HeartRateVariabilityRmssdRecord", "HeightRecord", "IntermenstrualBleedingRecord", "LeanBodyMassRecord",
		"MenstruationFlowRecord", "MenstruationPeriodRecord", "MindfulnessSessionRecord", "NutritionRecord", "OvulationTestRecord",
		"OxygenSaturationRecord", "RespiratoryRateRecord", "RestingHeartRateRecord", "SexualActivityRecord", "SkinTemperatureRecord",
		"SleepSessionRecord", "Vo2MaxRecord", "WeightRecord",
	}; !slices.Equal(state.WantedTypes, want) {
		t.Errorf("types: got %q", state.WantedTypes)
	}
	if want := []string{
		"ACTIVE_CALORIES_TOTAL", "BASAL_CALORIES_TOTAL", "DISTANCE_TOTAL", "FLOORS_CLIMBED_TOTAL", "HYDRATION_VOLUME_TOTAL",
		"STEPS_COUNT_TOTAL", "WHEELCHAIR_PUSHES_COUNT_TOTAL",
	}; !slices.Equal(state.WantedAggregates, want) {
		t.Errorf("totals: got %q", state.WantedAggregates)
	}

	// All of it is answered as stored, also a type of a later version in a shape of its own.
	n := len(withoutMetric) - 1
	recs := append(slices.Clone(withoutMetric[:n]), rec("new", "FutureRecord", v1, `"samples":"none","time":17`))
	var want []string
	for i := range recs {
		want = append(want, fmt.Sprintf("record %d inserted", i))
	}
	body := batch(recs, []string{withoutMetric[n], `{"metric":"FUTURE_TOTAL","day":17}`}, nil)
	p.sync(t, body, append(want, "aggregate 0 inserted", "aggregate 1 inserted")...)
	p.rows(t, readings)
	p.rows(t, "SELECT concat_ws(' ', status, rejected, readings, (SELECT count(*) FROM jsonb_object_keys(unknown))) FROM raw_message", "parsed 0 0 13")
	p.rows(t, "SELECT convert_from(body, 'UTF8') FROM raw_message", body)
}

// spec: health-data/Unknown data is kept
func TestReplayBringsOutWhatWasKept(t *testing.T) {
	t.Parallel()
	p := newPhone(t)
	p.pair(t)
	water := func(id, modified, grams string) string {
		return rec(id, "BodyWaterMassRecord", modified, `"time":"2026-06-01T06:40:00Z","zoneOffsetSeconds":7200,"fields":{"body_water_mass":`+grams+`}`)
	}
	p.sync(t, records(water("a", v1, "40000.0"), water("b", v1, "41000.0")), "record 0 inserted", "record 1 inserted")
	p.sync(t, batch(nil, nil, []string{`"b"`}), "delete 0 deleted")
	p.sync(t, records(water("a", v2, "40500.0")), "record 0 inserted")
	p.rows(t, readings)

	// A later version that knows the type. Weight stands in for a metric of its own.
	later := ingest.Parser{Version: "2", Parse: func(m ingest.Message) (ingest.Batch, error) {
		b, err := healthlog.Parser.Parse(m)
		var body struct {
			Records []struct {
				ID, Type           string
				LastModified, Time time.Time
				Fields             map[string]float64
			}
		}
		if err == nil {
			err = json.Unmarshal(m.Body, &body)
		}
		delete(b.Unknown, "BodyWaterMassRecord")
		for _, r := range body.Records {
			b.Readings = append(b.Readings, ingest.Reading{
				Record: ingest.Record{Source: ingest.Source{Provider: "health-connect"}, ID: r.ID, Version: r.LastModified},
				Metric: "weight", Unit: "g", Value: r.Fields["body_water_mass"], Start: r.Time, End: r.Time,
			})
		}
		return b, err
	}}
	in := &ingest.Ingester{Pool: p.app, Parsers: map[string]ingest.Parser{healthlog.Name: later}}
	for range 2 {
		if done, err := in.Replay(t.Context(), p.tenant, ingest.Filter{Adapter: healthlog.Name}); err != nil || done.Parsed != 3 {
			t.Fatal(done, err)
		}
		p.rows(t, readings, "weight 06-01 06:40 40.5")
		p.rows(t, "SELECT count(*)::text FROM raw_message WHERE unknown IS NOT NULL", "0")
	}
}

// spec: android-ingest/Safe retries
func TestRepeatedBatch(t *testing.T) {
	t.Parallel()
	p := newPhone(t)
	p.pair(t)
	body := batch([]string{pulse("a", v1, beat(0, 60))}, []string{day("STEPS_COUNT_TOTAL", "2026-06-01", "100", v1)}, nil)
	for range 2 {
		p.sync(t, body, "record 0 inserted", "aggregate 0 inserted")
	}
	p.rows(t, "SELECT count(*)::text FROM raw_message", "1")
	// The same data under another key, as after a history that is read again.
	p.sync(t, strings.Replace(body, "backfill", "live", 1), "record 0 inserted", "aggregate 0 inserted")
	p.rows(t, readings, "heart_rate 06-01 08:00 60 120", "steps 06-01 00:00 100 0")

	if r := p.batchWithKey(t, body, "key-for-one-batch"); r.status != 200 {
		t.Fatalf("got %d", r.status)
	}
	if r := p.batchWithKey(t, records(), "key-for-one-batch"); r.status != 409 {
		t.Errorf("key with another body: got %d", r.status)
	}
	if r := p.batchWithKey(t, body, ""); r.status != 400 {
		t.Errorf("no key: got %d", r.status)
	}
	// Pairing again reads everything once more, under a new token.
	p.pair(t)
	p.sync(t, body, "record 0 inserted", "aggregate 0 inserted")
	p.rows(t, readings, "heart_rate 06-01 08:00 60 120", "steps 06-01 00:00 100 0")
}

// spec: health-data/Corrections
func TestSplitRecordCorrectionAndDeletion(t *testing.T) {
	t.Parallel()
	p := newPhone(t)
	p.pair(t)
	// A long series comes in parts with the same id and time of change.
	p.sync(t, records(pulse("a", v1, beat(0, 60)), pulse("a", v1, beat(1, 61))), "record 0 inserted", "record 1 inserted")
	p.sync(t, records(pulse("a", v1, beat(2, 62))), "record 0 inserted")
	p.rows(t, readings, "heart_rate 06-01 08:00 60 120", "heart_rate 06-01 08:01 61 120", "heart_rate 06-01 08:02 62 120")
	// A change replaces all parts, also when it comes in parts itself.
	p.sync(t, records(pulse("a", v2, beat(0, 70))), "record 0 inserted")
	p.sync(t, records(pulse("a", v2, beat(3, 73))), "record 0 inserted")
	p.rows(t, readings, "heart_rate 06-01 08:00 70 120", "heart_rate 06-01 08:03 73 120")
	// What is older than the stored version is not stored, and the answer says so.
	p.sync(t, records(pulse("a", v1, beat(5, 65))), "record 0 skipped stale")

	total := func(value, computed string) string {
		return batch(nil, []string{day("STEPS_COUNT_TOTAL", "2026-06-01", value, computed)}, nil)
	}
	p.sync(t, total("500", v2), "aggregate 0 inserted")
	p.sync(t, total("400", v1), "aggregate 0 skipped stale")
	p.rows(t, readings, "heart_rate 06-01 08:00 70 120", "heart_rate 06-01 08:03 73 120", "steps 06-01 00:00 500 0")

	p.sync(t, batch(nil, nil, []string{`"a"`, `"never seen"`}), "delete 0 deleted", "delete 1 deleted")
	p.rows(t, readings, "steps 06-01 00:00 500 0")

	// An app can write a record again under its old id. The change log then has both.
	p.sync(t, records(pulse("b", v1, beat(0, 80))), "record 0 inserted")
	p.sync(t, batch([]string{pulse("b", v2, beat(0, 81))}, nil, []string{`"b"`}), "record 0 inserted", "delete 0 skipped superseded")
	p.rows(t, readings, "heart_rate 06-01 08:00 81 120", "steps 06-01 00:00 500 0")
}

// The app sends a workout again when its heart rate arrives late. By then Health Connect
// may hold back the route, which the first upload had.
//
// spec: health-data/One format
func TestWorkoutKeepsItsRoute(t *testing.T) {
	t.Parallel()
	p := newPhone(t)
	p.pair(t)
	run := func(rest string) string {
		return records(rec("run", "ExerciseSessionRecord", v1, `"start":"2026-06-01T16:00:00Z","end":"2026-06-01T16:30:00Z","exerciseType":999,`+rest))
	}
	p.sync(t, run(`"totals":{"steps":10},"route":[{"time":"2026-06-01T16:00:00Z","lat":1.5,"lon":2.5}]`), "record 0 inserted")
	p.sync(t, run(`"totals":{"steps":20},"samples":[{"time":"2026-06-01T16:00:05Z","bpm":120.0}]`), "record 0 inserted")
	p.rows(t, "SELECT concat_ws(' ', activity, details->>'exerciseType', details->'totals'->>'steps', details->'curve'->0->>'hr', details->'route'->0->>'lat') FROM session",
		"other 999 20 120 1.5")
}

// Insights and dashboards read curve and totals in the shape all sources share.
//
// spec: health-data/One format
func TestWorkoutDetails(t *testing.T) {
	t.Parallel()
	p := newPhone(t)
	p.pair(t)
	p.sync(t, records(rec("run", "ExerciseSessionRecord", v1, `"start":"2026-06-01T16:00:00Z","end":"2026-06-01T16:30:00Z","exerciseType":56,"title":"Lunch","notes":"easy",
		"totals":{"energyKcal":300.5,"distanceM":5000.0,"steps":5200,"elevationM":42.0,"heartRateMin":90.0,"heartRateAvg":140.0,"heartRateMax":171.0,"pauseSec":60},
		"samples":[{"time":"2026-06-01T15:59:59Z","bpm":100.0},{"time":"2026-06-01T16:00:00Z","bpm":110.0},{"time":"2026-06-01T16:01:00.500Z","bpm":120.0},{"time":"2026-06-01T16:02:00Z"}],
		"route":[{"time":"2026-06-01T15:59:59Z","lat":1.4,"lon":2.4},{"time":"2026-06-01T16:00:03Z","lat":0.0,"lon":2.5,"alt":12.5},{"time":"2026-06-01T16:00:04Z","lat":1.6,"lon":2.6},{"time":"2026-06-01T16:00:05Z","lat":1.7}]`)),
		"record 0 inserted")
	// Compared as JSON, so the order of the keys does not matter.
	p.rows(t, `SELECT k.key FROM session, jsonb_each(details) k WHERE k.value IS DISTINCT FROM '{
		"exerciseType": 56, "title": "Lunch", "notes": "easy",
		"totals": {"distance_m": 5000, "energy_kcal": 300.5, "avg_hr": 140, "max_hr": 171, "elevation_gain_m": 42, "heartRateMin": 90, "steps": 5200, "pauseSec": 60},
		"curve": [{"t": 0, "hr": 110}, {"t": 60.5, "hr": 120}],
		"route": [{"t": 3, "lat": 0, "lon": 2.5, "alt": 12.5}, {"t": 4, "lat": 1.6, "lon": 2.6}]}'::jsonb -> k.key`)
	p.rows(t, "SELECT count(*)::text FROM session, jsonb_each(details)", "6")

	// Without any detail the keys are absent, not null.
	p.sync(t, records(rec("walk", "ExerciseSessionRecord", v1, `"start":"2026-06-01T18:00:00Z","end":"2026-06-01T18:30:00Z","exerciseType":79`)), "record 0 inserted")
	p.rows(t, "SELECT details::text FROM session WHERE activity = 'walking'", `{"exerciseType": 79}`)
}

// spec: android-ingest/An answer for every item
func TestItemsThatCannotBeStored(t *testing.T) {
	t.Parallel()
	p := newPhone(t)
	p.pair(t)
	body := batch([]string{
		spot("good", "WeightRecord", `{"weight":80000.0}`),
		spot("no value", "WeightRecord", `{}`),
		spot("text", "WeightRecord", `{"weight":"heavy"}`),
		spot("huge", "WeightRecord", `{"weight":1e300}`),
		rec("no time", "WeightRecord", v1, `"fields":{"weight":80000.0}`),
		rec("shape", "WeightRecord", v1, `"time":17`),
		`"no object"`,
		spot("", "WeightRecord", `{"weight":80000.0}`),
		pulse("one bad beat", v1, beat(0, 60), `{"time":"2026-06-01T08:01:00Z"}`),
		pulse("none", v1),
		rec("night", "SleepSessionRecord", v1, `"start":"2026-06-01T21:00:00Z","end":"2026-06-02T05:00:00Z","stages":[{"start":"2026-06-01T21:00:00Z","end":"2026-06-01T21:30:00Z","stage":99}]`),
		rec("meal", "NutritionRecord", v1, `"start":"2026-06-01T21:00:00Z","end":"2026-06-01T21:10:00Z","name":"Porridge","fields":{"energy":420000.0}`),
	}, []string{
		`{"metric":"HEART_RATE_BPM","hour":"2026-06-01T08","zoneOffsetSeconds":7200,"avg":60.0,"min":50.0,"max":70.0}`,
		day("STEPS_COUNT_TOTAL", "yesterday", "5", v1),
		`{"metric":"STEPS_COUNT_TOTAL","day":"2026-06-01","computedAt":"` + v1 + `"}`,
	}, []string{`""`})
	p.sync(t, body,
		"record 0 inserted",
		"record 1 rejected out_of_range",
		"record 2 rejected out_of_range",
		"record 3 rejected out_of_range",
		"record 4 rejected time_invalid",
		"record 5 rejected malformed",
		"record 6 rejected malformed",
		"record 7 rejected malformed",
		"record 8 rejected out_of_range",
		"record 9 skipped empty",
		"record 10 rejected unknown_stage",
		"record 11 inserted",
		"aggregate 0 inserted",
		"aggregate 1 rejected time_invalid",
		"aggregate 2 rejected out_of_range",
		"delete 0 rejected malformed",
	)
	p.rows(t, readings, "heart_rate 06-01 08:00 60 120", "weight 06-01 06:40 80 120")
	p.rows(t, "SELECT concat_ws(' ', status, rejected, unknown) FROM raw_message",
		`parsed 12 {"HEART_RATE_BPM": 1, "NutritionRecord": 1}`)

	// The app looks for the item at fault by sending halves.
	if r := p.batch(t, `{"records":[`); r.status != 422 {
		t.Errorf("no JSON: got %d", r.status)
	}
	p.rows(t, "SELECT status FROM raw_message ORDER BY status", "failed", "parsed")
}

// spec: android-ingest/Size limits
func TestLimits(t *testing.T) {
	t.Parallel()
	p := newPhone(t)
	p.pair(t)
	many := func(n int, item string) string { return strings.TrimSuffix(strings.Repeat(item+",", n), ",") }
	weight := spot("a", "WeightRecord", `{"weight":80000.0}`)
	for name, c := range map[string]struct {
		body string
		want int
	}{
		"500 items":     {records(many(500, weight)), 200},
		"501 items":     {records(many(501, weight)), 413},
		"5000 samples":  {records(pulse("a", v1, many(5000, beat(0, 60)))), 200},
		"5001 samples":  {records(pulse("a", v1, many(5001, beat(0, 60)))), 413},
		"bursting body": {strings.Repeat(" ", 5<<20), 413},
	} {
		if r := p.batch(t, c.body); r.status != c.want {
			t.Errorf("%s: got %d, want %d", name, r.status, c.want)
		}
	}
	p.rows(t, "SELECT count(*)::text FROM raw_message", "2")

	for i := 5; i < 60; i++ {
		if r := p.batchWithKey(t, records(), "same-key"); r.status != 200 {
			t.Fatalf("batch %d: got %d", i, r.status)
		}
	}
	r := p.batchWithKey(t, records(), "same-key")
	if after := r.header.Get("Retry-After"); r.status != 429 || after == "" || after == "0" {
		t.Errorf("61st batch: got %d, Retry-After %q", r.status, after)
	}
	first := p.token
	p.pair(t)
	if r := p.batchWithKey(t, records(), "same-key"); r.status != 200 {
		t.Errorf("another device has its own limit: got %d", r.status)
	}
	// A revoked device is told to pair again.
	if _, err := p.admin.Exec(t.Context(), "UPDATE credential SET revoked_at = now()"); err != nil {
		t.Fatal(err)
	}
	for _, p.token = range []string{first, p.token} {
		if r := p.batchWithKey(t, records(), "same-key"); r.status != 401 {
			t.Errorf("revoked: got %d", r.status)
		}
	}
}

// spec: android-ingest/An answer for every item
func TestDatabaseFault(t *testing.T) {
	t.Parallel()
	p := newPhone(t)
	p.pair(t)
	body := records(pulse("a", v1, beat(0, 60)))
	exec := func(sql string) {
		if _, err := p.owner.Exec(context.WithoutCancel(t.Context()), sql); err != nil {
			t.Fatal(err)
		}
	}
	// Fails in the middle, after the original is stored. The table belongs to this test's own database.
	exec("REVOKE INSERT ON reading FROM vitalsink_app")
	if r := p.batch(t, body); r.status != 503 || r.header.Get("Retry-After") != "" {
		t.Fatalf("got %d", r.status)
	}
	p.rows(t, readings)
	p.rows(t, "SELECT status FROM raw_message", "stored")
	exec("GRANT INSERT ON reading TO vitalsink_app")
	p.sync(t, body, "record 0 inserted")
	p.rows(t, readings, "heart_rate 06-01 08:00 60 120")

	// Fails from the start.
	p.app.Close()
	for _, path := range []string{"POST /api/health-connect/batch", "GET /api/health-connect/state", "POST /api/health-connect/pair"} {
		method, address, _ := strings.Cut(path, " ")
		if r := p.call(t, method, address, []byte(`{"code":"AAAAA-AAAAA-AAAAA"}`), nil); r.status != 503 {
			t.Errorf("%s: got %d", path, r.status)
		}
	}
}

// spec: source-adapters/Adapters are off by default
func TestDisabledAdapter(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	if err := adapters.Mount(mux, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/version", "/api/health-connect/pair", "/api/health-connect/state", "/api/health-connect/batch"} {
		for _, method := range []string{"GET", "POST"} {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), method, path, nil))
			if w.Code != 404 {
				t.Errorf("%s %s: got %d", method, path, w.Code)
			}
		}
	}
}

// spec: android-ingest/Compatible with an unchanged app
func TestPairingLink(t *testing.T) {
	t.Parallel()
	for server, want := range map[string]string{
		"https://health.example.org/":     "healthlog-sync://pair?code=ABCDE-FGHJK-LMNPQ&server=https%3A%2F%2Fhealth.example.org",
		"health.example.org:8443":         "healthlog-sync://pair?code=ABCDE-FGHJK-LMNPQ&server=https%3A%2F%2Fhealth.example.org%3A8443",
		"http://health.example.org":       "",
		"https://user@health.example.org": "",
		"https://health.example.org?a=b":  "",
		"https://":                        "",
	} {
		got, err := healthlog.PairingLink(server, "ABCDE-FGHJK-LMNPQ")
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%s: got %q, %v", server, got, err)
		}
	}
}
