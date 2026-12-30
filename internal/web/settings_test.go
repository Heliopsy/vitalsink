package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/db"
)

// spec: web-app/Own settings
// spec: web-app/Sign-in
func TestChangePassword(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	anna, other, ben := s.as(t, "anna"), s.as(t, "anna"), s.as(t, "ben")
	const next = "a new long password"
	form := func(current, next, again string) url.Values {
		return url.Values{"current": {current}, "new": {next}, "again": {again}}
	}
	for text, f := range map[string]url.Values{
		"current password is wrong": form("wrong", next, next),
		"needs 12 to 200":           form(s.passwords["anna"], "short", "short"),
		"not the same":              form(s.passwords["anna"], next, next+"x"),
	} {
		if r := anna.post("/settings/password", f); r.Status != http.StatusUnprocessableEntity || !strings.Contains(r.Body, text) ||
			!strings.Contains(r.Body, "<details open><summary>Change your password") {
			t.Errorf("%s: %d", text, r.Status)
		}
	}
	contains(t, anna.follow(anna.post("/settings/password", form(s.passwords["anna"], next, next)), "/settings?done=password", nil).Body, "is changed")
	if r := other.get("/"); r.Status != http.StatusSeeOther {
		t.Errorf("the other session goes on: %d", r.Status)
	}
	if r := ben.get("/"); r.Status != http.StatusOK {
		t.Errorf("ben: %d", r.Status)
	}
	if r := s.browser(t).post("/login", url.Values{"name": {"anna"}, "password": {s.passwords["anna"]}}); r.Status != http.StatusUnauthorized {
		t.Errorf("the old password works: %d", r.Status)
	}
	s.passwords["anna"] = next
	s.as(t, "anna")
	s.as(t, "ben")

	for i := 0; ; i++ {
		r := anna.post("/settings/password", form("wrong", next, next))
		if r.Status == http.StatusTooManyRequests {
			break
		}
		// The first waits are short enough to pass while a busy machine checks a password.
		if i > freeAttempts+6 {
			t.Fatal("guessing is not slowed down")
		}
	}
	s.exec(t, "UPDATE web_login SET password = NULL WHERE tenant_id = $1", tenantID(t, s, "ben"))
	contains(t, ben.get("/settings").Body, "sign in without a password")
	if r := ben.post("/settings/password", form("x", next, next)); r.Status != http.StatusUnprocessableEntity {
		t.Errorf("without a password: %d", r.Status)
	}
}

