package garmin

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// spec: garmin-sync/Pulse that Garmin put away
func TestReload(t *testing.T) {
	w := setup(t)
	patience, pause := reloadPatience, reloadPause
	reloadPatience, reloadPause = 200*time.Millisecond, time.Millisecond
	t.Cleanup(func() { reloadPatience, reloadPause = patience, pause })
	w.connect(t, "anna", keyA)
	var id string
	if err := w.admin.QueryRow(t.Context(), "SELECT id::text FROM tenant").Scan(&id); err != nil {
		t.Fatal(err)
	}
	const request = "/wellness-service/wellness/epoch/request/"
	bare := func(ago int) string {
		return fmt.Sprintf(`{"calendarDate":%q,"startTimestampGMT":"%sT00:00:00.0","startTimestampLocal":"%sT00:00:00.0",
			"restingHeartRate":51,"heartRateValues":null}`, day(ago), day(ago), day(ago))
	}
	w.bodies[heartRatePath(40)] = heartRateBody(40, 60)
	w.bodies[heartRatePath(41)] = bare(41)
	w.bodies[heartRatePath(42)] = bare(42)
	run := func() (Reloaded, error) {
		today, _ := time.Parse(time.DateOnly, day(0))
		return w.service.Reload(t.Context(), id, today.AddDate(0, 0, -42), today.AddDate(0, 0, -40))
	}

	w.set(func() { w.statuses[request] = 403 })
	if r, err := run(); err == nil || !strings.Contains(err.Error(), "http_403") || r != (Reloaded{Had: 1}) {
		t.Errorf("refused: %+v, %v", r, err)
	}
	if n := w.count(request); n != 1 {
		t.Errorf("went on after the refusal, %d requests", n)
	}
	w.want(t, "1", "SELECT count(*) FROM reading JOIN metric m ON m.id = metric_id WHERE name = 'heart_rate'")

	// Garmin takes a while, and one of the days never comes.
	w.set(func() { w.statuses[request] = 202 })
	w.reset()
	looks := 0
	w.set(func() {
		w.hook = func(path string) {
			if path == heartRatePath(41) {
				if looks++; looks == 3 {
					w.bodies[path] = heartRateBody(41, 70)
				}
			}
		}
	})
	if r, err := run(); err != nil || r != (Reloaded{Had: 1, Asked: 2, Came: 1}) {
		t.Errorf("reload: %+v, %v", r, err)
	}
	if n := w.count(request + day(40)); n != 0 {
		t.Error("asked for a day that has its pulse")
	}
	w.want(t, "2", "SELECT count(*) FROM reading JOIN metric m ON m.id = metric_id WHERE name = 'heart_rate'")
}
