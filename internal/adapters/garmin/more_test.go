package garmin

import (
	"fmt"
	"net/http"
	"testing"
)

func (w *world) more(t *testing.T) {
	t.Helper()
	w.exec(t, "UPDATE garmin_account SET next_sync_at = now() + interval '1 hour'")
	if err := w.service.More(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// retry lets all kinds try again at once.
func (w *world) retry(t *testing.T) {
	t.Helper()
	if _, err := w.owner.Exec(t.Context(), "UPDATE garmin_kind SET next_at = now()"); err != nil {
		t.Fatal(err)
	}
}

func vo2Path(from, to int) string {
	return "/metrics-service/metrics/maxmet/daily/" + day(from) + "/" + day(to)
}

func vo2Body(ago int, running, cycling string) string {
	value := func(v string) string {
		if v == "" {
			return "null"
		}
		return fmt.Sprintf(`{"calendarDate":%q,"vo2MaxPreciseValue":%s,"vo2MaxValue":40.0}`, day(ago), v)
	}
	return fmt.Sprintf(`[{"generic":%s,"cycling":%s,"rowing":null}]`, value(running), value(cycling))
}

const vo2Values = "SELECT string_agg(name || '=' || value || '@' || (now() AT TIME ZONE 'UTC')::date - (start_at AT TIME ZONE 'UTC')::date, ' ' ORDER BY start_at DESC, name) FROM reading JOIN metric m ON m.id = metric_id WHERE name ~ 'vo2' AND deleted_at IS NULL"

// spec: garmin-sync/VO2 max
func TestVO2MaxAlsoWhereTheImportIsOver(t *testing.T) {
	w := setup(t)
	w.connect(t, "anna", keyA)
	w.sync(t)
	// An account from before: the import went back 60 days and is done.
	w.exec(t, "UPDATE garmin_account SET import_done = true, imported_from = imported_from - 57")
	w.bodies[vo2Path(3, 0)] = vo2Body(1, "48.3", "51.2")
	w.bodies[vo2Path(31, 4)] = vo2Body(20, "47.1", "")
	w.bodies[vo2Path(59, 32)] = vo2Body(40, "", "50")
	w.reset()
	w.more(t)
	const want = "vo2_max=48.3@1 vo2_max_cycling=51.2@1 vo2_max=47.1@20 vo2_max_cycling=50@40"
	w.want(t, want, vo2Values)
	w.want(t, day(60), "SELECT asked_from FROM garmin_kind WHERE done AND seen AND problem IS NULL AND kind = 'vo2-max'")
	if n := w.count("/metrics-service"); n != 4 {
		t.Errorf("%d requests, want 4: the last days, two whole parts and one day", n)
	}

	// Nothing to do until the next hourly sync. Then only the last days.
	w.reset()
	w.more(t)
	if n := w.count("/"); n != 0 {
		t.Errorf("%d requests without a new sync", n)
	}
	w.sync(t)
	w.reset()
	w.set(func() { w.bodies[vo2Path(3, 0)] = vo2Body(1, "48.6", "51.2") })
	w.more(t)
	if n := w.count("/metrics-service"); n != 1 {
		t.Errorf("%d requests", n)
	}
	w.want(t, "vo2_max=48.6@1 vo2_max_cycling=51.2@1 vo2_max=47.1@20 vo2_max_cycling=50@40", vo2Values)
	w.want(t, "3", "SELECT count(DISTINCT subject) FROM raw_message WHERE kind = 'vo2-max'")
}

// spec: garmin-sync/VO2 max
func TestVO2MaxHistoryDoesNotWaitForTheImport(t *testing.T) {
	w := setup(t)
	w.connect(t, "anna", keyA)
	w.sync(t)
	w.bodies[vo2Path(31, 4)] = vo2Body(20, "47.1", "")
	w.more(t)
	w.want(t, "vo2_max=47.1@20", vo2Values)
	// A year without a value, then the import has to say how far back the account goes.
	w.want(t, "true", "SELECT NOT done AND empty_days >= 365 FROM garmin_kind WHERE kind = 'vo2-max'")
	w.exec(t, "UPDATE garmin_account SET import_done = true, imported_from = imported_from - 700")
	w.more(t)
	w.want(t, "true", "SELECT done AND asked_from = (SELECT imported_from FROM garmin_account) FROM garmin_kind WHERE kind = 'vo2-max'")
}

// spec: garmin-sync/VO2 max
// spec: garmin-sync/Garmin data types
func TestRefusedKindDisturbsNothing(t *testing.T) {
	for status, want := range map[int]string{403: "http_403", 400: "http_400", 404: "http_404"} {
		w := setup(t)
		w.connect(t, "anna", keyA)
		w.bodies[heartRatePath(0)] = heartRateBody(0, 60)
		w.statuses["/metrics-service"] = status
		w.sync(t)
		w.more(t)
		w.want(t, "true", "SELECT last_success_at IS NOT NULL AND last_error IS NULL AND NOT paused FROM garmin_account")
		w.want(t, "2", "SELECT count(*) FROM reading")
		w.want(t, want, "SELECT problem FROM garmin_kind WHERE kind = 'vo2-max' AND next_at > now() + interval '6 days'")
		w.reset()
		w.sync(t)
		w.more(t)
		if n := w.count("/metrics-service"); n != 0 {
			t.Errorf("%d: asked %d times again", status, n)
		}
		// A week later it works, and nothing is missing.
		w.set(func() { delete(w.statuses, "/metrics-service"); w.bodies[vo2Path(3, 0)] = vo2Body(1, "48.3", "") })
		w.retry(t)
		w.more(t)
		w.want(t, "vo2_max=48.3@1", vo2Values)
	}
}

// spec: garmin-sync/VO2 max
func TestFaultsOfOneKind(t *testing.T) {
	w := setup(t)
	w.connect(t, "anna", keyA)
	w.sync(t)
	w.exec(t, "UPDATE garmin_account SET import_done = true, imported_from = imported_from - 28")
	w.statuses[vo2Path(31, 4)] = 500
	for try := range maxImportTries {
		w.want(t, "0", "SELECT count(*) FROM garmin_kind WHERE done")
		w.retry(t)
		w.more(t)
		if try < maxImportTries-1 {
			w.want(t, itoa(int64(try+1)), "SELECT tries FROM garmin_kind WHERE kind = 'vo2-max' AND next_at > now()")
		}
	}
	w.want(t, "true", "SELECT done FROM garmin_kind WHERE kind = 'vo2-max'")

	// A rate limit stops this job for as long as Garmin asks, and does not touch the state that people see.
	w.sync(t)
	w.set(func() { w.statuses["/metrics-service"] = 429; w.header = http.Header{"Retry-After": {"1800"}} })
	w.more(t)
	w.want(t, "true", "SELECT more_next_at > now() + interval '29 min' AND last_error IS NULL FROM garmin_account")
}

func TestVO2MaxForms(t *testing.T) {
	const good = `{"calendarDate":"2026-03-10","vo2MaxPreciseValue":48.26,"vo2MaxValue":48.0}`
	for body, want := range map[string]string{
		`[]`: "", `null`: "", `[{}]`: "", `[{"generic":null,"cycling":null,"rowing":null}]`: "",
		`[{"generic":` + good + `}]`: "vo2_max=48.26",
		`{"generic":` + good + `}`:   "vo2_max=48.26",
		`[{"generic":{"calendarDate":"2026-03-10","vo2MaxPreciseValue":null,"vo2MaxValue":48.0}}]`: "vo2_max=48",
		`[{"generic":{"calendarDate":"2026-03-10","vo2MaxPreciseValue":0}}]`:                       "",
		`[{"cycling":` + good + `,"rowing":` + good + `}]`:                                         "vo2_max_cycling=48.26vo2_max_rowing=48.26",
		`[{"generic":{"vo2MaxValue":48}}]`:                                                         "?vo2 max without a day",
		`[{"generic":{"calendarDate":"2026-03-10","vo2MaxValue":4800}}]`:                           "?vo2 max out of range",
		`[{"generic":"48"}]`: "?vo2 max of generic",
		`[{"value":48}]`:     "?vo2 max of another form",
	} {
		b := parsed(t, kindVO2Max, body)
		got := ""
		for _, r := range b.Readings {
			got += fmt.Sprintf("%s=%g", r.Metric, r.Value)
			if r.Start.Format("2006-01-02 15:04") != "2026-03-10 12:00" || r.OffsetMinutes == nil || *r.OffsetMinutes != 0 {
				t.Errorf("%s: at %v", body, r.Start)
			}
		}
		for k := range b.Unknown {
			got += "?" + k
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", body, got, want)
		}
	}
}
