package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/adapters/garmin"
	"github.com/heliopsy/vitalsink/internal/adapters/healthbridge"
	"github.com/heliopsy/vitalsink/internal/adapters/healthlog"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/insights"
	"github.com/heliopsy/vitalsink/internal/jobs"
	"github.com/heliopsy/vitalsink/internal/retention"
	"github.com/heliopsy/vitalsink/internal/summary"
)

// One night may fail before somebody is warned, as in "vitalsink status".
const backupMaxAge = 48 * time.Hour

// settingRoutes adds what people decide for themselves.
func (a *app) settingRoutes() {
	a.page("GET /settings", func(w http.ResponseWriter, r *http.Request, v visitor) error {
		return a.settingsPage(w, r, v, http.StatusOK, "")
	})
	a.page("POST /settings/nickname", a.changeNickname)
	a.page("POST /settings/region", a.changeRegion)
	a.page("POST /settings/theme", a.changeTheme)
	a.page("POST /settings/password", a.changePassword)
	a.page("POST /settings/sources", a.moveSource)
	a.page("POST /settings/first", a.chooseFirst)
	a.page("POST /settings/insights", a.changeInsights)
	a.page("GET /settings/retention", func(w http.ResponseWriter, r *http.Request, v visitor) error {
		q := r.URL.Query()
		p, text := periods(q.Get("originals"), q.Get("readings"))
		if text != "" {
			return a.settingsPage(w, r, v, http.StatusUnprocessableEntity, text)
		}
		return a.retentionPage(w, r, v, http.StatusOK, p, "")
	})
	a.page("POST /settings/retention", a.setRetention)
	a.page("POST /settings/download", a.download)
	a.page("POST /settings/job", a.runJob)
	a.appRoutes()
}

type insightChoice struct {
	Name, Title, Text string
	On                bool
}

// insightTexts explains the insights. One that is missing here still shows its name.
var insightTexts = map[string][2]string{
	"normal_range":     {"Normal range", "What is usual for you, from the 30 and 90 days before."},
	"unusual_days":     {"Unusual days", "Days far outside of what is usual for you."},
	"trend":            {"Trends", "What rises or falls over 12 weeks."},
	"workout_zones":    {"Heart rate zones", "Minutes per zone in each workout. Needs your maximum heart rate."},
	"training_load":    {"Training load", "How much you trained per week. Needs your maximum heart rate."},
	"sleep_regularity": {"Regular sleep", "How equal your sleep times are from day to day."},
	"sleep_target":     {"Sleep target", "How far you are from your target."},
	"links":            {"Links", "Pairs of values that rise and fall together."},
}

type sourceChoice struct {
	ID       int64
	Name     string
	Previous int64 // 0 for the first
	Next     int64 // 0 for the last
}

type metricChoice struct {
	Metric, Title string
	Open, Changed bool
	Sources       []sourceChoice
}

type jobProblem struct{ Title, Since, Worked string }

type jobChoice struct{ Name, Title, Worked string }

type settingsPage struct {
	Tried                    string // the address of the form that was used last, which then stays open
	Region                   regionForm
	HasPassword              bool
	MinPassword, MaxPassword int

	Metrics []metricChoice

	Insights                          []insightChoice
	SleepTarget, MaxHeartRate         string
	MinSleep, MaxSleep, DefaultSleep  int
	MinRate, MaxRate                  int
	Originals, Readings               string
	OriginalsText, ReadingsText       string
	MinDays, MaxDays                  int
	Backup, BackupCopy, BackupWarning string
	Jobs                              []jobProblem
	CanRun                            []jobChoice // only for administrators

	Alerts  alertsForm
	Trusted bool // over HTTPS, which messages and installing need

	Apps      []appChoice
	Lifetimes []lifetime
	MaxApps   int
}

var settingNotices = map[string]string{
	"nickname":     "Your nickname is saved.",
	"alerts":       "Your choice of messages is saved.",
	"alert-device": "This browser gets messages now. Send a test to see one.",
	"alert-gone":   "This browser gets no more messages.",
	"alert-test":   "The test message is on its way.",
	"region":       "Your region and format are saved.",
	"zone":         "Your time zone is changed. Past days are calculated again, which takes some minutes.",
	"password":     "Your password is changed. Everywhere else you are signed out.",
	"sources":      "Your choice of source is saved.",
	"insights":     "Your insight settings are saved. New results follow within a few minutes.",
	"retention":    "Your choice is saved.",
	"job":          "The job is started, unless it runs already. Reload this page to see when it last worked.",
	"app-revoked":  "The token is revoked. The app can no longer read your data.",
}

