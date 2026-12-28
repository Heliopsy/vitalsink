package web

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/adapters/garmin"
	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

const (
	historyPath = "/devices/history"
	historyDays = 7 // per page
	// More failed messages of one source and day are only counted. One button reads all again.
	maxFailedShown = 20
)

// historyRoutes adds what arrived, what failed, and the ways to try again.
func (a *app) historyRoutes() {
	a.page("GET "+historyPath, func(w http.ResponseWriter, r *http.Request, v visitor) error {
		return a.historyPage(w, r, v, http.StatusOK, "")
	})
	a.page("POST "+historyPath+"/read", a.readAgain)
	if a.cfg.GarminSecret != "" {
		a.page("POST /devices/garmin/fetch", a.fetchGarmin)
	}
}

// historyEntry is what one source did on one day, as far as it ended the same way. A phone can
// send hundreds of small messages a day, so single ones are listed only if they failed.
type historyEntry struct {
	Source     string
	State      string // arrived, kept, empty, partly, failed or waiting
	When, Text string
	Notes      []string
	Hours      []historyHour
	Failed     []failedMessage
	More       int // failed messages that are not listed
	NewKey     bool

	first, last time.Time
	asked       int // how often Garmin was asked
	tally
}

type historyHour struct{ When, Text string }

type failedMessage struct{ ID, When string }

// tally adds up messages.
type tally struct {
	messages, readings, sleeps, workouts int
	uncounted                            int // parsed by a version that did not count what was in them
	rejected, expired, unknown           int
}

func (t *tally) add(o tally) {
	t.messages += o.messages
	t.readings += o.readings
	t.sleeps += o.sleeps
	t.workouts += o.workouts
	t.uncounted += o.uncounted
	t.rejected += o.rejected
	t.expired += o.expired
	t.unknown += o.unknown
}

// text says what was in the messages, as far as it is known.
func (t tally) text() string {
	var parts []string
	for _, p := range []struct {
		n         int
		one, many string
	}{{t.readings, "value", "values"}, {t.sleeps, "sleep", "sleeps"}, {t.workouts, "workout", "workouts"}} {
		if p.n > 0 {
			parts = append(parts, counted(p.n, p.one, p.many))
		}
	}
	messages := counted(t.messages, "message", "messages")
	if len(parts) == 0 || t.uncounted > 0 {
		return messages
	}
	return strings.Join(parts, ", ") + " in " + messages
}

func (t tally) empty() bool { return t.uncounted == 0 && t.readings+t.sleeps+t.workouts == 0 }

func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return number(float64(n), 0) + " " + many
}

type historyDay struct {
	Title   string
	Entries []*historyEntry
}

type historyPage struct {
	Lead            string
	Days            []historyDay
	Problems        bool   // only those are shown
	Before          string // the day before which this page ends, or empty for the newest
	Older           string // the same for the next page
	All, OnlyWrong  string // addresses
	OlderAddress    string
	Failed, Waiting int
	Garmin          *garminState
	Any             bool // something arrived at some time
}

var historyNotices = map[string]string{
	"fetch": "Garmin is asked for new data. It starts within 5 minutes and mostly at once. Reload this page to see the result.",
	"due":   "Garmin is being asked already. Reload this page in a minute.",
	"read":  "The message could be read. Its data is in now.",
	"gone":  "There is nothing left to read again here.",
	"all":   "The messages are read again. This starts within 5 minutes and mostly at once. Reload this page to see the result.",
}

func historyAddress(problems bool, before, done string) string {
	q := url.Values{}
	if problems {
		q.Set("show", "problems")
	}
	if before != "" {
		q.Set("before", before)
	}
	if done != "" {
		q.Set("done", done)
	}
	if len(q) == 0 {
		return historyPath
	}
	return historyPath + "?" + q.Encode()
}

// historyPlace reads which part of the history somebody looks at, from an address or a form.
func historyPlace(r *http.Request, v visitor) (problems bool, before string, end time.Time) {
	end = time.Now().Add(time.Minute) // clocks differ a little
	if day, err := time.ParseInLocation(time.DateOnly, r.FormValue("before"), v.location()); err == nil && day.Before(end) && day.Year() >= 1970 {
		before, end = day.Format(time.DateOnly), day
	}
	return r.FormValue("show") == "problems", before, end
}

