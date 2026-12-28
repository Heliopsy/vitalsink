package garmin

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/muktihari/fit/encoder"
	"github.com/muktihari/fit/profile/filedef"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"

	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

const (
	keyA = "synthetic-key-a"
	keyB = "synthetic-key-b"
)

// fake stands in for Garmin below the HTTP client, so that the real addresses are used.
type fake struct {
	t *testing.T

	mu       sync.Mutex
	keys     map[string]bool
	bodies   map[string]string // by path and query. Anything else has no data, status 204
	statuses map[string]int    // by the start of the path
	header   http.Header
	asked    []string
	at       []time.Time
	hook     func(path string)
	other    func(path string) string // for all that has no body
}

func (f *fake) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Scheme != "https" || r.URL.Host != "personal.connectapi.garmin.com" {
		f.t.Errorf("request to %s://%s", r.URL.Scheme, r.URL.Host)
	}
	path := r.URL.RequestURI()
	f.asked, f.at = append(f.asked, path), append(f.at, time.Now())
	if f.hook != nil {
		f.hook(path)
	}
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	status, body := http.StatusNoContent, ""
	kind, secret, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if path == tokenPath {
		status = http.StatusUnauthorized
		if r.Method == http.MethodPost && kind == "ApiKey" && f.keys[secret] {
			status, body = http.StatusOK, bearerFor(secret)
		}
	} else if key, ok := keyOf(secret); kind != "Bearer" || !ok || !f.keys[key] {
		status = http.StatusUnauthorized
	} else if b, ok := f.bodies[path]; ok {
		status, body = http.StatusOK, b
	} else if f.other != nil {
		status, body = http.StatusOK, f.other(path)
	}
	for prefix, s := range f.statuses {
		if strings.HasPrefix(path, prefix) {
			status, body = s, "an error text that must not be logged"
		}
	}
	h := f.header.Clone()
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func bearerFor(key string) string {
	claims := fmt.Sprintf(`{"exp":%d}`, time.Now().Add(24*time.Hour).Unix())
	return "h." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + "." + base64.RawURLEncoding.EncodeToString([]byte(key))
}

func keyOf(bearer string) (string, bool) {
	parts := strings.Split(bearer, ".")
	if len(parts) != 3 {
		return "", false
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[2])
	return string(b), err == nil
}

// set changes the fake between runs.
func (f *fake) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

func (f *fake) reset() {
	f.set(func() { f.asked, f.at = nil, nil })
}

func (f *fake) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.asked {
		if strings.HasPrefix(p, prefix) {
			n++
		}
	}
	return n
}

type world struct {
	*fake
	admin, app, owner *pgxpool.Pool
	service           *Service
	box               *Box
	logs              *bytes.Buffer
}

// setup is not for parallel tests, because it replaces the transport and the logger.
func setup(t *testing.T) *world {
	t.Helper()
	d := testdb.New(t)
	w := &world{fake: &fake{t: t, keys: map[string]bool{keyA: true, keyB: true}, bodies: map[string]string{}, statuses: map[string]int{}},
		admin: testdb.Pool(t, d.AdminURL), app: testdb.Pool(t, d.AppURL), owner: testdb.Pool(t, d.OwnerURL), logs: &bytes.Buffer{}}
	transport, logger, oldGap := http.DefaultTransport, slog.Default(), gap
	http.DefaultTransport, gap = w.fake, 0
	slog.SetDefault(slog.New(slog.NewTextHandler(w.logs, nil)))
	t.Cleanup(func() { http.DefaultTransport, gap = transport, oldGap; slog.SetDefault(logger) })
	var err error
	if w.box, err = NewBox(strings.Repeat("ab", 32)); err != nil {
		t.Fatal(err)
	}
	w.restart()
	return w
}

// restart forgets everything that is only in memory.
func (w *world) restart() {
	w.service = New(&ingest.Ingester{Pool: w.app, Parsers: map[string]ingest.Parser{Name: Parser}}, w.box)
}