func (a *app) settingsPage(w http.ResponseWriter, r *http.Request, v visitor, status int, problem string) error {
	ctx := r.Context()
	p := settingsPage{MinPassword: minPassword, MaxPassword: maxPassword,
		MinSleep: insights.MinSleepTarget / 60, MaxSleep: insights.MaxSleepTarget / 60, DefaultSleep: insights.DefaultSleepTarget / 60,
		MinRate: insights.MinHeartRate, MaxRate: insights.MaxHeartRate, MinDays: retention.MinDays, MaxDays: retention.MaxDays, Trusted: trusted(r)}
	if problem != "" {
		p.Tried = r.URL.Path
	}
	if r.URL.Query().Get("done") == "job" {
		p.Tried = "/settings/job" // the result shows there after a reload
	}
	zones, err := a.zones.choices(ctx, a.pool, v.TimeZone)
	if err != nil {
		return err
	}
	p.Region = v.show.form(zones)
	err = a.in(ctx, v, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM web_login WHERE password IS NOT NULL), EXISTS (SELECT FROM expired_day)").
			Scan(&p.HasPassword, &p.Region.Deleted)
		if err != nil {
			return err
		}
		if p.Metrics, err = metricsWithChoice(ctx, tx, v.Name, "", r.URL.Query().Get("metric")); err != nil {
			return err
		}
		s, err := insights.Show(ctx, tx, v.Name)
		if err != nil {
			return err
		}
		for _, i := range s.Insights {
			c := insightChoice{Name: i.Name, Title: i.Name, On: i.On}
			if t, ok := insightTexts[i.Name]; ok {
				c.Title, c.Text = t[0], t[1]
			}
			p.Insights = append(p.Insights, c)
		}
		if s.SleepTarget != nil {
			p.SleepTarget = strconv.FormatFloat(math.Round(float64(*s.SleepTarget)/60*100)/100, 'f', -1, 64)
		}
		p.MaxHeartRate = optional(s.MaxHeartRate)
		keep, err := retention.Get(ctx, tx, v.Name)
		if err != nil {
			return err
		}
		p.Originals, p.Readings = optional(keep.Originals), optional(keep.Readings)
		p.OriginalsText, p.ReadingsText = kept(keep.Originals), kept(keep.Readings)
		if err := p.alerts(ctx, tx, v, a.cfg); err != nil {
			return err
		}
		if err := p.apps(tx, r, v); err != nil {
			return err
		}
		if err := p.server(ctx, tx, v); err != nil || !v.Admin {
			return err
		}
		p.CanRun, err = a.jobsToRun(ctx, tx, v)
		return err
	})
	if err != nil {
		return err
	}
	return a.render(w, status, view{Title: "Settings", Page: "settings", Visitor: &v,
		Notice: settingNotices[r.URL.Query().Get("done")], Error: problem, Data: p})
}

// server fills in the state of backups and jobs. It is about the install and names nobody.
func (p *settingsPage) server(ctx context.Context, tx pgx.Tx, v visitor) error {
	var success, failure, copied *time.Time
	err := tx.QueryRow(ctx, "SELECT last_success_at, last_error_at, last_copy_at FROM backup_state").Scan(&success, &failure, &copied)
	if err != nil {
		return err
	}
	p.Backup, p.BackupCopy = v.clock(success), v.clock(copied)
	switch {
	case success == nil:
		p.BackupWarning = "There is no backup yet."
	case failure != nil && failure.After(*success):
		p.BackupWarning = "The last backup or its copy failed on " + v.clock(failure) + "."
	case time.Since(*success) > backupMaxAge:
		p.BackupWarning = "No backup worked in the last 48 hours."
	}
	rows, err := tx.Query(ctx, `SELECT name, last_error_at, last_success_at FROM job_state
		WHERE last_error_at > coalesce(last_success_at, '-infinity') ORDER BY name`)
	if err != nil {
		return err
	}
	var name string
	_, err = pgx.ForEachRow(rows, []any{&name, &failure, &success}, func() error {
		title, ok := jobTitles[name]
		if !ok {
			title = name
		}
		p.Jobs = append(p.Jobs, jobProblem{title, v.clock(failure), v.clock(success)})
		return nil
	})
	return err
}