func (a *app) historyPage(w http.ResponseWriter, r *http.Request, v visitor, status int, problem string) error {
	ctx := r.Context()
	var end time.Time
	var p historyPage
	p.Problems, p.Before, end = historyPlace(r, v)
	p.All, p.OnlyWrong = historyAddress(false, "", ""), historyAddress(true, "", "")
	now := time.Now()
	err := a.in(ctx, v, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status = 'failed'), count(*) FILTER (WHERE status = 'stored')
			FROM raw_message WHERE tenant_id = $1 AND status <> 'parsed'`, v.TenantID).Scan(&p.Failed, &p.Waiting)
		if err != nil {
			return err
		}
		if p.Garmin, err = a.garmin(ctx, tx, v, now); err != nil {
			return err
		}
		newest, err := newestBefore(ctx, tx, v, end, p.Problems)
		if err != nil || newest == nil {
			return err
		}
		p.Any = true
		day := localDay(newest.In(v.location()))
		from := day.AddDate(0, 0, 1-historyDays)
		if p.Days, err = a.history(ctx, tx, v, from, day.AddDate(0, 0, 1), end, p, now); err != nil {
			return err
		}
		older, err := newestBefore(ctx, tx, v, from, p.Problems)
		if older != nil {
			p.OlderAddress = historyAddress(p.Problems, from.Format(time.DateOnly), "")
		}
		return err
	})
	if err != nil {
		return err
	}
	p.Lead = p.lead()
	return a.render(w, status, view{Title: "Sync history", Page: "history", Visitor: &v,
		Notice: historyNotices[r.URL.Query().Get("done")], Error: problem, Data: p})
}

func (p historyPage) lead() string {
	switch {
	case p.Failed == 1:
		return "1 message could not be read. It is kept, so nothing is lost."
	case p.Failed > 1:
		return counted(p.Failed, "message", "messages") + " could not be read. They are kept, so nothing is lost."
	case p.Garmin != nil && p.Garmin.Connected && len(p.Garmin.Warnings) > 0:
		return p.Garmin.Warnings[0]
	case p.Waiting > 0:
		return counted(p.Waiting, "message waits", "messages wait") + " to be read. That happens by itself."
	default:
		return "What your devices sent, and what became of it."
	}
}

func localDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// newestBefore finds where a page starts, so that a quiet month is not a row of empty pages.
func newestBefore(ctx context.Context, tx pgx.Tx, v visitor, end time.Time, problems bool) (*time.Time, error) {
	var at *time.Time
	sql := `SELECT greatest((SELECT max(received_at) FROM raw_message WHERE tenant_id = $1 AND received_at < $2),
		(SELECT max(started_at) FROM garmin_run WHERE tenant_id = $1 AND started_at < $2))`
	if problems {
		sql = `SELECT greatest((SELECT max(received_at) FROM raw_message WHERE tenant_id = $1 AND received_at < $2 AND (status = 'failed' OR rejected > 0)),
			(SELECT max(started_at) FROM garmin_run WHERE tenant_id = $1 AND started_at < $2 AND failed))`
	}
	err := tx.QueryRow(ctx, sql, v.TenantID, end).Scan(&at)
	return at, err
}

// history returns the days from one time to another, newest first. end cuts the last day.
func (a *app) history(ctx context.Context, tx pgx.Tx, v visitor, from, to, end time.Time, p historyPage, now time.Time) ([]historyDay, error) {
	if to.After(end) {
		to = end
	}
	b := book{v: v, days: map[string]map[string]*historyEntry{}}
	if err := b.messages(ctx, tx, from, to); err != nil {
		return nil, err
	}
	if err := b.failed(ctx, tx, from, to); err != nil {
		return nil, err
	}
	if err := b.runs(ctx, tx, from, to, p.Garmin); err != nil {
		return nil, err
	}
	return b.finish(now, p.Problems), nil
}

// book collects entries by day, then by source and state.
type book struct {
	v    visitor
	days map[string]map[string]*historyEntry
}

func (b book) entry(at time.Time, source, state string) *historyEntry {
	day := at.In(b.v.location()).Format(time.DateOnly)
	if b.days[day] == nil {
		b.days[day] = map[string]*historyEntry{}
	}
	key := source + " " + state
	e := b.days[day][key]
	if e == nil {
		e = &historyEntry{State: state}
		b.days[day][key] = e
	}
	return e
}

func (e *historyEntry) seen(first, last time.Time) {
	if e.first.IsZero() || first.Before(e.first) {
		e.first = first
	}
	if last.After(e.last) {
		e.last = last
	}
}

// between writes a period of one day.
func (v visitor) between(first, last time.Time) string {
	from, to := v.show.time(first.In(v.location())), v.show.time(last.In(v.location()))
	if from == to {
		return from
	}
	return from + " to " + to
}

func (b book) messages(ctx context.Context, tx pgx.Tx, from, to time.Time) error {
	rows, err := tx.Query(ctx, `SELECT m.adapter, coalesce(c.label, ''), coalesce(m.credential_id::text, m.adapter),
			CASE WHEN m.status = 'stored' THEN 'waiting' WHEN m.status = 'failed' THEN 'failed' WHEN m.rejected > 0 THEN 'partly' ELSE 'arrived' END,
			min(m.received_at), max(m.received_at), count(*), coalesce(sum(m.readings), 0), coalesce(sum(m.sleeps), 0), coalesce(sum(m.workouts), 0),
			count(*) FILTER (WHERE m.readings IS NULL), sum(m.rejected), sum(m.expired),
			coalesce(sum((SELECT sum(u.value::bigint) FROM jsonb_each_text(m.unknown) u WHERE NOT starts_with(u.key, $5))), 0)::bigint
		FROM raw_message m LEFT JOIN credential c ON c.tenant_id = m.tenant_id AND c.id = m.credential_id
		WHERE m.tenant_id = $1 AND m.received_at >= $2 AND m.received_at < $3
		GROUP BY 1, 2, 3, 4, date_trunc('hour', m.received_at, $4) ORDER BY 6 DESC`, b.v.TenantID, from, to, b.v.TimeZone, keep.LeftOut)
	if err != nil {
		return err
	}
	var adapter, label, source, state string
	var first, last time.Time
	var t tally
	_, err = pgx.ForEachRow(rows, []any{&adapter, &label, &source, &state, &first, &last, &t.messages, &t.readings, &t.sleeps, &t.workouts,
		&t.uncounted, &t.rejected, &t.expired, &t.unknown}, func() error {
		e := b.entry(first, source, state)
		e.Source = label
		if label == "" {
			e.Source = kindTitle(adapter)
		}
		e.seen(first, last)
		e.add(t)
		if state != "failed" {
			e.Hours = append(e.Hours, historyHour{b.v.between(first, last), t.text()})
		}
		return nil
	})
	return err
}

func (b book) failed(ctx context.Context, tx pgx.Tx, from, to time.Time) error {
	rows, err := tx.Query(ctx, `SELECT id::text, received_at, source FROM (
			SELECT id, received_at, coalesce(credential_id::text, adapter) AS source, row_number() OVER (
				PARTITION BY coalesce(credential_id::text, adapter), (received_at AT TIME ZONE $4)::date ORDER BY received_at DESC) AS n
			FROM raw_message WHERE tenant_id = $1 AND received_at >= $2 AND received_at < $3 AND status = 'failed') m
		WHERE n <= $5 ORDER BY received_at DESC`, b.v.TenantID, from, to, b.v.TimeZone, maxFailedShown)
	if err != nil {
		return err
	}
	var id, source string
	var at time.Time
	_, err = pgx.ForEachRow(rows, []any{&id, &at, &source}, func() error {
		e := b.entry(at, source, "failed")
		e.Failed = append(e.Failed, failedMessage{id, b.v.show.time(at.In(b.v.location()))})
		return nil
	})
	return err
}

// runs adds how often Garmin was asked. What it answered is there already, as messages.
func (b book) runs(ctx context.Context, tx pgx.Tx, from, to time.Time, g *garminState) error {
	rows, err := tx.Query(ctx, `SELECT failed, coalesce(problem, ''), min(started_at), max(started_at), count(*), sum(answers)
		FROM garmin_run WHERE tenant_id = $1 AND started_at >= $2 AND started_at < $3
		GROUP BY failed, problem, (started_at AT TIME ZONE $4)::date ORDER BY 4 DESC`, b.v.TenantID, from, to, b.v.TimeZone)
	if err != nil {
		return err
	}
	var failed bool
	var problem string
	var first, last time.Time
	var n, answers int
	_, err = pgx.ForEachRow(rows, []any{&failed, &problem, &first, &last, &n, &answers}, func() error {
		if !failed {
			e := b.entry(first, garmin.Name, "arrived")
			if answers > 0 && e.messages == 0 {
				// What came is listed as failed or read in part. "Nothing new" would be wrong.
				delete(b.days[first.In(b.v.location()).Format(time.DateOnly)], garmin.Name+" arrived")
				return nil
			}
			e.Source = "Garmin"
			e.seen(first, last)
			e.asked += n
			if problem != "" {
				e.note("Garmin did not give a part of the data. Your watch may not measure it.")
			}
			return nil
		}
		reason, advice, key := garminFailure(problem)
		e := b.entry(first, garmin.Name, "failed "+reason)
		e.Source, e.State = "Garmin", "failed"
		e.seen(first, last)
		e.asked += n
		e.note(reason)
		switch {
		case g != nil && g.lastSuccess != nil && g.lastSuccess.After(e.last):
			e.note("It has worked again since then.")
		case g == nil || !g.Connected:
		default:
			e.note(advice)
			e.NewKey = key
		}
		return nil
	})
	return err
}

func (e *historyEntry) note(text string) {
	if text != "" && !slices.Contains(e.Notes, text) {
		e.Notes = append(e.Notes, text)
	}
}

// garminFailure explains the codes listed in docs/garmin.md for a time that has passed.
func garminFailure(code string) (reason, advice string, key bool) {
	switch {
	case code == "key_expired", code == "key_rejected":
		return "Garmin did not accept the key.", "Create a new key and enter it.", true
	case code == "key_unreadable":
		return "The server could not read the stored key.", "Enter the key again.", true
	case strings.HasSuffix(code, "rate_limited"):
		return "Garmin asked to wait.", "It goes on by itself.", false
	case code == "unreachable", strings.HasPrefix(code, "token_"):
		return "Garmin did not answer.", "It is tried again by itself.", false
	default:
		return "Garmin did not give a part of the data.", "It is tried again by itself.", false
	}
}

// finish puts the entries in order and writes their texts.
func (b book) finish(now time.Time, problems bool) []historyDay {
	var list []historyDay
	today := now.In(b.v.location())
	for _, day := range slices.Backward(slices.Sorted(maps.Keys(b.days))) {
		t, _ := time.ParseInLocation(time.DateOnly, day, b.v.location())
		d := historyDay{Title: weekday(t) + ", " + b.v.show.longDate(t)}
		switch day {
		case today.Format(time.DateOnly):
			d.Title = "Today"
		case today.AddDate(0, 0, -1).Format(time.DateOnly):
			d.Title = "Yesterday"
		}
		for _, e := range b.days[day] {
			e.write(b.v)
			if !problems || e.State == "failed" || e.State == "partly" {
				d.Entries = append(d.Entries, e)
			}
		}
		slices.SortFunc(d.Entries, func(x, y *historyEntry) int {
			return cmp.Or(y.last.Compare(x.last), strings.Compare(x.Source, y.Source), strings.Compare(x.State, y.State))
		})
		if len(d.Entries) > 0 {
			list = append(list, d)
		}
	}
	return list
}

func (e *historyEntry) write(v visitor) {
	e.When = v.between(e.first, e.last)
	switch {
	case e.State == "failed" && e.messages > 0:
		e.Text = counted(e.messages, "message", "messages") + " could not be read."
		e.note("The form is not one that this version of vitalsink knows. The original is kept, so try again after an update.")
		e.More = e.messages - len(e.Failed)
	case e.State == "failed":
		e.Text = "Fetching failed " + times(e.asked) + "."
	case e.State == "waiting":
		e.Text = counted(e.messages, "message", "messages") + " not read yet."
		e.note("This happens by itself, mostly within 20 minutes.")
	case e.State == "arrived" && e.empty() && e.unknown > 0:
		e.State = "kept"
		e.Text = counted(e.unknown, "item", "items") + " kept, not shown."
	case e.State == "arrived" && e.empty():
		e.State = "empty"
		e.Text = "Nothing new."
		if e.messages > 0 {
			e.Text = counted(e.messages, "message", "messages") + " without new values."
		}
	default:
		e.Text = e.text() + "."
	}
	if e.asked > 0 && e.State != "failed" {
		e.Text += " Asked " + times(e.asked) + "."
	}
	if e.rejected > 0 {
		e.note(counted(e.rejected, "value or record was", "values or records were") + " left out as impossible, for example a time in the future. The rest is in.")
	}
	if e.expired > 0 {
		e.note(counted(e.expired, "value", "values") + " came too late, for days whose readings you chose to delete.")
	}
	if e.unknown > 0 {
		if e.State != "kept" {
			e.note(counted(e.unknown, "item", "items") + " kept, not shown.")
		}
		e.note("vitalsink has no place for this kind of data yet. Your download has it, and an update can bring it out.")
	}
	if len(e.Hours) < 2 {
		e.Hours = nil
	}
}

func times(n int) string {
	switch n {
	case 1:
		return "once"
	case 2:
		return "twice"
	}
	return number(float64(n), 0) + " times"
}

// messageID is checked before the database sees what a form sent.
var messageID = regexp.MustCompile(`^[0-9a-f-]{36}$`)

// readAgain parses one failed message at once, or leaves all of them to the background job.
func (a *app) readAgain(w http.ResponseWriter, r *http.Request, v visitor) error {
	ctx := r.Context()
	problems, before, _ := historyPlace(r, v)
	back := func(done string) error {
		http.Redirect(w, r, historyAddress(problems, before, done), http.StatusSeeOther)
		return nil
	}
	if id := r.PostFormValue("message"); id != "" {
		if !messageID.MatchString(id) {
			return back("gone")
		}
		switch err := a.ingester.Again(ctx, v.TenantID, id); {
		case err == nil:
			return back("read")
		case errors.Is(err, ingest.ErrNothingToRead):
			return back("gone")
		case errors.Is(err, ingest.ErrUnparseable):
			return a.historyPage(w, r, v, http.StatusUnprocessableEntity,
				"The message still cannot be read. It is kept, so try again after an update of vitalsink.")
		default:
			return err
		}
	}
	var n int64
	err := a.in(ctx, v, func(tx pgx.Tx) (err error) {
		n, err = ingest.AllAgain(ctx, tx)
		return err
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return back("gone")
	}
	a.soon(ctx, "waiting-messages")
	return back("all")
}

// soon starts a job that would find its new work by itself within minutes. So a failure here
// only means that it takes that long.
func (a *app) soon(ctx context.Context, job string) {
	if err := a.engine.Trigger(ctx, job); err != nil {
		slog.Warn("job not started early", "job", job, "error", db.Safe(err))
	}
}

func (a *app) fetchGarmin(w http.ResponseWriter, r *http.Request, v visitor) error {
	err := a.in(r.Context(), v, func(tx pgx.Tx) error { return garmin.FetchNow(r.Context(), tx) })
	refuse := func(text string) error { return a.historyPage(w, r, v, http.StatusConflict, text) }
	if wait, ok := errors.AsType[*garmin.WaitError](err); ok {
		until := v.clock(&wait.Until)
		if wait.Garmin {
			return refuse("Garmin asked this server to wait. You can fetch again after " + until + ". It also goes on by itself.")
		}
		return refuse("Garmin was asked a moment ago. You can fetch again after " + until + ".")
	}
	switch {
	case errors.Is(err, garmin.ErrNotConnected):
		return refuse("Garmin is not connected.")
	case errors.Is(err, garmin.ErrPaused):
		return refuse("The Garmin key does not work any more. Enter a new one first.")
	case errors.Is(err, garmin.ErrDue):
		// Also if a run was lost. The job looks for due accounts every 5 minutes.
		http.Redirect(w, r, historyAddress(false, "", "due"), http.StatusSeeOther)
		return nil
	case err != nil:
		return err
	}
	a.soon(r.Context(), "garmin-sync")
	http.Redirect(w, r, historyAddress(false, "", "fetch"), http.StatusSeeOther)
	return nil
}