func (w *world) connect(t *testing.T, name, key string) {
	t.Helper()
	if _, err := w.admin.Exec(t.Context(), "INSERT INTO tenant (name) VALUES ($1) ON CONFLICT DO NOTHING", name); err != nil {
		t.Fatal(err)
	}
	if _, err := Connect(t.Context(), w.admin, w.box, name, key, time.Now().AddDate(0, 6, 0)); err != nil {
		t.Fatal(err)
	}
}

func (w *world) sync(t *testing.T) {
	t.Helper()
	w.exec(t, "UPDATE garmin_account SET next_sync_at = now()")
	if err := w.service.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (w *world) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := w.admin.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// want compares the single text that sql returns.
func (w *world) want(t *testing.T, want, sql string, args ...any) {
	t.Helper()
	var got string
	if err := w.admin.QueryRow(t.Context(), "SELECT coalesce(("+sql+")::text, 'null')", args...).Scan(&got); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	if got != want {
		t.Errorf("%s: got %s, want %s", sql, got, want)
	}
}

// day is a date relative to today, in UTC like the test tenants.
func day(ago int) string { return time.Now().UTC().AddDate(0, 0, -ago).Format(time.DateOnly) }

func heartRatePath(ago int) string {
	return "/wellness-service/wellness/dailyHeartRate?date=" + day(ago)
}

func heartRateBody(ago, bpm int) string {
	start, _ := time.Parse(time.DateOnly, day(ago))
	return fmt.Sprintf(`{"calendarDate":%q,"startTimestampGMT":"%sT00:00:00.0","startTimestampLocal":"%sT00:00:00.0",
		"endTimestampGMT":"%sT23:59:00.0","endTimestampLocal":"%sT23:59:00.0","restingHeartRate":51,
		"heartRateValueDescriptors":[{"key":"timestamp","index":0},{"key":"heartrate","index":1}],
		"heartRateValues":[[%d,%d],[%d,null]]}`, day(ago), day(ago), day(ago), day(ago), day(ago),
		start.Add(time.Hour).UnixMilli(), bpm, start.Add(2*time.Hour).UnixMilli())
}

func activitiesPath(from, to int) string {
	return fmt.Sprintf("/activitylist-service/activities/search/activities?endDate=%s&limit=100&start=0&startDate=%s", day(to), day(from))
}

func activityBody(id, ago int, distance float64) string {
	return fmt.Sprintf(`[{"activityId":%d,"startTimeGMT":"%s 08:00:00","startTimeLocal":"%s 10:00:00","endTimeGMT":"%s 08:30:00",
		"activityType":{"typeKey":"running"},"distance":%g,"calories":300,"averageHR":140,"maxHR":165,"elevationGain":42}]`,
		id, day(ago), day(ago), day(ago), distance)
}

func filePath(id int) string { return fmt.Sprintf("/download-service/files/activity/%d", id) }

// fitFile has two points, one second apart, the second one without a position.
func fitFile(t *testing.T, start time.Time) []byte {
	t.Helper()
	a := filedef.NewActivity()
	a.FileId.SetType(typedef.FileActivity).SetTimeCreated(start).SetManufacturer(typedef.ManufacturerDevelopment)
	a.Records = append(a.Records,
		mesgdef.NewRecord(nil).SetTimestamp(start).SetHeartRate(120).SetSpeedScaled(2.5).SetPower(200).SetCadence(85).
			SetPositionLatDegrees(1.25).SetPositionLongDegrees(-2.5).SetAltitudeScaled(100),
		mesgdef.NewRecord(nil).SetTimestamp(start.Add(time.Second)).SetHeartRate(121))
	a.Sessions = append(a.Sessions, mesgdef.NewSession(nil).SetTimestamp(start.Add(time.Second)).SetStartTime(start).SetSport(typedef.SportRunning))
	fit := a.ToFIT(nil)
	var b bytes.Buffer
	if err := encoder.New(&b).Encode(&fit); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func zipped(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	f, err := z.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