// anytime are the jobs that only do earlier what they would do within minutes. Deleting old
// data is not one of them: it keeps to its time, so that a mistake in the settings can still
// be taken back.
var anytime = []string{"summaries", "insights", "waiting-messages", "read-old-again", "garmin-sync", "garmin-import", "garmin-more"}

func (a *app) canRun(job string) bool {
	return slices.Contains(anytime, job) && (a.cfg.GarminSecret != "" || !strings.HasPrefix(job, "garmin-"))
}

func (a *app) jobsToRun(ctx context.Context, tx pgx.Tx, v visitor) ([]jobChoice, error) {
	rows, err := tx.Query(ctx, "SELECT name, last_success_at FROM job_state")
	if err != nil {
		return nil, err
	}
	worked := map[string]string{}
	var name string
	var at *time.Time
	if _, err = pgx.ForEachRow(rows, []any{&name, &at}, func() error { worked[name] = v.clock(at); return nil }); err != nil {
		return nil, err
	}
	var list []jobChoice
	for _, job := range anytime {
		if a.canRun(job) {
			list = append(list, jobChoice{job, jobTitles[job], worked[job]})
		}
	}
	return list, nil
}

func (a *app) runJob(w http.ResponseWriter, r *http.Request, v visitor) error {
	if !v.Admin {
		return a.settingsPage(w, r, v, http.StatusForbidden, "Only an administrator can do this.")
	}
	job := r.PostFormValue("job")
	if !a.canRun(job) {
		return a.settingsPage(w, r, v, http.StatusUnprocessableEntity, "This job cannot be started here.")
	}
	err := a.engine.Trigger(r.Context(), job)
	if errors.Is(err, jobs.ErrWaiting) {
		slog.Warn("job not started", "job", job, "error", err)
		return a.settingsPage(w, r, v, http.StatusServiceUnavailable, "Background jobs cannot start just now. They go on by themselves when that is over.")
	}
	if err != nil {
		return err
	}
	http.Redirect(w, r, "/settings?done=job", http.StatusSeeOther)
	return nil
}

var jobTitles = map[string]string{
	"summaries":        "Daily and hourly figures",
	"insights":         "Insights",
	"waiting-messages": "Reading messages that were left waiting",
	"read-old-again":   "Reading older messages again after an update",
	"retention":        "Deleting old data",
	"alerts":           "Sending messages",
	"garmin-sync":      "Fetching from Garmin",
	"garmin-import":    "Importing the Garmin history",
	"garmin-more":      "Fetching the rest from Garmin",
}

func optional(n *int) string {
	if n == nil {
		return ""
	}
	return strconv.Itoa(*n)
}

func kept(n *int) string {
	if n == nil {
		return "forever"
	}
	return "for " + dayCount(*n)
}

