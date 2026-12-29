package readapi_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/adapters/generic"
	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/readapi"
	"github.com/heliopsy/vitalsink/internal/summary"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

// Everything here is invented.
type fixture struct {
	t                 *testing.T
	owner, app, admin *pgxpool.Pool
	mux               *http.ServeMux
	apps, devices     map[string]string // tokens per person
	tenants           map[string]string
}

func setup(t *testing.T) *fixture {
	t.Helper()
	d := testdb.New(t)
	f := &fixture{t: t, owner: testdb.Pool(t, d.OwnerURL), app: testdb.Pool(t, d.AppURL), admin: testdb.Pool(t, d.AdminURL),
		mux: http.NewServeMux(), apps: map[string]string{}, devices: map[string]string{}, tenants: map[string]string{}}
	in := &ingest.Ingester{Pool: f.app, Parsers: map[string]ingest.Parser{"generic": generic.Parser}}
	generic.Routes(f.mux, f.app, in)
	readapi.Routes(f.mux, f.app)
	ctx := t.Context()
	for _, name := range []string{"anna", "ben"} {
		if err := identity.CreateTenant(ctx, f.admin, name, "Europe/Berlin"); err != nil {
			t.Fatal(err)
		}
		id, err := identity.TenantID(ctx, f.admin, name)
		if err != nil {
			t.Fatal(err)
		}
		f.tenants[name] = id
		err = db.InTenant(ctx, f.app, id, func(tx pgx.Tx) error {
			f.apps[name], err = readapi.Create(ctx, tx, id, "test app", 0)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		code, err := identity.CreateCode(ctx, f.admin, name, "generic", "script")
		if err != nil {
			t.Fatal(err)
		}
		if f.devices[name], _, err = identity.Redeem(ctx, f.app, "generic", code); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

type answer struct {
	Status int
	Header http.Header
	Body   string
}

func (f *fixture) send(method, path, token, body string) answer {
	f.t.Helper()
	r := httptest.NewRequestWithContext(f.t.Context(), method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	return answer{w.Code, w.Header(), w.Body.String()}
}

// read asks the API as a person and decodes the answer into out.
func (f *fixture) read(person, path string, out any) answer {
	f.t.Helper()
	a := f.send(http.MethodGet, path, f.apps[person], "")
	if a.Status == http.StatusOK && out != nil {
		if err := json.Unmarshal([]byte(a.Body), out); err != nil {
			f.t.Fatalf("%s: %v", path, err)
		}
	}
	return a
}

// upload sends a generic message of a person and rebuilds the summaries.
func (f *fixture) upload(person, source string, parts ...string) {
	f.t.Helper()
	body := fmt.Sprintf(`{"format": "vitalsink-generic-1", "source": %q, %s}`, source, strings.Join(parts, ", "))
	if a := f.send(http.MethodPost, "/v1/generic/upload", f.devices[person], body); a.Status != http.StatusOK || !strings.Contains(a.Body, `"rejected":0`) {
		f.t.Fatalf("upload: %d %s", a.Status, a.Body)
	}
	if err := summary.Rebuild(f.t.Context(), f.app); err != nil {
		f.t.Fatal(err)
	}
}

func readings(items ...string) string { return `"readings": [` + strings.Join(items, ", ") + `]` }

func value(metric, unit string, v float64, start string) string {
	return fmt.Sprintf(`{"metric": %q, "unit": %q, "value": %g, "start": %q}`, metric, unit, v, start)
}

type reading struct {
	ID            string  `json:"id"`
	Metric        string  `json:"metric"`
	Unit          string  `json:"unit"`
	Start         string  `json:"start"`
	End           string  `json:"end"`
	OffsetMinutes *int    `json:"offset_minutes"`
	Day           string  `json:"day"`
	Value         float64 `json:"value"`
	SourceID      int64   `json:"source_id"`
}

type page struct {
	Readings []reading `json:"readings"`
	Days     []struct {
		Metric, Day string
	} `json:"days"`
	Deleted []string `json:"deleted"`
	Next    *string  `json:"next_cursor"`
	Change  string   `json:"change_cursor"`
}

// spec: read-api/Read only
func TestReadOnly(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.upload("anna", "Watch", readings(value("steps", "count", 5000, "2026-11-02T10:00:00+01:00")))
	f.upload("ben", "Watch", readings(value("steps", "count", 7000, "2026-11-02T10:00:00+01:00")))
	if a := f.send(http.MethodPost, "/v1/generic/upload", f.apps["anna"], `{"format": "vitalsink-generic-1", "source": "x"}`); a.Status != http.StatusUnauthorized {
		t.Errorf("an app token uploads: %d", a.Status)
	}
	if a := f.send(http.MethodGet, readapi.Base+"metrics", f.devices["anna"], ""); a.Status != http.StatusUnauthorized ||
		a.Header.Get("WWW-Authenticate") != "Bearer" || !strings.Contains(a.Body, `"error":"unauthorized"`) {
		t.Errorf("a device token reads: %d %s", a.Status, a.Body)
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		if a := f.send(method, readapi.Base+"days?from=2026-11-01&to=2026-11-03", f.apps["anna"], ""); a.Status != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d", method, a.Status)
		}
	}
	for person, want := range map[string]float64{"anna": 5000, "ben": 7000} {
		var got struct {
			Days []struct{ Value float64 } `json:"days"`
		}
		if a := f.read(person, readapi.Base+"days?from=2026-11-01&to=2026-11-03", &got); a.Status != http.StatusOK || len(got.Days) != 1 || got.Days[0].Value != want {
			t.Errorf("%s: %d %+v", person, a.Status, got)
		}
		var p page
		if f.read(person, readapi.Base+"readings?from=2026-11-01&to=2026-11-03", &p); len(p.Readings) != 1 || p.Readings[0].Value != want {
			t.Errorf("%s readings: %+v", person, p)
		}
	}
}

// spec: read-api/App tokens
func TestEndedToken(t *testing.T) {
	t.Parallel()
	f := setup(t)
	if a := f.read("anna", readapi.Base+"metrics", nil); a.Status != http.StatusOK {
		t.Fatalf("before: %d", a.Status)
	}
	if _, err := f.owner.Exec(t.Context(), "UPDATE app_token SET expires_at = now() - interval '1 second' WHERE tenant_id = $1", f.tenants["anna"]); err != nil {
		t.Fatal(err)
	}
	if a := f.read("anna", readapi.Base+"metrics", nil); a.Status != http.StatusUnauthorized {
		t.Errorf("an ended token: %d", a.Status)
	}
	for _, header := range []string{"", "Bearer", "Basic " + f.apps["ben"], "Bearer " + strings.ToLower(f.apps["ben"])} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, readapi.Base+"metrics", nil)
		r.Header.Set("Authorization", header)
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%.12q: %d", header, w.Code)
		}
	}
	var last *string
	if err := f.admin.QueryRow(t.Context(), "SELECT last_used_at::text FROM app_token WHERE tenant_id = $1", f.tenants["anna"]).Scan(&last); err != nil || last == nil {
		t.Errorf("the last use is not recorded: %v", err)
	}
}

// spec: read-api/Rate limit
func TestRateLimit(t *testing.T) {
	t.Parallel()
	f := setup(t)
	// The bucket refills while the requests run, so the limit shows a little after the burst.
	for i := range 3 * readapi.Burst {
		a := f.read("anna", readapi.Base+"metrics", nil)
		if i < readapi.Burst && a.Status != http.StatusOK {
			t.Fatalf("request %d: %d", i, a.Status)
		}
		if a.Status == http.StatusTooManyRequests {
			if a.Header.Get("Retry-After") != "1" || !strings.Contains(a.Body, "rate_limited") {
				t.Errorf("over the limit: %q %s", a.Header.Get("Retry-After"), a.Body)
			}
			break
		}
		if i == 3*readapi.Burst-1 {
			t.Fatal("no limit")
		}
	}
	if a := f.read("ben", readapi.Base+"metrics", nil); a.Status != http.StatusOK {
		t.Errorf("another token: %d", a.Status)
	}
}

// spec: read-api/Metrics
func TestMetrics(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.upload("anna", "Watch", readings(
		value("steps", "count", 100, "2026-11-02T10:00:00+01:00"), value("steps", "count", 200, "2026-11-05T10:00:00+01:00"),
		value("weight", "kg", 70.5, "2026-11-03T07:00:00+01:00")))
	var got struct {
		TimeZone string `json:"time_zone"`
		Metrics  []struct {
			Name, Unit, Kind string
			FirstDay         string `json:"first_day"`
			LastDay          string `json:"last_day"`
			Days             int
		}
	}
	f.read("anna", readapi.Base+"metrics", &got)
	if got.TimeZone != "Europe/Berlin" || len(got.Metrics) != 2 {
		t.Fatalf("%+v", got)
	}
	m := got.Metrics[0]
	if m.Name != "steps" || m.Unit != "count" || m.Kind != "total" || m.FirstDay != "2026-11-02" || m.LastDay != "2026-11-05" || m.Days != 2 {
		t.Errorf("steps: %+v", m)
	}
	if got.Metrics[1].Name != "weight" {
		t.Errorf("second: %+v", got.Metrics[1])
	}
	if a := f.read("anna", readapi.Base+"metrics?x=1", nil); a.Status != http.StatusBadRequest || !strings.Contains(a.Body, "unknown parameter") {
		t.Errorf("unknown parameter: %d", a.Status)
	}
	if a := f.read("anna", readapi.Base+"nothing", nil); a.Status != http.StatusNotFound || !strings.Contains(a.Body, "not_found") {
		t.Errorf("unknown address: %d", a.Status)
	}
}

// spec: read-api/Daily figures
func TestDays(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.upload("anna", "Phone", readings(value("steps", "count", 4000, "2026-11-02T10:00:00+01:00")))
	f.upload("anna", "Watch", readings(value("steps", "count", 5000, "2026-11-02T10:00:00+01:00"),
		value("heart_rate", "bpm", 60, "2026-11-02T10:00:00+01:00"), value("heart_rate", "bpm", 80, "2026-11-02T11:00:00+01:00")))
	type day struct {
		ID, Metric, Day, Unit, Kind string
		Value                       float64
		Aggregate                   string
		Min, Max                    *float64
		Count                       int
		Source                      struct {
			ID     int64
			Device string
		}
	}
	var got struct{ Days []day }
	if a := f.read("anna", readapi.Base+"days?from=2026-11-01&to=2026-11-30", &got); a.Status != http.StatusOK || len(got.Days) != 2 {
		t.Fatalf("%d %+v", a.Status, got)
	}
	hr, steps := got.Days[0], got.Days[1]
	if steps.ID != "steps:2026-11-02" || steps.Value != 4000 || steps.Aggregate != "sum" || steps.Min != nil || steps.Source.Device != "Phone" {
		t.Errorf("steps, the source known longest: %+v", steps)
	}
	if hr.Value != 70 || hr.Aggregate != "mean" || *hr.Min != 60 || *hr.Max != 80 || hr.Count != 2 || hr.Unit != "bpm" {
		t.Errorf("heart rate: %+v", hr)
	}
	if f.read("anna", readapi.Base+"days?from=2026-11-01&to=2026-11-30&metrics=heart_rate", &got); len(got.Days) != 1 {
		t.Errorf("one metric: %+v", got)
	}
	for query, want := range map[string]string{
		"from=2026-11-01":                            "to is missing",
		"from=2026-11-05&to=2026-11-01":              "must not be after",
		"from=2000-01-01&to=2026-11-01":              "at most",
		"from=2026-11-01&to=2026-11-02&metrics=nope": "unknown metric",
		"from=2026-11-01&to=2026-11-02&metrics=a,B":  "names separated",
		"from=yesterday&to=2026-11-02":               "must be a day",
	} {
		if a := f.read("anna", readapi.Base+"days?"+query, nil); a.Status != http.StatusBadRequest || !strings.Contains(a.Body, want) {
			t.Errorf("%s: %d %s", query, a.Status, a.Body)
		}
	}
}

// spec: read-api/Readings
func TestReadingPages(t *testing.T) {
	t.Parallel()
	f := setup(t)
	var watch, phone []string
	for i := range 25 {
		watch = append(watch, value("heart_rate", "bpm", float64(60+i), fmt.Sprintf("2026-11-%02dT%02d:%02d:00+01:00", 2+i%3, i%24, i)))
	}
	for i := range 5 {
		phone = append(phone, value("heart_rate", "bpm", 100, fmt.Sprintf("2026-11-02T%02d:30:00Z", i)))
	}
	f.upload("anna", "Watch", readings(watch...))
	f.upload("anna", "Phone", readings(phone...))
	seen := map[string]bool{}
	path := readapi.Base + "readings?from=2026-11-01&to=2026-11-30&limit=10"
	pages, change := 0, ""
	for {
		var p page
		if a := f.read("anna", path, &p); a.Status != http.StatusOK {
			t.Fatalf("page %d: %d %s", pages, a.Status, a.Body)
		}
		pages++
		if change != "" && p.Change != change {
			t.Error("the change cursor differs between pages")
		}
		change = p.Change
		for _, r := range p.Readings {
			if seen[r.ID] || r.Unit != "bpm" || r.Value == 100 || r.OffsetMinutes == nil || *r.OffsetMinutes != 60 || !strings.HasSuffix(r.Start, "Z") {
				t.Errorf("reading: %+v", r)
			}
			seen[r.ID] = true
		}
		if p.Next == nil {
			break
		}
		path = readapi.Base + "readings?from=2026-11-01&to=2026-11-30&limit=10&cursor=" + url.QueryEscape(*p.Next)
	}
	if len(seen) != 25 || pages != 3 {
		t.Errorf("%d readings in %d pages", len(seen), pages)
	}
	var p page
	f.read("anna", readapi.Base+"readings?from=2026-11-01&to=2026-11-30&limit=10", &p)
	if a := f.read("anna", readapi.Base+"readings?from=2026-11-01&to=2026-11-29&cursor="+url.QueryEscape(*p.Next), nil); a.Status != http.StatusBadRequest {
		t.Errorf("a cursor for another question: %d", a.Status)
	}
	if a := f.read("anna", readapi.Base+"readings?from=2026-11-01&to=2026-11-29&limit=0", nil); a.Status != http.StatusBadRequest {
		t.Errorf("limit 0: %d", a.Status)
	}
}

// spec: read-api/Changes
func TestChanges(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.upload("anna", "Watch", readings(value("weight", "kg", 70, "2026-11-02T07:00:00+01:00"),
		value("weight", "kg", 71, "2026-11-03T07:00:00+01:00"), value("steps", "count", 10, "2026-11-04T07:00:00+01:00")))
	f.upload("anna", "Scale", readings(value("weight", "kg", 69, "2026-11-02T07:05:00+01:00")))
	var full page
	f.read("anna", readapi.Base+"readings?from=2026-11-01&to=2026-11-30&metrics=weight", &full)
	if len(full.Readings) != 2 {
		t.Fatalf("first pull: %+v", full)
	}
	ids := map[string]string{}
	for _, r := range full.Readings {
		ids[r.Day] = r.ID
	}
	changes := func(cursor string) page {
		t.Helper()
		var p page
		if a := f.read("anna", readapi.Base+"readings?metrics=weight&changed_since="+url.QueryEscape(cursor), &p); a.Status != http.StatusOK {
			t.Fatalf("changes: %d %s", a.Status, a.Body)
		}
		return p
	}
	if p := changes(full.Change); len(p.Days) != 0 || len(p.Readings) != 0 || len(p.Deleted) != 0 || p.Change == "" {
		t.Errorf("nothing changed: %+v", p)
	}

	// A correction keeps the id.
	f.upload("anna", "Watch", readings(value("weight", "kg", 70.4, "2026-11-02T07:00:00+01:00")))
	p := changes(full.Change)
	if len(p.Days) != 1 || p.Days[0].Day != "2026-11-02" || len(p.Readings) != 1 || p.Readings[0].ID != ids["2026-11-02"] || p.Readings[0].Value != 70.4 {
		t.Errorf("correction: %+v", p)
	}
	// The other source of that day is listed, so a client that kept it would drop it.
	if len(p.Deleted) != 1 {
		t.Errorf("other source: %+v", p.Deleted)
	}

	// A deletion lists the id.
	before := p.Change
	f.upload("anna", "Watch", `"deletions": [{"type": "reading", "id": "weight@2026-11-03T06:00:00Z"}]`)
	p = changes(before)
	if len(p.Days) != 1 || p.Days[0].Day != "2026-11-03" || len(p.Readings) != 0 || !slices.Equal(p.Deleted, []string{ids["2026-11-03"]}) {
		t.Errorf("deletion: %+v", p)
	}

	// Another source first.
	before = p.Change
	var scale int64
	if err := f.admin.QueryRow(t.Context(), "SELECT id FROM source WHERE device = 'Scale'").Scan(&scale); err != nil {
		t.Fatal(err)
	}
	if err := summary.SetOrder(t.Context(), f.admin, "anna", "weight", []int64{scale}); err != nil {
		t.Fatal(err)
	}
	p = changes(before)
	if len(p.Days) != 1 || len(p.Readings) != 1 || p.Readings[0].Value != 69 || !slices.Equal(p.Deleted, []string{ids["2026-11-02"]}) {
		t.Errorf("new order: %+v", p)
	}

	// Pages hold whole days: 2 November with one reading, 3 November without, then 5 November.
	f.upload("anna", "Watch", readings(value("weight", "kg", 72, "2026-11-05T07:00:00+01:00")))
	var first, second page
	f.read("anna", readapi.Base+"readings?limit=1&changed_since="+url.QueryEscape(full.Change), &first)
	if first.Next == nil || len(first.Days) != 2 || len(first.Readings) != 1 || first.Change == full.Change {
		t.Fatalf("first page: %+v", first)
	}
	f.read("anna", readapi.Base+"readings?limit=1&changed_since="+url.QueryEscape(full.Change)+"&cursor="+url.QueryEscape(*first.Next), &second)
	if second.Next != nil || len(second.Days) != 1 || second.Days[0].Day != "2026-11-05" || second.Change != first.Change {
		t.Errorf("second page: %+v", second)
	}

	// A cursor of another database.
	raw, _ := base64.RawURLEncoding.DecodeString(full.Change)
	var mark map[string]any
	if err := json.Unmarshal(raw, &mark); err != nil {
		t.Fatal(err)
	}
	system := mark["s"]
	mark["s"] = "1"
	b, _ := json.Marshal(mark)
	if a := f.read("anna", readapi.Base+"readings?changed_since="+base64.RawURLEncoding.EncodeToString(b), nil); a.Status != http.StatusGone || !strings.Contains(a.Body, "cursor_expired") {
		t.Errorf("another database: %d %s", a.Status, a.Body)
	}
	mark["s"], mark["x"] = system, "nonsense"
	b, _ = json.Marshal(mark)
	if a := f.read("anna", readapi.Base+"readings?changed_since="+base64.RawURLEncoding.EncodeToString(b), nil); a.Status != http.StatusBadRequest {
		t.Errorf("a broken cursor: %d %s", a.Status, a.Body)
	}
	if a := f.read("anna", readapi.Base+"readings?changed_since=x&from=2026-11-01", nil); a.Status != http.StatusBadRequest {
		t.Errorf("both: %d", a.Status)
	}
	// Ben sees none of it.
	var ben page
	if f.read("ben", readapi.Base+"readings?changed_since="+url.QueryEscape(full.Change), &ben); len(ben.Days) != 0 {
		t.Errorf("ben: %+v", ben)
	}
}

// spec: read-api/Sleep and workouts
func TestSessions(t *testing.T) {
	t.Parallel()
	f := setup(t)
	night := func(id, start, end string) string {
		return fmt.Sprintf(`{"id": %q, "start": %q, "end": %q, "stages": [{"stage": "deep", "start": %q, "end": %q}]}`, id, start, end, start, end)
	}
	f.upload("anna", "Watch", `"sleep": [`+night("n1", "2026-11-01T23:00:00+01:00", "2026-11-02T07:00:00+01:00")+`]`,
		`"workouts": [{"id": "w1", "activity": "running", "start": "2026-11-02T18:00:00+01:00", "end": "2026-11-02T18:30:00+01:00",
			"details": {"totals": {"distance_m": 5000}, "curve": [{"t": 0, "hr": 120}, {"t": 10, "hr": 130}]}}]`)
	f.upload("anna", "Ring", `"sleep": [`+night("n1", "2026-11-01T23:10:00+01:00", "2026-11-02T06:50:00+01:00")+`]`)
	type session struct {
		ID, Kind, Activity, Day string
		Shown                   bool
		Source                  struct{ Device string }
		Totals                  map[string]float64
		StageMinutes            map[string]float64 `json:"stage_minutes"`
		Stages                  []struct{ Stage string }
		Curve                   []map[string]float64
	}
	var got struct{ Sessions []session }
	if a := f.read("anna", readapi.Base+"sessions?from=2026-11-02&to=2026-11-02", &got); a.Status != http.StatusOK || len(got.Sessions) != 3 {
		t.Fatalf("%d %+v", a.Status, got)
	}
	shown := map[string]bool{}
	for _, s := range got.Sessions {
		if s.Curve != nil || s.Stages != nil {
			t.Errorf("curve or stages without asking: %+v", s)
		}
		if s.Shown {
			shown[s.Kind+" "+s.Source.Device] = true
		}
	}
	if len(shown) != 2 || !shown["sleep Watch"] || !shown["workout Watch"] {
		t.Errorf("shown: %v", shown)
	}
	if f.read("anna", readapi.Base+"sessions?from=2026-11-02&to=2026-11-02&kind=workout&include=curve", &got); len(got.Sessions) != 1 ||
		len(got.Sessions[0].Curve) != 2 || got.Sessions[0].Totals["distance_m"] != 5000 || got.Sessions[0].Activity != "running" {
		t.Errorf("workout with curve: %+v", got)
	}
	if f.read("anna", readapi.Base+"sessions?from=2026-11-02&to=2026-11-02&kind=sleep&include=curve", &got); len(got.Sessions) != 2 ||
		len(got.Sessions[0].Stages) != 1 || got.Sessions[0].StageMinutes["deep"] == 0 {
		t.Errorf("sleep with stages: %+v", got)
	}
	if a := f.read("anna", readapi.Base+"sessions?from=2026-01-01&to=2026-11-02&include=curve", nil); a.Status != http.StatusBadRequest {
		t.Errorf("curves of a year: %d", a.Status)
	}
	if a := f.read("anna", readapi.Base+"sessions?from=2026-11-01&to=2026-11-02&kind=nap", nil); a.Status != http.StatusBadRequest {
		t.Errorf("kind nap: %d", a.Status)
	}
}

// spec: read-api/Insights
func TestInsights(t *testing.T) {
	t.Parallel()
	f := setup(t)
	for _, row := range [][3]string{
		{"unusual_days", "heart_rate", `{"value": 90, "median": 60, "score": 4.1, "direction": "high", "days": 90, "window": 90}`},
		{"normal_range", "heart_rate", `{"median": 60}`},
	} {
		if _, err := f.owner.Exec(t.Context(), "INSERT INTO insight VALUES ($1, $2, $3, '2026-11-02', 1, $4)", f.tenants["anna"], row[0], row[1], row[2]); err != nil {
			t.Fatal(err)
		}
	}
	var got struct {
		Insights []struct {
			ID, Name, Subject, Day string
			Result                 map[string]any
		}
	}
	if f.read("anna", readapi.Base+"insights?from=2026-11-01&to=2026-11-30", &got); len(got.Insights) != 2 {
		t.Errorf("all: %+v", got)
	}
	f.read("anna", readapi.Base+"insights?from=2026-11-01&to=2026-11-30&names=unusual_days", &got)
	if len(got.Insights) != 1 || got.Insights[0].ID != "unusual_days:heart_rate:2026-11-02" || got.Insights[0].Result["direction"] != "high" {
		t.Errorf("unusual days: %+v", got)
	}
	if f.read("ben", readapi.Base+"insights?from=2026-11-01&to=2026-11-30", &got); len(got.Insights) != 0 {
		t.Errorf("ben: %+v", got)
	}
}
