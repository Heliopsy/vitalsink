package garmin

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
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
		w.want(t, "0", "SELECT count(*) FROM garmin_kind WHERE done AND kind = 'vo2-max'")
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

// everything lets the fake answer all that it has no body for, except the kinds in without.
func (w *world) everything(without ...string) {
	w.set(func() {
		w.other = func(path string) string {
			for _, prefix := range without {
				if strings.HasPrefix(path, prefix) {
					return ""
				}
			}
			switch {
			case strings.HasPrefix(path, "/activitylist-service"), strings.HasPrefix(path, "/download-service"), strings.HasPrefix(path, "/metrics-service"),
				strings.HasPrefix(path, "/usersummary-service/stats/hydration"):
				return "[]"
			case strings.HasPrefix(path, "/activity-service/activity/7") && !strings.HasSuffix(path, "/workouts"):
				return `{"activityId":7,"metadataDTO":{"childIds":[8]}}`
			}
			return `{"synthetic":"` + path + `"}`
		}
	})
}

// spec: garmin-sync/Keep everything the source offers
func TestEveryKindIsFetchedAndKept(t *testing.T) {
	w := setup(t)
	w.connect(t, "anna", keyA)
	w.everything()
	w.bodies[activitiesPath(3, 0)] = activityBody(7, 1, 5000)
	w.bodies[filePath(7)] = "a file"
	w.bodies[vo2Path(3, 0)] = vo2Body(1, "48.3", "")
	w.bodies["/usersummary-service/stats/hydration/daily/"+day(3)+"/"+day(0)] = `[{"calendarDate":"` + day(1) + `","valueInML":1500.0,"goalInML":2000.0}]`
	w.sync(t)
	w.more(t)
	w.want(t, "4", "SELECT count(*) FROM raw_message WHERE kind ~ 'activity-[dw]|food'") // no history yet, only the last days of food
	w.exec(t, "UPDATE garmin_account SET import_done = true, imported_from = imported_from - 40")
	w.more(t)

	rows, err := w.admin.Query(t.Context(), "SELECT DISTINCT kind FROM raw_message")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range Kinds() {
		if !slices.Contains(stored, kind) {
			t.Errorf("%s is not stored", kind)
		}
	}
	if len(stored) != len(Kinds()) {
		t.Errorf("unlisted kinds in %v", stored)
	}
	w.want(t, "0", "SELECT count(*) FROM raw_message WHERE status <> 'parsed' OR subject IS NULL OR rejected > 0")
	w.want(t, "true", "SELECT last_error IS NULL AND last_success_at IS NOT NULL FROM garmin_account")
	w.want(t, "0", "SELECT count(*) FROM garmin_kind WHERE problem IS NOT NULL")
	w.want(t, "44", "SELECT count(DISTINCT subject) FROM raw_message WHERE kind = 'food'") // each day once
	w.want(t, "7 8", "SELECT string_agg(subject, ' ' ORDER BY subject) FROM raw_message WHERE kind = 'activity-detail'")
	w.want(t, "1500", "SELECT value FROM reading JOIN metric m ON m.id = metric_id WHERE name = 'hydration'")
	if list, err := Accounts(t.Context(), w.admin); err != nil || !list[0].MoreDone || len(list[0].Refused) != 0 {
		t.Error(list, err)
	}
	for _, path := range w.asked {
		if strings.Contains(path, "activity-service/activity/8/") {
			t.Error("asked for the plan of a part")
		}
	}

	// Nothing changed, so nothing is asked again but the last days, and nothing is stored.
	w.want(t, "0", "SELECT count(*) FROM garmin_kind WHERE kind = 'profile' AND next_at > now()")
	count := "SELECT count(*) FROM raw_message"
	var before string
	if err := w.admin.QueryRow(t.Context(), "SELECT ("+count+")::text").Scan(&before); err != nil {
		t.Fatal(err)
	}
	w.sync(t)
	w.reset()
	w.more(t)
	w.want(t, before, count)
	if n := w.count("/"); n != 4*4+7 { // four kinds per day, and six for many days with the latest value
		t.Errorf("%d requests: %v", n, w.asked)
	}
	// An activity that was edited is asked again, with its parts.
	w.set(func() { w.bodies[activitiesPath(3, 0)] = activityBody(7, 1, 5100) })
	w.sync(t)
	w.reset()
	w.more(t)
	if n := w.count("/activity-service"); n != 3 {
		t.Errorf("%d requests for a changed activity", n)
	}
	// The next day, settings are asked again and stored only if they changed.
	if _, err := w.owner.Exec(t.Context(), "UPDATE garmin_kind SET asked_to = asked_to - 1 WHERE kind IN ('profile', 'heart-rate-zones', 'activity-types')"); err != nil {
		t.Fatal(err)
	}
	w.set(func() { w.bodies["/userprofile-service/userprofile/settings"] = `{"measurementSystem":"metric"}` })
	w.more(t)
	w.want(t, "2 1", "SELECT count(*) FILTER (WHERE kind = 'profile') || ' ' || count(*) FILTER (WHERE kind = 'heart-rate-zones') FROM raw_message")
}