func (a *app) changeRegion(w http.ResponseWriter, r *http.Request, v visitor) error {
	ctx := r.Context()
	refuse := func(text string) error { return a.settingsPage(w, r, v, http.StatusUnprocessableEntity, text) }
	for _, f := range v.show.form(nil).Fields {
		if !slices.ContainsFunc(f.Options, func(o option) bool { return o.Value == r.PostFormValue(f.Name) }) {
			return refuse("Choose from the lists. Nothing was changed.")
		}
	}
	zone := r.PostFormValue("zone")
	if zone != v.TimeZone {
		err := identity.CheckTimeZone(ctx, a.pool, zone)
		if text, ok := problem(err); ok {
			return refuse(text)
		}
		if err != nil {
			return err
		}
		// The pages calculate with the list of Go.
		if _, err := time.LoadLocation(zone); err != nil {
			return refuse("This time zone does not work here. Choose another one.")
		}
	}
	signedIn := true
	err := a.in(ctx, v, func(tx pgx.Tx) (err error) {
		_, err = tx.Exec(ctx, `INSERT INTO region_setting (tenant_id, date_style, clock, week_start, units) VALUES ($1, $2, $3::text::smallint, $4::text::smallint, $5)
			ON CONFLICT (tenant_id) DO UPDATE SET date_style = excluded.date_style, clock = excluded.clock, week_start = excluded.week_start, units = excluded.units`,
			v.TenantID, r.PostFormValue("dates"), r.PostFormValue("clock"), r.PostFormValue("week"), r.PostFormValue("units"))
		if err == nil && zone != v.TimeZone {
			signedIn, err = summary.SetTimeZone(ctx, tx, v.TenantID, v.session, zone)
		}
		return err
	})
	switch {
	case err != nil:
		return err
	case !signedIn: // the session ended just now
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	case zone != v.TimeZone:
		http.Redirect(w, r, "/settings?done=zone", http.StatusSeeOther)
	default:
		http.Redirect(w, r, "/settings?done=region", http.StatusSeeOther)
	}
	return nil
}

func (a *app) changePassword(w http.ResponseWriter, r *http.Request, v visitor) error {
	ctx := r.Context()
	current, next := r.PostFormValue("current"), r.PostFormValue("new")
	refuse := func(status int, text string) error { return a.settingsPage(w, r, v, status, text) }
	const wrong = "Your current password is wrong. Nothing was changed."
	if len(current) > 4*maxPassword {
		return refuse(http.StatusUnprocessableEntity, wrong)
	}
	if text, ok := problem(checkNewPassword(next)); ok {
		return refuse(http.StatusUnprocessableEntity, text)
	}
	if next != r.PostFormValue("again") {
		return refuse(http.StatusUnprocessableEntity, "The two new passwords are not the same. Nothing was changed.")
	}
	// Shared with the sign-in, so that an open browser is no way around its limit.
	if wait := a.guesses.start(v.Name, time.Now()); wait > 0 {
		s := int(math.Ceil(wait.Seconds()))
		w.Header().Set("Retry-After", strconv.Itoa(s))
		return refuse(http.StatusTooManyRequests, fmt.Sprintf("Too many attempts. Try again in %d seconds.", s))
	}
	var stored *string
	err := a.in(ctx, v, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT password FROM web_login").Scan(&stored)
	})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && stored == nil {
		return refuse(http.StatusUnprocessableEntity, "You have no password here yet. Ask an administrator for one.")
	}
	if err != nil {
		return err
	}
	fits, err := a.fits(ctx, current, *stored)
	if err != nil {
		return err
	}
	if !fits {
		return refuse(http.StatusUnprocessableEntity, wrong)
	}
	hash, err := a.newHash(ctx, next)
	if err != nil {
		return err
	}
	changed := false
	err = a.in(ctx, v, func(tx pgx.Tx) error {
		// Not if somebody has set another password in the meantime.
		tag, err := tx.Exec(ctx, "UPDATE web_login SET password = $1, changed_at = now() WHERE password = $2", hash, *stored)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		changed = true
		_, err = tx.Exec(ctx, "DELETE FROM web_session WHERE token_hash <> $1", v.session)
		return err
	})
	if err != nil {
		return err
	}
	if !changed {
		return refuse(http.StatusConflict, "Your password was changed somewhere else in the meantime.")
	}
	a.guesses.succeeded(v.Name)
	http.Redirect(w, r, "/settings?done=password", http.StatusSeeOther)
	return nil
}

