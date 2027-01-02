package web

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/push"
)

// spec: history-import/Reminder of a new file
func TestRemindOfFiles(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	today := func(b *browser) string { return text(b.get("/").Body) }
	const says = "Your last file from Garmin Connect came"
	if strings.Contains(anna.get(importPath).Body, "Remind me") || strings.Contains(today(anna), "Your last file") {
		t.Error("reminded without any file")
	}
	file := func(format, status, ago string) {
		t.Helper()
		s.run(t, "anna", `INSERT INTO import (tenant_id, format, size, status, finished_at) VALUES ($person, '`+format+`', 1, '`+status+`', now() - interval '`+ago+`')`)
	}
	file("garmin-export", "done", "89 days")
	file("zepp-export", "done", "1 day")
	contains(t, anna.get(importPath).Body, "Remind me", `name="garmin-export"`, `name="zepp-export"`, `value="90" selected`)
	if strings.Contains(today(anna), says) {
		t.Error("reminded too early")
	}
	s.run(t, "anna", "UPDATE import SET finished_at = finished_at - interval '2 days'")
	body := anna.get("/").Body
	contains(t, text(body), says+" 91 days ago")
	contains(t, body, `href="/devices/import#garmin"`)
	if strings.Contains(text(body), "from Zepp Life") {
		t.Error("reminded of a new file")
	}
	if strings.Contains(today(ben), says) || strings.Contains(ben.get(importPath).Body, "Remind me") {
		t.Error("ben sees the files of anna")
	}

	// A damaged file is not the new one, a good one is.
	file("garmin-export", "failed", "1 hour")
	contains(t, today(anna), says)
	file("garmin-export", "done", "1 hour")
	if strings.Contains(today(anna), says) {
		t.Error("still reminded after a new file")
	}

	choose := func(days string) {
		t.Helper()
		anna.follow(anna.post(importPath+"/reminders", url.Values{"garmin-export": {days}, "apple-export": {"30"}}), importPath+"?done=reminders#reminders", nil)
	}
	s.run(t, "anna", "UPDATE import SET finished_at = finished_at - interval '40 days'")
	choose("30")
	contains(t, today(anna), says)
	choose("7") // not offered
	contains(t, anna.get(importPath).Body, `value="30" selected`)
	choose("0")
	if strings.Contains(today(anna), says) {
		t.Error("reminded after choosing never")
	}
	s.owner(t, "DO $$ BEGIN IF (SELECT count(*) FROM import_reminder) <> 1 THEN RAISE 'more than what was offered'; END IF; END $$")
}

// spec: alerts/Selectable alerts
func TestMessageOfFiles(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{GarminSecret: testSecret})
	anna := s.as(t, "anna")
	phone := anna.subscribe(androidAgent)
	job := alerts{s.App, must(push.NewBox(testSecret))}
	now := time.Now()
	told := func(days int, want ...string) {
		t.Helper()
		if err := job.run(t.Context(), now.Add(time.Duration(days)*oneDay+time.Minute)); err != nil {
			t.Fatal(err)
		}
		if got := phone.answers(0); !slices.Equal(got, want) {
			t.Errorf("day %d: %q, want %q", days, got, want)
		}
	}
	const title = "Time for a new file from Garmin Connect"
	s.run(t, "anna", "INSERT INTO import (tenant_id, format, size, status, finished_at) VALUES ($person, 'garmin-export', 1, 'done', now())")
	told(100) // off by default
	contains(t, anna.follow(anna.post("/settings/alerts", url.Values{"on": {"files"}}), "/settings?done=alerts#alerts", nil).Body, `value="files" checked`)
	told(89)
	told(90, title)
	told(91)
	told(179)
	told(181, title) // still no new file
	s.run(t, "anna", "UPDATE import SET finished_at = now() + interval '185 days'")
	told(274)
	told(276, title)
	anna.post("/settings/alerts", nil)
	s.owner(t, "DO $$ BEGIN IF EXISTS (SELECT FROM alert_state) THEN RAISE 'still remembered'; END IF; END $$")
}
