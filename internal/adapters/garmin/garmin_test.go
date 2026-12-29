package garmin

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/ingest"
)

// spec: garmin-sync/Private key entry
func TestKeyIsCheckedAndEncrypted(t *testing.T) {
	w := setup(t)
	w.exec(t, "INSERT INTO tenant (name) VALUES ('anna'), ('ben')")
	soon := time.Now().AddDate(0, 1, 0)
	try := func(key string, expires time.Time) error {
		_, err := Connect(t.Context(), w.admin, w.box, "anna", key, expires)
		if err != nil && key != "" && strings.Contains(err.Error(), key) {
			t.Error("the error contains the key")
		}
		return err
	}
	if err := try("synthetic-wrong", soon); !errors.Is(err, ErrKeyRejected) {
		t.Errorf("wrong key: %v", err)
	}
	for _, bad := range []error{try("", soon), try("two\nlines", soon), try(keyA, time.Now().AddDate(0, 0, -1)), try(keyA, time.Now().AddDate(3, 0, 0))} {
		if bad == nil {
			t.Error("accepted an invalid key or date")
		}
	}
	w.set(func() { w.statuses[tokenPath] = 503 })
	if err := try(keyA, soon); err == nil || errors.Is(err, ErrKeyRejected) {
		t.Errorf("garmin down: %v", err)
	}
	w.set(func() { delete(w.statuses, tokenPath) })
	w.want(t, "0", "SELECT count(*) FROM garmin_account")
	w.want(t, "0", "SELECT count(tenant_id) FROM garmin_key")

	if err := try("  "+keyA+"\n", soon); err != nil {
		t.Fatal(err)
	}
	if _, err := w.admin.Exec(t.Context(), "SELECT sealed FROM garmin_key"); err == nil {
		t.Error("the operator role can read the encrypted key")
	}
	var id string
	if err := w.admin.QueryRow(t.Context(), "SELECT id::text FROM tenant WHERE name = 'anna'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	a, err := w.service.load(t.Context(), id)
	if err != nil || a.key != keyA {
		t.Errorf("stored key does not open: %v", err)
	}
	sealed := w.box.seal(id, keyA)
	if strings.Contains(string(sealed), keyA) {
		t.Error("not encrypted")
	}
	if _, err := w.box.open("another tenant", sealed); err == nil {
		t.Error("opens for another tenant")
	}
	for _, secret := range []string{"", "abcd", strings.Repeat("zz", 32)} {
		if _, err := NewBox(secret); err == nil {
			t.Errorf("accepted a secret with %d digits", len(secret))
		}
	}
	if err := Disconnect(t.Context(), w.admin, "anna"); err != nil {
		t.Fatal(err)
	}
	w.want(t, "0", "SELECT count(tenant_id) FROM garmin_key")
	if err := Disconnect(t.Context(), w.admin, "anna"); err == nil {
		t.Error("disconnected twice")
	}
}

// spec: garmin-sync/Private key entry
func TestLogsHoldNoSecrets(t *testing.T) {
	w := setup(t)
	w.connect(t, "anna", keyA)
	w.bodies[heartRatePath(1)] = "not JSON, 18818818 bpm"
	w.sync(t)
	w.set(func() { w.statuses["/hrv-service"] = 500 })
	w.sync(t)
	w.set(func() { w.keys[keyA] = false })
	w.sync(t)
	logs := w.logs.String()
	for _, want := range []string{"cannot be parsed", "hrv_http_500", "key_rejected"} {
		if !strings.Contains(logs, want) {
			t.Errorf("no word about %s", want)
		}
	}
	for _, secret := range []string{keyA, strings.Split(bearerFor(keyA), ".")[2], "18818818", "must not be logged"} {
		if strings.Contains(logs, secret) {
			t.Errorf("the log contains %q", secret)
		}
	}
}

// spec: garmin-sync/Automatic sync
func TestLateDataAndCorrections(t *testing.T) {
	w := setup(t)
	w.connect(t, "anna", keyA)
	w.sync(t)
	w.want(t, "0", "SELECT count(*) FROM reading")
	w.want(t, "true", "SELECT last_success_at IS NOT NULL AND last_error IS NULL AND next_sync_at BETWEEN now() + interval '50 min' AND now() + interval '1 hour' FROM garmin_account")
	for ago := range againDays + 1 {
		if w.count(heartRatePath(ago)) != 1 {
			t.Errorf("day %d ago was not asked for once", ago)
		}
	}

	w.reset()
	if err := w.service.Sync(t.Context()); err != nil || w.count("/") != 0 {
		t.Errorf("not due, but sent %d requests, %v", w.count("/"), err)
	}

	const values = "SELECT string_agg(value::text, ',' ORDER BY value) FROM reading r JOIN metric m ON m.id = metric_id WHERE name = 'heart_rate' AND deleted_at IS NULL"
	w.set(func() { w.bodies[heartRatePath(1)] = heartRateBody(1, 70) })
	w.sync(t)
	w.want(t, "70", values)
	w.sync(t)
	w.want(t, "1", "SELECT count(*) FROM raw_message") // unchanged, so not stored again
	w.set(func() { w.bodies[heartRatePath(1)] = heartRateBody(1, 72) })
	w.sync(t)
	w.want(t, "72", values)
	w.want(t, "2", "SELECT count(*) FROM raw_message")

	var id string
	if err := w.admin.QueryRow(t.Context(), "SELECT id::text FROM tenant").Scan(&id); err != nil {
		t.Fatal(err)
	}
	const all = "SELECT md5(string_agg(concat(metric_id, start_at, value, record_id, record_version, deleted_at IS NULL), ',' ORDER BY metric_id, start_at)) FROM reading"
	var before string
	if err := w.admin.QueryRow(t.Context(), all).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if done, err := w.service.in.Replay(t.Context(), id, ingest.Filter{}); err != nil || done.Parsed != 2 {
		t.Fatalf("%+v, %v", done, err)
	}
	w.want(t, before, all)
}

// spec: garmin-sync/Garmin data types
func TestDataTypesAreIndependent(t *testing.T) {
	w := setup(t)
	w.connect(t, "anna", keyA)
	w.bodies[heartRatePath(0)] = heartRateBody(0, 65)
	w.bodies["/usersummary-service/usersummary/daily?calendarDate="+day(1)] = `{"calendarDate":"` + day(1) + `","includesWellnessData":true,
		"wellnessStartTimeGmt":"` + day(1) + `T00:00:00.0","wellnessStartTimeLocal":"` + day(1) + `T00:00:00.0","wellnessEndTimeGmt":"` + day(1) + `T23:59:00.0",
		"totalSteps":8000,"totalDistanceMeters":6100,"floorsAscended":7.0,"activeKilocalories":410,"bmrKilocalories":1700,"totalKilocalories":2110,
		"moderateIntensityMinutes":12,"vigorousIntensityMinutes":20,"averageStressLevel":-1}`
	w.bodies["/sleep-service/sleep/dailySleep?date="+day(1)] = `{"calendarDate":"` + day(1) + `","sleepStartTimestampGMT":"` + day(2) + `T22:00:00.0",
		"sleepEndTimestampGMT":"` + day(1) + `T06:00:00.0","sleepEndTimestampLocal":"` + day(1) + `T08:00:00.0","sleepTimeSeconds":27000,"awakeSleepSeconds":1800,
		"averageSpO2Value":96,"sleepScores":{"overall":{"value":81}}}`
	w.bodies["/hrv-service/hrv/"+day(1)] = `{"hrvSummary":{"calendarDate":"` + day(1) + `","lastNightAvg":44},"hrvReadings":[
		{"hrvValue":43,"readingTimeGMT":"` + day(1) + `T01:00:00.0","readingTimeLocal":"` + day(1) + `T03:00:00.0"},
		{"hrvValue":45,"readingTimeGMT":"` + day(1) + `T01:05:00.0","readingTimeLocal":"` + day(1) + `T03:05:00.0"}]}`
	weight := "/weight-service/weight/range/" + day(3) + "/" + day(0) + "?includeAll=true"
	// No scale: the answer is 404 for one tenant and empty in general.
	w.statuses["/weight-service"] = 404
	w.sync(t)
	w.want(t, "null", "SELECT last_error FROM garmin_account")
	w.want(t, "active_energy=410 distance=6100 floors=7 heart_rate=65 hrv_rmssd=43 hrv_rmssd=45 moderate_activity=12 oxygen_saturation=96 "+
		"resting_energy=1700 resting_heart_rate=51 sleep_score=81 steps=8000 total_energy=2110 vigorous_activity=20",
		"SELECT string_agg(name || '=' || value, ' ' ORDER BY name, value) FROM reading JOIN metric m ON m.id = metric_id")
	w.want(t, `{"totals": {"awake_s": 1800, "asleep_s": 27000}}`, "SELECT details FROM session WHERE kind = 'sleep' AND offset_minutes = 120")

	// One broken kind does not hold up the others, but the sync counts as failed.
	w.set(func() { w.statuses["/sleep-service"] = 500; delete(w.statuses, "/weight-service") })
	w.bodies[weight] = `{"dailyWeightSummaries":[{"summaryDate":"` + day(1) + `","allWeightMetrics":[
		{"timestampGMT":` + stampOf(day(1)) + `,"weight":72500.0,"bodyFat":18.5,"boneMass":3100}]}]}`
	w.exec(t, "UPDATE garmin_account SET last_success_at = now() - interval '1 hour'")
	// Just after midnight, an hour ago was yesterday, and the sync asks for one day more.
	w.bodies["/weight-service/weight/range/"+day(4)+"/"+day(0)+"?includeAll=true"] = w.bodies[weight]
	w.sync(t)
	w.want(t, "body_fat=18.5 bone_mass=3.1 weight=72.5", `SELECT string_agg(name || '=' || value, ' ' ORDER BY name) FROM reading
		JOIN metric m ON m.id = metric_id WHERE name ~ 'weight|body_fat|bone'`)
	w.want(t, "sleep_http_500", "SELECT last_error FROM garmin_account WHERE last_success_at < now() - interval '50 min'")
	// Refused for good: noted, but the sync goes on.
	w.set(func() { w.statuses["/sleep-service"] = 403 })
	w.sync(t)
	w.want(t, "sleep_http_403", "SELECT last_error FROM garmin_account WHERE last_success_at > now() - interval '1 min' AND NOT paused")
}

func stampOf(day string) string {
	at, _ := time.Parse(time.DateOnly, day)
	return itoa(at.Add(7 * time.Hour).UnixMilli())
}

// spec: garmin-sync/Activity detail
func TestActivityFiles(t *testing.T) {
	w := setup(t)
	w.connect(t, "anna", keyA)
	start, _ := time.Parse(time.DateOnly, day(1))
	start = start.Add(8 * time.Hour)
	file := zipped(t, "1.fit", fitFile(t, start))
	list := activitiesPath(3, 0)
	w.bodies[list] = activityBody(1, 1, 5000)
	w.statuses[filePath(1)] = 500 // the file comes later
	w.sync(t)
	const curveLength = "SELECT jsonb_array_length(details->'curve') FROM session WHERE deleted_at IS NULL"
	const totals = `{"avg_hr": 140, "max_hr": 165, "distance_m": 5000, "energy_kcal": 300, "elevation_gain_m": 42}`
	w.want(t, totals, "SELECT details->'totals' FROM session")
	w.want(t, "null", curveLength)

	w.set(func() { delete(w.statuses, filePath(1)); w.bodies[filePath(1)] = string(file) })
	w.sync(t)
	w.want(t, "running 120 08:00:00 08:30:00", `SELECT concat_ws(' ', activity, offset_minutes, (start_at AT TIME ZONE 'UTC')::time, (end_at AT TIME ZONE 'UTC')::time)
		FROM session WHERE kind = 'workout'`)
	w.want(t, `[{"t": 0, "hr": 120, "alt": 100, "lat": 1.25, "lon": -2.5, "power": 200, "speed": 2.5, "cadence": 170}, {"t": 1, "hr": 121}]`,
		"SELECT details->'curve' FROM session")
	w.want(t, totals, "SELECT details->'totals' FROM session")
	w.want(t, "true", "SELECT bool_or(position($1::bytea IN body) > 0) FROM raw_message WHERE kind = 'activity'", file)
	w.reset()
	w.sync(t)
	if n := w.count("/download-service"); n != 0 {
		t.Errorf("downloaded a known file %d times", n)
	}

	// An edit in Garmin Connect while the file is not available must not cost the curve.
	w.set(func() { w.bodies[list] = activityBody(1, 1, 5100); w.statuses[filePath(1)] = 500 })
	w.sync(t)
	w.want(t, "2", curveLength)
	w.set(func() { delete(w.statuses, filePath(1)) })
	w.sync(t)
	w.want(t, "5100 2", "SELECT concat_ws(' ', details->'totals'->>'distance_m', jsonb_array_length(details->'curve')) FROM session")
	w.want(t, "1", "SELECT count(*) FROM session")
}

// spec: garmin-sync/Activity detail
func TestUnreadableActivityFile(t *testing.T) {
	good := fitFile(t, time.Date(2026, 3, 10, 8, 0, 0, 0, time.UTC))
	for name, file := range map[string][]byte{
		"cut off":     zipped(t, "1.fit", good[:len(good)-9]),
		"garbage":     []byte("synthetic garbage"),
		"broken zip":  []byte("PK\x03\x04 synthetic"),
		"other files": zipped(t, "1.gpx", []byte("<gpx/>")),
	} {
		w := setup(t)
		w.connect(t, "anna", keyA)
		w.bodies[activitiesPath(3, 0)] = activityBody(7, 1, 5000)
		w.bodies[filePath(7)] = string(file)
		w.sync(t)
		w.want(t, "5000", "SELECT details->'totals'->'distance_m' FROM session WHERE NOT details ? 'curve'")
		w.want(t, "1", "SELECT count(*) FROM raw_message WHERE kind = 'activity' AND status = 'parsed' AND unknown IS NOT NULL AND position($1::bytea IN body) > 0", file)
		w.want(t, "null", "SELECT last_error FROM garmin_account")
		if t.Failed() {
			t.Fatal(name)
		}
	}
}

// spec: garmin-sync/Polite history import
func TestImportContinuesAfterRestart(t *testing.T) {
	w := setup(t)
	w.connect(t, "anna", keyA)
	w.connect(t, "ben", keyB)
	for _, ago := range []int{5, 20, 40} {
		w.bodies[heartRatePath(ago)] = heartRateBody(ago, 60)
	}
	// Stop in the middle of the third week.
	ctx, cancel := context.WithCancel(t.Context())
	w.hook = func(path string) {
		if path == heartRatePath(20) {
			cancel()
		}
	}
	if err := w.service.Import(ctx); err == nil {
		t.Fatal("not stopped")
	}
	w.want(t, day(3+14), "SELECT max(imported_from) FROM garmin_account")
	w.want(t, "true", "SELECT bool_and(last_error IS NULL AND NOT import_done) FROM garmin_account")

	w.set(func() { w.hook = nil })
	w.reset()
	w.restart()
	if err := w.service.Import(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := w.count(heartRatePath(5)); n != 0 {
		t.Errorf("started over: asked %d times for the first week", n)
	}
	// Both tenants have three days with one value and one resting heart rate each.
	w.want(t, "12", "SELECT count(*) FROM reading")
	w.want(t, "true", "SELECT bool_and(import_done) FROM garmin_account")
	w.reset()
	if err := w.service.Import(t.Context()); err != nil || w.count("/") != 0 {
		t.Errorf("a finished import sent %d requests, %v", w.count("/"), err)
	}
}

// spec: garmin-sync/Polite history import
func TestImportGivesUpOnABrokenWeek(t *testing.T) {
	w := setup(t)
	w.connect(t, "anna", keyA)
	w.exec(t, "UPDATE garmin_account SET import_until = imported_from - 14")
	w.statuses[heartRatePath(6)] = 500
	for try := range maxImportTries {
		w.want(t, "false", "SELECT import_done FROM garmin_account")
		w.want(t, itoa(int64(try)), "SELECT import_tries FROM garmin_account")
		w.exec(t, "UPDATE garmin_account SET import_next_at = now()")
		if err := w.service.Import(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	w.want(t, "true", "SELECT import_done AND imported_from = import_until FROM garmin_account")
}

// spec: garmin-sync/Polite history import
func TestPaceIsShared(t *testing.T) {
	w := setup(t)
	gap = 60 * time.Millisecond
	w.connect(t, "anna", keyA)
	w.exec(t, "UPDATE garmin_account SET import_until = imported_from - 3")
	w.reset()
	other := New(w.service.in, w.box) // like a second copy of the service
	var wg sync.WaitGroup
	wg.Go(func() {
		if err := w.service.Sync(t.Context()); err != nil {
			t.Error(err)
		}
	})
	wg.Go(func() {
		if err := other.Import(t.Context()); err != nil {
			t.Error(err)
		}
	})
	wg.Wait()
	if len(w.at) < 30 {
		t.Fatalf("only %d requests", len(w.at))
	}
	if took, least := w.at[len(w.at)-1].Sub(w.at[0]), time.Duration(len(w.at)-2)*gap; took < least {
		t.Errorf("%d requests in %v, want at least %v", len(w.at), took, least)
	}
}

// spec: garmin-sync/Polite history import
func TestRateLimit(t *testing.T) {
	w := setup(t)
	w.connect(t, "anna", keyA)
	w.connect(t, "ben", keyB)
	w.reset()
	w.set(func() {
		w.statuses["/activitylist-service"] = 429
		w.header = http.Header{"Retry-After": {"1800"}}
	})
	if err := errors.Join(w.service.Import(t.Context()), w.service.Sync(t.Context())); err != nil {
		t.Fatal(err)
	}
	if n := w.count("/activitylist-service"); n != 1 {
		t.Errorf("%d requests although garmin asked to wait", n)
	}
	w.want(t, "2", `SELECT count(*) FROM garmin_account WHERE last_error ~ 'rate_limited' AND NOT paused
		AND import_next_at > now() + interval '29 min' AND next_sync_at > now() + interval '29 min'`)

	// A short wait happens within the run. Without a header it starts with a minute.
	w.exec(t, "UPDATE garmin_pace SET next_at = now(), refusals = 0")
	w.set(func() {
		w.header = http.Header{"Retry-After": {"1"}}
		w.hook = func(path string) {
			if w.header != nil && strings.HasPrefix(path, "/activitylist-service") {
				w.hook = func(string) { delete(w.statuses, "/activitylist-service") }
			}
		}
	})
	w.reset()
	w.sync(t)
	w.want(t, "2", "SELECT count(*) FROM garmin_account WHERE last_success_at IS NOT NULL")
	w.want(t, "0", "SELECT refusals FROM garmin_pace")
	for _, want := range []time.Duration{time.Minute, 2 * time.Minute} {
		until, err := w.service.client.slowDown(t.Context(), "")
		if left := time.Until(until); err != nil || left < want-5*time.Second || left > want+5*time.Second {
			t.Errorf("waits %v, want %v, %v", left, want, err)
		}
	}
}

// spec: garmin-sync/Key expiry warning
func TestExpiredKeyPausesAndANewOneResumes(t *testing.T) {
	w := setup(t)
	w.bodies[heartRatePath(0)] = heartRateBody(0, 60)
	w.connect(t, "anna", keyA)
	w.sync(t)
	w.exec(t, "UPDATE garmin_account SET key_expires_at = now() - interval '1 hour', last_success_at = now() - interval '6 days', import_done = true")
	w.set(func() { w.keys[keyA] = false })
	w.restart()
	w.sync(t)
	w.want(t, "key_expired", "SELECT last_error FROM garmin_account WHERE paused AND last_success_at IS NOT NULL")
	w.want(t, "2", "SELECT count(*) FROM reading WHERE deleted_at IS NULL")
	w.reset()
	w.sync(t)
	if n := w.count("/"); n != 0 {
		t.Errorf("a paused tenant caused %d requests", n)
	}

	w.connect(t, "anna", keyB)
	w.reset()
	w.sync(t)
	if w.count(heartRatePath(9)) != 1 || w.count(heartRatePath(10)) != 0 {
		t.Error("did not continue three days before the last success")
	}
	w.want(t, "true", "SELECT NOT paused AND import_done AND last_error IS NULL FROM garmin_account")

	// A long break goes to the import, which stops where the data continues.
	w.exec(t, "UPDATE garmin_account SET last_success_at = now() - interval '30 days'")
	w.reset()
	w.sync(t)
	if w.count(heartRatePath(maxSyncDays)) != 1 || w.count(heartRatePath(maxSyncDays+1)) != 0 {
		t.Error("the sync is not limited")
	}
	if err := w.service.Import(t.Context()); err != nil {
		t.Fatal(err)
	}
	if w.count(heartRatePath(maxSyncDays+1)) != 1 || w.count(heartRatePath(33)) != 1 || w.count(heartRatePath(34)) != 0 {
		t.Error("the import did not fill the break exactly")
	}
	w.want(t, "true", "SELECT import_done FROM garmin_account")
}

// Only a clear answer about the key pauses. A fault at Garmin or a blocked address does not.
func TestTokenFaultsDoNotPause(t *testing.T) {
	w := setup(t)
	w.connect(t, "anna", keyA)
	for status, code := range map[int]string{500: "token_http_500", 403: "token_http_403"} {
		w.restart()
		w.set(func() { w.statuses[tokenPath] = status })
		w.sync(t)
		w.want(t, code, "SELECT last_error FROM garmin_account WHERE NOT paused AND last_success_at IS NULL")
	}
}

// spec: web-app/Sync history
// spec: web-app/Try again
func TestRunsAreKeptAndCanBeAskedFor(t *testing.T) {
	w := setup(t)
	w.connect(t, "anna", keyA)
	last := func(want string) {
		t.Helper()
		if got := w.runs(t); len(got) == 0 || got[len(got)-1] != want {
			t.Errorf("runs %q, want %q as the last", got, want)
		}
	}
	w.sync(t)
	last("0 f")
	w.set(func() { w.bodies[heartRatePath(1)] = heartRateBody(1, 70) })
	w.sync(t)
	last("1 f")
	w.set(func() { w.statuses["/hrv-service"] = 403 })
	w.sync(t)
	last("0 f hrv_http_403")
	w.set(func() { w.statuses["/hrv-service"] = 500 })
	w.sync(t)
	last("0 t hrv_http_500")
	w.set(func() { delete(w.statuses, "/hrv-service") })
	if n := len(w.runs(t)); n != 4 {
		t.Errorf("%d runs", n)
	}

	ask := func() error {
		return w.service.inTenant(t.Context(), w.tenant(t, "anna"), func(tx pgx.Tx) error { return FetchNow(t.Context(), tx) })
	}
	if wait, ok := errors.AsType[*WaitError](ask()); !ok || wait.Garmin {
		t.Error("right after a fetch")
	}
	if err := w.service.inTenant(t.Context(), w.tenant(t, "anna"), func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), "DELETE FROM garmin_run")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	w.reset()
	var ok, refused atomic.Int32
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			switch err := ask(); {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, ErrDue):
				refused.Add(1)
			default:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if ok.Load() != 1 || refused.Load() != 4 {
		t.Errorf("%d accepted, %d refused", ok.Load(), refused.Load())
	}
	if err := w.service.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := w.count(heartRatePath(0)); n != 1 {
		t.Errorf("%d fetches", n)
	}
}

func (w *world) tenant(t *testing.T, name string) (id string) {
	t.Helper()
	if err := w.admin.QueryRow(t.Context(), "SELECT id::text FROM tenant WHERE name = $1", name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (w *world) runs(t *testing.T) (list []string) {
	t.Helper()
	err := w.service.inTenant(t.Context(), w.tenant(t, "anna"), func(tx pgx.Tx) error {
		rows, _ := tx.Query(t.Context(), "SELECT concat_ws(' ', answers, failed, problem) FROM garmin_run ORDER BY started_at")
		var err error
		list, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return list
}