// metricsWithChoice lists the metrics that more than one source measured. metric limits it to
// one, open is the one that the person is changing.
func metricsWithChoice(ctx context.Context, tx pgx.Tx, person, metric, open string) ([]metricChoice, error) {
	rows, err := tx.Query(ctx, `SELECT m.name, array_agg(s.id) FROM metric m JOIN source s ON EXISTS (
			SELECT FROM summary y WHERE y.tenant_id = s.tenant_id AND y.metric_id = m.id AND y.source_id = s.id)
		WHERE $1 IN ('', m.name) GROUP BY m.name HAVING count(*) > 1 ORDER BY m.name`, metric)
	if err != nil {
		return nil, err
	}
	type found struct {
		Metric  string
		Sources []int64
	}
	metrics, err := pgx.CollectRows(rows, pgx.RowToStructByPos[found])
	if err != nil {
		return nil, err
	}
	names, err := phones(ctx, tx)
	if err != nil {
		return nil, err
	}
	var list []metricChoice
	for _, f := range metrics {
		order, err := summary.Order(ctx, tx, person, f.Metric)
		if err != nil {
			return nil, err
		}
		m := metricChoice{Metric: f.Metric, Title: metricTitle(f.Metric), Open: f.Metric == open}
		for _, s := range order {
			m.Changed = m.Changed || s.Rank != nil
			if !slices.Contains(f.Sources, s.ID) {
				continue
			}
			c := sourceChoice{ID: s.ID, Name: names.title(s)}
			if n := len(m.Sources); n > 0 {
				c.Previous = m.Sources[n-1].ID
				m.Sources[n-1].Next = c.ID
			}
			m.Sources = append(m.Sources, c)
		}
		list = append(list, m)
	}
	return list, nil
}

func metricTitle(name string) string {
	switch name {
	case "hrv_rmssd":
		return "HRV (RMSSD)"
	case "hrv_sdnn":
		return "HRV (SDNN)"
	case "vo2_max":
		return "VO2 max"
	}
	return strings.ToUpper(name[:1]) + strings.ReplaceAll(name[1:], "_", " ")
}

// androidApps are the apps that often write into Health Connect. It names them by package.
var androidApps = map[string]string{
	"com.sec.android.app.shealth":           "Samsung Health",
	"com.google.android.apps.fitness":       "Google Fit",
	"com.fitbit.FitbitMobile":               "Fitbit",
	"com.garmin.android.apps.connectmobile": "Garmin Connect",
	"com.xiaomi.wearable":                   "Mi Fitness",
	"com.xiaomi.hm.health":                  "Zepp Life",
	"com.strava":                            "Strava",
	"com.withings.wiscale2":                 "Withings",
}

// phoneNames are the names that people gave their phones when they paired them, by adapter. A
// person has one phone per adapter. After a new one, the name is of the one that sent last.
type phoneNames map[string]string

func phones(ctx context.Context, tx pgx.Tx) (phoneNames, error) {
	rows, _ := tx.Query(ctx, `SELECT DISTINCT ON (c.adapter) c.adapter, c.label
		FROM credential c CROSS JOIN LATERAL (SELECT m.received_at FROM raw_message m
			WHERE m.tenant_id = c.tenant_id AND m.credential_id = c.id ORDER BY m.received_at DESC LIMIT 1) m
		WHERE c.adapter = ANY($1) ORDER BY c.adapter, m.received_at DESC`, []string{healthlog.Name, healthbridge.Name})
	names := phoneNames{}
	var adapter, label string
	_, err := pgx.ForEachRow(rows, []any{&adapter, &label}, func() error {
		names[adapter] = label
		return nil
	})
	return names, err
}

// title names a source with all that is known of it. The parts come from uploads.
func (p phoneNames) title(s summary.Source) string {
	adapter := adapterOf(s.Provider)
	from := cmp.Or(p[adapter], kindTitle(adapter))
	switch {
	case s.Provider == garmin.Name:
		from = "Garmin"
	case s.Provider == generic && s.Device != "":
		from = ""
	}
	parts := slices.DeleteFunc([]string{s.Device, cmp.Or(androidApps[s.App], s.App), from}, func(p string) bool { return p == "" })
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, strings.Join(slices.Compact(parts), ", "))
}

// short is the name for a sentence.
func (p phoneNames) short(s summary.Source) string {
	if name := cmp.Or(s.Device, androidApps[s.App]); name != "" {
		return p.title(summary.Source{Provider: generic, Device: name})
	}
	return p.title(s)
}