// measured gives a person two sources with steps, and returns their ids.
func (s *site) measured(t *testing.T, name string) (first, second string) {
	t.Helper()
	err := db.InTenant(t.Context(), s.App, tenantID(t, s, name), func(tx pgx.Tx) error {
		err := tx.QueryRow(t.Context(), `WITH s AS (INSERT INTO source (tenant_id, provider, device)
				SELECT current_tenant(), 'test', $1 || d FROM unnest('{-watch,-phone,-scale}'::text[]) d RETURNING id)
			SELECT min(id)::text, (min(id) + 1)::text FROM s`, name).Scan(&first, &second)
		if err != nil {
			return err
		}
		_, err = tx.Exec(t.Context(), `INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count)
			SELECT s.tenant_id, s.id, m.id, '2026-06-01', 1, 1, 1, 1 FROM source s, metric m
			WHERE m.name = 'steps' AND s.device NOT LIKE '%scale' OR m.name = 'weight' AND s.device LIKE '%scale'`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return first, second
}

// spec: web-app/Own settings
// spec: web-app/Own data only
func TestOrderOfSources(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	contains(t, anna.get("/settings").Body, "nothing to choose")
	watch, phone := s.measured(t, "anna")
	bens, _ := s.measured(t, "ben")
	body := anna.get("/settings").Body
	contains(t, body, `id="steps"`, "anna-watch", "anna-phone")
	if strings.Contains(body, `id="weight"`) || strings.Contains(body, "ben-") {
		t.Error("more than the metrics with a choice")
	}
	const best = "SELECT device FROM source_priority p JOIN source s ON s.id = p.source_id AND s.tenant_id = p.tenant_id WHERE rank = 1"
	const back = "/settings?done=sources&metric=steps#steps"
	for range 2 { // safe to repeat
		r := anna.post("/settings/sources", url.Values{"metric": {"steps"}, "source": {phone}, "before": {watch}})
		if r.Header.Get("Location") != back {
			t.Fatalf("%d %s", r.Status, r.Header.Get("Location"))
		}
		s.want(t, "anna-phone", best)
	}
	for _, f := range []url.Values{
		{"metric": {"steps"}, "source": {bens}, "before": {watch}},
		{"metric": {"steps"}, "source": {watch}, "before": {bens}},
		{"metric": {"nothing"}, "source": {watch}, "before": {phone}},
		{"metric": {"steps"}, "source": {watch}, "before": {watch}},
		{"metric": {"steps"}},
	} {
		if r := anna.post("/settings/sources", f); r.Status != http.StatusNotFound && r.Status != http.StatusUnprocessableEntity {
			t.Errorf("%v: %d", f, r.Status)
		}
	}
	ben.post("/settings/first", url.Values{"metric": {"steps"}, "first": {"auto"}})
	s.want(t, "anna-phone", best)
	anna.post("/settings/first", url.Values{"metric": {"steps"}, "first": {"auto"}})
	s.want(t, "0", "SELECT count(*) FROM source_priority")
}

// spec: web-app/Own settings
func TestInsightSettings(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	anna := s.as(t, "anna")
	if n := strings.Count(anna.get("/settings").Body, `name="on"`); n != len(insightTexts) {
		t.Errorf("%d insights, %d texts", n, len(insightTexts))
	}
	contains(t, anna.follow(anna.post("/settings/insights", url.Values{"on": {"trend", "links"}, "rate": {"185"}}),
		"/settings?done=insights", nil).Body, `value="185"`, `value="trend" checked`, `value="unusual_days">`)
	s.want(t, "6 185", "SELECT concat_ws(' ', cardinality(turned_off), sleep_target_minutes, max_heart_rate) FROM insight_setting")
	for _, f := range []url.Values{{"rate": {"20"}}, {"rate": {"x"}}} {
		if r := anna.post("/settings/insights", f); r.Status != http.StatusUnprocessableEntity {
			t.Errorf("%v: %d", f, r.Status)
		}
	}
	anna.post("/settings/insights", url.Values{"on": {"trend"}})
	s.want(t, "7", "SELECT concat_ws(' ', cardinality(turned_off), sleep_target_minutes, max_heart_rate) FROM insight_setting")
	s.want(t, "1", "SELECT count(*) FROM insight_setting")
}

// spec: web-app/Own settings
// spec: summaries/Retention is opt-in
func TestRetentionNeedsConfirmation(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	anna := s.as(t, "anna")
	old := time.Now().AddDate(0, 0, -100)
	if err := db.EnsureMonths(t.Context(), s.App, "raw_message", old); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"anna", "ben", "ben"} {
		err := db.InTenant(t.Context(), s.App, tenantID(t, s, name), func(tx pgx.Tx) error {
			_, err := tx.Exec(t.Context(), `INSERT INTO raw_message (tenant_id, received_at, adapter, kind, body, sha256, status)
				VALUES (current_tenant(), $1, 'test', 'x', '{}', sha256('{}'), 'parsed')`, old)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	const now = "SELECT concat_ws(' ', original_days, reading_days) FROM retention"
	contains(t, anna.get("/settings").Body, "originals are kept forever, readings forever")
	contains(t, anna.get("/settings/retention?originals=60&readings=").Body, "1 would be deleted", old.UTC().Format("2 Jan 2006"), "cannot be undone", `name="confirm"`)
	form := url.Values{"originals": {"60"}, "readings": {""}}
	if r := anna.post("/settings/retention", form); r.Status != http.StatusUnprocessableEntity || !strings.Contains(r.Body, "Nothing was changed") {
		t.Errorf("without a confirmation: %d", r.Status)
	}
	s.want(t, "null", now)
	form.Set("confirm", "yes")
	contains(t, anna.follow(anna.post("/settings/retention", form), "/settings?done=retention", nil).Body, "for 60 days")
	s.want(t, "60", now)
	// Longer or forever deletes nothing more, so it needs no confirmation.
	if strings.Contains(anna.get("/settings/retention?originals=90&readings=").Body, `name="confirm"`) {
		t.Error("asks to confirm a longer period")
	}
	anna.follow(anna.post("/settings/retention", url.Values{"originals": {"90"}}), "/settings?done=retention", nil)
	s.want(t, "90", now)
	anna.follow(anna.post("/settings/retention", nil), "/settings?done=retention", nil)
	s.want(t, "null", now)
	for _, bad := range []string{"29", "-1", "x", "99999999999999999999"} {
		if r := anna.get("/settings/retention?originals=" + bad); r.Status != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d", bad, r.Status)
		}
		if r := anna.post("/settings/retention", url.Values{"originals": {bad}, "confirm": {"yes"}}); r.Status != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d", bad, r.Status)
		}
	}
}

func TestStateOfTheServer(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	anna := s.as(t, "anna")
	contains(t, anna.get("/settings").Body, "There is no backup yet", "No problems")
	if _, err := s.App.Exec(t.Context(), `INSERT INTO job_state VALUES ('summaries', now() - interval '1 day', now()), ('retention', now(), now() - interval '1 day')`); err != nil {
		t.Fatal(err)
	}
	body := anna.get("/settings").Body
	contains(t, body, "Daily and hourly figures: failed on")
	if strings.Contains(body, "Deleting old data: failed") {
		t.Error("a problem that is over")
	}
	// The service may read when, and nothing else.
	for _, sql := range []string{"SELECT size_bytes FROM backup_state", "UPDATE backup_state SET last_error_at = NULL"} {
		if _, err := s.App.Exec(t.Context(), sql); err == nil || !strings.Contains(err.Error(), "42501") {
			t.Errorf("%s: %v", sql, err)
		}
	}
}

// Texts for the command line would only confuse people.
func TestNoCommandLineTexts(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{Adapters: []string{"generic"}, GarminSecret: strings.Repeat("ab", 32)})
	if err := SetAdmin(t.Context(), s.Admin, "anna", true); err != nil {
		t.Fatal(err)
	}
	anna := s.as(t, "anna")
	usage := regexp.MustCompile(`--[a-z]|&lt;tenant|tenant [^d]|vitalsink [a-z]+ show`)
	for path, forms := range map[string][]url.Values{
		"/devices":           {{"adapter": {"generic"}, "label": {"\x01"}}, {"adapter": {"x"}}},
		"/settings/sources":  {{"metric": {"x"}, "source": {"1"}, "before": {"2"}}, {"metric": {"steps"}, "source": {"1"}, "before": {"2"}}},
		"/settings/first":    {{"metric": {"x"}, "first": {"auto"}}, {"metric": {"steps"}, "first": {"1"}}},
		"/settings/theme":    {{"theme": {"x"}}},
		"/settings/insights": {{"rate": {"1"}}},
		"/goals":             {{"kind": {"x"}}, {"kind": {"steps"}, "value": {"x"}}},
		"/people":            {{"name": {"anna"}, "zone": {"UTC"}}, {"name": {"A B"}, "zone": {"UTC"}}, {"name": {"carl"}, "zone": {"Mars"}}},
		"/people/password":   {{"name": {"nobody"}}, {"name": {"anna"}}},
	} {
		for _, f := range forms {
			r := anna.post(path, f)
			_, alert, _ := strings.Cut(r.Body, `role="alert">`)
			alert, _, _ = strings.Cut(alert, "<")
			if r.Status >= 500 || alert == "" || usage.MatchString(alert) {
				t.Errorf("%s %v: %d %q", path, f, r.Status, alert)
			}
		}
	}
}