// spec: garmin-sync/Keep everything the source offers
func TestRefusedKindsAreNamedAndTheOthersGoOn(t *testing.T) {
	w := setup(t)
	w.connect(t, "anna", keyA)
	w.everything()
	w.statuses["/nutrition-service"], w.statuses["/periodichealth-service"] = 403, 400
	w.sync(t)
	w.exec(t, "UPDATE garmin_account SET import_done = true, imported_from = imported_from - 10")
	w.more(t)
	if n, m := w.count("/nutrition-service"), w.count("/periodichealth-service"); n != 1 || m != 2 {
		t.Errorf("asked %d and %d times", n, m)
	}
	list, err := Accounts(t.Context(), w.admin)
	if err != nil || !list[0].MoreDone || strings.Join(list[0].Refused, ", ") != "cycle, cycle diary, food" || list[0].LastError != "" {
		t.Error(list, err)
	}
	// It worked for some days. Then a day that Garmin cannot give is left out in the end.
	w.set(func() {
		delete(w.statuses, "/nutrition-service")
		w.statuses["/nutrition-service/food/logs/"+day(8)] = 400
	})
	for range maxImportTries {
		w.want(t, "false", "SELECT done FROM garmin_kind WHERE kind = 'food'")
		w.retry(t)
		w.more(t)
	}
	w.want(t, "true", "SELECT done FROM garmin_kind WHERE kind = 'food'")
	w.want(t, "13", "SELECT count(*) FROM raw_message WHERE kind = 'food'") // all days but one
}

// spec: garmin-sync/Keep everything the source offers
func TestTheHourlySyncGoesFirst(t *testing.T) {
	w := setup(t)
	w.connect(t, "anna", keyA)
	w.sync(t)
	w.exec(t, "UPDATE garmin_account SET next_sync_at = now()")
	w.reset()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := w.service.More(ctx); err == nil || w.count("/") != 0 {
		t.Errorf("%d requests before the sync that is due, %v", w.count("/"), err)
	}
}

// spec: garmin-sync/Fitness age
func TestFitnessAgeForms(t *testing.T) {
	const good = `{"chronologicalAge":40,"fitnessAge":33.41,"achievableFitnessAge":31.0,"lastUpdated":"2026-03-10T05:12:44.0"}`
	for body, want := range map[string]string{
		good: "33.41", "[" + good + "]": "33.41", `[]`: "", `{}`: "",
		`{"invalidReason":"NOT_ENOUGH_DATA","fitnessAge":null}`: "",
		`{"fitnessAge":33.4}`: "?fitness age without a day",
		`{"fitnessAge":3341,"lastUpdated":"2026-03-10T05:12:44"}`: "?fitness age out of range",
	} {
		b := parsed(t, kindFitnessAge, body)
		got := ""
		for _, r := range b.Readings {
			got += fmt.Sprint(r.Value)
			if r.Metric != "fitness_age" || r.ID != "fitness-age:2026-03-10" {
				t.Errorf("%s: %s of %s", body, r.Metric, r.ID)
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