// chooseFirst decides which source is shown when it has data. The others fill the other days
// in the order that they had.
func (a *app) chooseFirst(w http.ResponseWriter, r *http.Request, v visitor) error {
	ctx, metric, first := r.Context(), r.PostFormValue("metric"), r.PostFormValue("first")
	source, err := strconv.ParseInt(first, 10, 64)
	if err != nil && first != "auto" {
		return a.settingsPage(w, r, v, http.StatusUnprocessableEntity, "Choose a source from the list.")
	}
	known := true
	err = a.in(ctx, v, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM metric WHERE name = $1)", metric).Scan(&known); err != nil || !known {
			return err
		}
		if first == "auto" {
			return summary.SetOrder(ctx, tx, v.Name, metric, nil)
		}
		order, err := summary.Order(ctx, tx, v.Name, metric)
		if err != nil {
			return err
		}
		if known = slices.ContainsFunc(order, func(s summary.Source) bool { return s.ID == source }); !known {
			return nil
		}
		// Only what the person ordered gets a place. The normal order goes on for the rest, also
		// for sources that come later.
		ids := []int64{source}
		for _, s := range order {
			if s.Rank != nil && s.ID != source {
				ids = append(ids, s.ID)
			}
		}
		return summary.SetOrder(ctx, tx, v.Name, metric, ids)
	})
	if err != nil {
		return err
	}
	if !known {
		return a.settingsPage(w, r, v, http.StatusNotFound, "This source does not exist.")
	}
	to := "/settings?done=sources&metric=" + url.QueryEscape(metric) + "#" + url.PathEscape(metric)
	if from := a.back(r, to); strings.HasPrefix(from, comparePath) {
		to = from
	}
	http.Redirect(w, r, to, http.StatusSeeOther) //nolint:gosec // back allows only our own pages
	return nil
}

// moveSource puts one source directly before another. Naming both makes it safe to repeat.
func (a *app) moveSource(w http.ResponseWriter, r *http.Request, v visitor) error {
	ctx, metric := r.Context(), r.PostFormValue("metric")
	source, err1 := strconv.ParseInt(r.PostFormValue("source"), 10, 64)
	before, err2 := strconv.ParseInt(r.PostFormValue("before"), 10, 64)
	if errors.Join(err1, err2) != nil || source == before {
		return a.settingsPage(w, r, v, http.StatusUnprocessableEntity, "Choose a source from the list.")
	}
	known := true
	err := a.in(ctx, v, func(tx pgx.Tx) error {
		// The table of metrics belongs to everybody, so this tells nothing about others.
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM metric WHERE name = $1)", metric).Scan(&known); err != nil || !known {
			return err
		}
		order, err := summary.Order(ctx, tx, v.Name, metric)
		if err != nil {
			return err
		}
		var ids []int64
		for _, s := range order {
			ids = append(ids, s.ID)
		}
		from := slices.Index(ids, source)
		if known = from >= 0 && slices.Contains(ids, before); !known {
			return nil
		}
		ids = slices.Delete(ids, from, from+1)
		ids = slices.Insert(ids, slices.Index(ids, before), source)
		return summary.SetOrder(ctx, tx, v.Name, metric, ids)
	})
	if err != nil {
		return err
	}
	if !known {
		return a.settingsPage(w, r, v, http.StatusNotFound, "This source does not exist.")
	}
	http.Redirect(w, r, "/settings?done=sources&metric="+url.QueryEscape(metric)+"#"+url.PathEscape(metric), http.StatusSeeOther)
	return nil
}

func (a *app) changeInsights(w http.ResponseWriter, r *http.Request, v visitor) error {
	ctx := r.Context()
	refuse := func(text string) error { return a.settingsPage(w, r, v, http.StatusUnprocessableEntity, text) }
	var target, rate *int
	if s := strings.TrimSpace(r.PostFormValue("sleep")); s != "" {
		hours, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
		if err != nil || !(hours >= insights.MinSleepTarget/60 && hours <= insights.MaxSleepTarget/60) {
			return refuse(fmt.Sprintf("The sleep target must be %d to %d hours, for example 7.5.", insights.MinSleepTarget/60, insights.MaxSleepTarget/60))
		}
		m := int(math.Round(hours * 60))
		target = &m
	}
	if s := strings.TrimSpace(r.PostFormValue("rate")); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < insights.MinHeartRate || n > insights.MaxHeartRate {
			return refuse(fmt.Sprintf("The maximum heart rate must be %d to %d.", insights.MinHeartRate, insights.MaxHeartRate))
		}
		rate = &n
	}
	err := a.in(ctx, v, func(tx pgx.Tx) error {
		now, err := insights.Show(ctx, tx, v.Name)
		if err != nil {
			return err
		}
		for _, i := range now.Insights {
			if on := slices.Contains(r.PostForm["on"], i.Name); on != i.On {
				if err := insights.Turn(ctx, tx, v.Name, i.Name, on); err != nil {
					return err
				}
			}
		}
		if err := insights.SetSleepTarget(ctx, tx, v.Name, target); err != nil {
			return err
		}
		return insights.SetMaxHeartRate(ctx, tx, v.Name, rate)
	})
	if err != nil {
		return err
	}
	http.Redirect(w, r, "/settings?done=insights", http.StatusSeeOther)
	return nil
}

// periods reads two periods in days. Empty means forever. The text explains a mistake.
func periods(originals, readings string) (p retention.Policy, mistake string) {
	for _, f := range []struct {
		value string
		to    **int
	}{{originals, &p.Originals}, {readings, &p.Readings}} {
		s := strings.TrimSpace(f.value)
		if s == "" {
			continue
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < retention.MinDays || n > retention.MaxDays {
			return p, fmt.Sprintf("Enter %d to %d days, or leave the field empty to keep everything.", retention.MinDays, retention.MaxDays)
		}
		*f.to = &n
	}
	return p, ""
}

type due struct {
	Title, Keep string
	Count       string // empty for nothing
	From, To    string
}

type retentionPage struct {
	Originals, Readings         string // what the form sends again
	MoreOriginals, MoreReadings bool
	Rows                        []due
	OnlyCopy, Unread, NoSummary int64
}

// retentionPage shows what a policy would delete now. It changes nothing.
func (a *app) retentionPage(w http.ResponseWriter, r *http.Request, v visitor, status int, p retention.Policy, problem string) error {
	d := retentionPage{Originals: optional(p.Originals), Readings: optional(p.Readings)}
	err := a.in(r.Context(), v, func(tx pgx.Tx) error {
		old, err := retention.Get(r.Context(), tx, v.Name)
		if err != nil {
			return err
		}
		d.MoreOriginals, d.MoreReadings = p.Shorter(old)
		look, err := retention.Look(r.Context(), tx, v.Name, p)
		if err != nil {
			return err
		}
		row := func(title string, keep *int, x retention.Due) due {
			o := due{Title: title, Keep: kept(keep)}
			if x.Count > 0 {
				o.Count = number(float64(x.Count), 0)
			}
			if x.From != nil && x.To != nil {
				o.From, o.To = v.show.date(*x.From), v.show.date(*x.To)
			}
			return o
		}
		d.Rows = []due{row("Originals", p.Originals, look.Originals), row("Readings", p.Readings, look.Readings)}
		d.OnlyCopy, d.Unread, d.NoSummary = look.OnlyCopy, look.Unread, look.NoSummary
		return nil
	})
	if err != nil {
		return err
	}
	return a.render(w, status, view{Title: "Keep or delete data", Page: "retention", Visitor: &v, Error: problem, Data: d})
}

func (a *app) setRetention(w http.ResponseWriter, r *http.Request, v visitor) error {
	p, text := periods(r.PostFormValue("originals"), r.PostFormValue("readings"))
	if text != "" {
		return a.settingsPage(w, r, v, http.StatusUnprocessableEntity, text)
	}
	if r.PostFormValue("confirm") != "yes" {
		var old retention.Policy
		err := a.in(r.Context(), v, func(tx pgx.Tx) (err error) {
			old, err = retention.Get(r.Context(), tx, v.Name)
			return err
		})
		if err != nil {
			return err
		}
		if originals, readings := p.Shorter(old); originals || readings {
			return a.retentionPage(w, r, v, http.StatusUnprocessableEntity, p, "Confirm that this data may be deleted. Nothing was changed.")
		}
	}
	var ok bool
	if err := a.pool.QueryRow(r.Context(), "SELECT web_set_retention($1, $2, $3)", v.session, p.Originals, p.Readings).Scan(&ok); err != nil {
		return err
	}
	if !ok { // the session ended just now
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return nil
	}
	http.Redirect(w, r, "/settings?done=retention", http.StatusSeeOther)
	return nil
}
