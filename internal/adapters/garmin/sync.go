package garmin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/jobs"
)

const (
	// A watch can reach Garmin late, and Garmin corrects days afterwards.
	againDays = 3
	// A longer break is filled by the import, so that it does not hold up other tenants.
	maxSyncDays = 14
	importDays  = 7
	// A year without data is the start of the history.
	maxEmptyDays = 365
	// A week that keeps failing for part of the data is given up, or it would block the rest.
	maxImportTries = 5
	retryAfter     = 15 * time.Minute
	pageSize       = 100
)

// Every 5 minutes the job looks who is due. 55 minutes make that an hour at most.
const syncEvery = 55 * time.Minute

// The engine stops a job after an hour.
const importTime = 50 * time.Minute

// Service runs the two jobs.
type Service struct {
	in     *ingest.Ingester
	box    *Box
	client *client
}

// New uses the pool of the Ingester, which has the service role.
func New(in *ingest.Ingester, box *Box) *Service {
	return &Service{in, box, newClient(in.Pool)}
}

// Jobs returns the hourly sync, the history import, and what fetches all other kinds. They
// are separate jobs, so that a long history never delays new data.
func (s *Service) Jobs() []jobs.Job {
	return []jobs.Job{
		{Name: "garmin-sync", Every: 5 * time.Minute, Run: s.Sync},
		{Name: "garmin-import", Every: 5 * time.Minute, Run: s.Import},
		{Name: "garmin-more", Every: 5 * time.Minute, Run: s.More},
	}
}

// Sync fetches the last days of every tenant that is due. Problems with Garmin are noted for
// the tenant. Only faults of our own fail the job.
func (s *Service) Sync(ctx context.Context) error {
	tenants, err := s.due(ctx, false)
	if err != nil {
		return err
	}
	var errs []error
	for _, tenant := range tenants {
		if err := s.syncTenant(ctx, tenant); err != nil {
			errs = append(errs, fmt.Errorf("garmin sync of tenant %s: %w", tenant, db.Safe(err)))
		}
		if ctx.Err() != nil {
			break
		}
	}
	return errors.Join(errs...)
}

// Import fetches the history, one week per tenant in turn, newest first.
func (s *Service) Import(ctx context.Context) error {
	stop := time.Now().Add(importTime)
	for {
		tenants, err := s.due(ctx, true)
		if err != nil || len(tenants) == 0 {
			return err
		}
		for _, tenant := range tenants {
			if time.Now().After(stop) {
				return nil // the next run continues
			}
			if err := s.importWeek(ctx, tenant); err != nil {
				return fmt.Errorf("garmin import of tenant %s: %w", tenant, db.Safe(err))
			}
		}
	}
}

func (s *Service) due(ctx context.Context, history bool) ([]string, error) {
	rows, _ := s.in.Pool.Query(ctx, "SELECT t::text FROM tenants_with_garmin($1) t", history)
	tenants, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("find garmin tenants: %w", db.Safe(err))
	}
	return tenants, nil
}

type account struct {
	tenant, key  string
	started      time.Time
	expires      time.Time
	today        time.Time  // in the tenant's time zone
	lastDay      *time.Time // of the last success
	importedFrom time.Time
	importUntil  *time.Time
	emptyDays    int
	tries        int
}

func (s *Service) load(ctx context.Context, tenant string) (account, error) {
	a := account{tenant: tenant, started: time.Now()}
	var sealed []byte
	err := s.inTenant(ctx, tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT k.sealed, a.key_expires_at, (now() AT TIME ZONE t.time_zone)::date,
				(a.last_success_at AT TIME ZONE t.time_zone)::date, a.imported_from, a.import_until, a.import_empty_days, a.import_tries
			FROM garmin_account a JOIN garmin_key k USING (tenant_id) JOIN tenant t ON t.id = a.tenant_id`).
			Scan(&sealed, &a.expires, &a.today, &a.lastDay, &a.importedFrom, &a.importUntil, &a.emptyDays, &a.tries)
	})
	if err != nil {
		return a, err
	}
	a.key, err = s.box.open(tenant, sealed)
	if err != nil {
		return a, &failure{code: "key_unreadable", stop: true}
	}
	return a, nil
}

func (s *Service) inTenant(ctx context.Context, tenant string, fn func(pgx.Tx) error) error {
	return db.InTenant(ctx, s.in.Pool, tenant, fn)
}

func (s *Service) syncTenant(ctx context.Context, tenant string) error {
	a, err := s.load(ctx, tenant)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // disconnected in the meantime
	}
	var got outcome
	first := a.today.AddDate(0, 0, -againDays)
	limit := a.today.AddDate(0, 0, -maxSyncDays)
	missing := false
	if err == nil {
		if a.lastDay != nil {
			first = a.lastDay.AddDate(0, 0, -againDays)
		}
		if missing = first.Before(limit); missing {
			first = limit
		}
		got, err = s.fetch(ctx, a, first, a.today)
	}
	if done, err := s.stopped(ctx, a, got, err, "next_sync_at"); done {
		return err
	}
	if got.failed != "" {
		return s.note(ctx, a, got, got.failed, false, "next_sync_at", a.started.Add(retryAfter))
	}
	return s.inTenant(ctx, tenant, func(tx pgx.Tx) error {
		if missing {
			// The import has to go over the break. An import that was not finished keeps its goal.
			_, err := tx.Exec(ctx, `UPDATE garmin_account a SET imported_from = $1, import_empty_days = 0, import_tries = 0,
					import_next_at = now(), import_done = false,
					import_until = CASE WHEN import_done THEN (last_success_at AT TIME ZONE t.time_zone)::date - $2::int ELSE import_until END
				FROM tenant t WHERE t.id = a.tenant_id`, first, againDays)
			if err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `UPDATE garmin_account SET last_success_at = $1, next_sync_at = $2,
			last_error = coalesce(nullif($3, ''), last_error), last_error_at = CASE WHEN $3 = '' THEN last_error_at ELSE $1 END`,
			a.started, a.started.Add(syncEvery), got.refused)
		if err != nil {
			return err
		}
		return logRun(ctx, tx, a, got, false, got.refused)
	})
}

func (s *Service) importWeek(ctx context.Context, tenant string) error {
	a, err := s.load(ctx, tenant)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	last := a.importedFrom.AddDate(0, 0, -1)
	first := a.importedFrom.AddDate(0, 0, -importDays)
	if a.importUntil != nil && first.Before(*a.importUntil) {
		first = *a.importUntil
	}
	var got outcome
	if err == nil && !last.Before(first) {
		got, err = s.fetch(ctx, a, first, last)
	}
	if done, err := s.stopped(ctx, a, got, err, "import_next_at"); done {
		return err
	}
	if got.failed != "" {
		if a.tries+1 < maxImportTries {
			err := s.inTenant(ctx, tenant, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, "UPDATE garmin_account SET import_tries = import_tries + 1")
				return err
			})
			if err != nil {
				return err
			}
			return s.note(ctx, a, got, got.failed, false, "import_next_at", time.Now().Add(retryAfter))
		}
		slog.Warn("garmin import left out part of a week", "tenant", tenant, "error", got.failed)
	}
	empty := a.emptyDays + int(last.Sub(first).Hours()/24) + 1
	if got.found {
		empty = 0
	}
	end := empty >= maxEmptyDays || first.Year() < 2000 // before any device that Garmin Connect supports
	if a.importUntil != nil {
		end = !first.After(*a.importUntil)
	}
	return s.inTenant(ctx, tenant, func(tx pgx.Tx) error {
		// The sync may have moved the start meanwhile. Then this week does not count.
		_, err := tx.Exec(ctx, `UPDATE garmin_account SET imported_from = least(imported_from, $1), import_empty_days = $2,
			import_tries = 0, import_done = $3 WHERE imported_from = $4`, first, empty, end, a.importedFrom)
		return err
	})
}

// stopped handles what ended a run early. It returns false if nothing did.
func (s *Service) stopped(ctx context.Context, a account, got outcome, err error, next string) (bool, error) {
	if err == nil {
		return false, nil
	}
	f, ok := errors.AsType[*failure](err)
	if !ok || ctx.Err() != nil {
		return true, err
	}
	code, pause, at := f.code, f.code == "key_unreadable", time.Now().Add(retryAfter)
	switch refused := f.status == http.StatusBadRequest || f.status == http.StatusForbidden; {
	case f.status == http.StatusUnauthorized || refused && time.Now().After(a.expires):
		pause, code = true, "key_rejected"
		if time.Now().After(a.expires) {
			code = "key_expired"
		}
	case !f.until.IsZero():
		at = f.until
	}
	return true, s.note(ctx, a, got, code, pause, next, at)
}

// note records an error. next is one of the two columns that hold the time of the next try.
func (s *Service) note(ctx context.Context, a account, got outcome, code string, pause bool, next string, at time.Time) error {
	slog.Warn("garmin did not answer as expected", "tenant", a.tenant, "error", code, "paused", pause)
	return s.inTenant(ctx, a.tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE garmin_account SET last_error = $1, last_error_at = now(), paused = paused OR $2, "+next+" = $3",
			code, pause, at)
		if err != nil {
			return err
		}
		return logRun(ctx, tx, a, got, true, code)
	})
}

// logRun keeps for the history that Garmin was asked. The import calls it only for failures,
// because a long history would fill the list with one line per week.
func logRun(ctx context.Context, tx pgx.Tx, a account, got outcome, failed bool, problem string) error {
	if _, err := tx.Exec(ctx, "DELETE FROM garmin_run WHERE started_at < now() - interval '90 days'"); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO garmin_run (tenant_id, started_at, answers, failed, problem)
		VALUES ($1, $2, $3, $4, nullif($5, '')) ON CONFLICT DO NOTHING`, a.tenant, a.started, got.stored, failed, problem)
	return err
}

// outcome of several requests. Each kind of data can fail without the others.
type outcome struct {
	stored  int    // answers that were new
	found   bool   // there was data of a person, not only empty answers
	failed  string // code of the last failure that another try may solve
	refused string // code of the last failure that stays
}

// fetch gets everything from first to last. It returns an error only if going on is useless.
func (s *Service) fetch(ctx context.Context, a account, first, last time.Time) (outcome, error) {
	var o outcome
	from, to := first.Format(time.DateOnly), last.Format(time.DateOnly)
	if err := s.activities(ctx, a, &o, from, to); err != nil {
		return o, err
	}
	list := []struct{ kind, subject, path, param string }{
		{kindWeight, from + ".." + to, "/weight-service/weight/range/" + from + "/" + to, "includeAll=true"},
	}
	for day := last; !day.Before(first); day = day.AddDate(0, 0, -1) {
		d := day.Format(time.DateOnly)
		list = append(list, []struct{ kind, subject, path, param string }{
			{kindHeartRate, d, "/wellness-service/wellness/dailyHeartRate", "date=" + d},
			{kindDay, d, "/usersummary-service/usersummary/daily", "calendarDate=" + d},
			{kindSleep, d, "/sleep-service/sleep/dailySleep", "date=" + d},
			{kindHRV, d, "/hrv-service/hrv/" + d, ""},
		}...)
	}
	for _, r := range list {
		query, err := url.ParseQuery(r.param)
		if err != nil {
			return o, err
		}
		body, err := s.client.get(ctx, a.tenant, a.key, r.path, query)
		if err := o.note(r.kind, err); err != nil {
			return o, err
		}
		if body == nil {
			continue
		}
		if err := s.receive(ctx, a.tenant, &o, r.kind, r.subject, body); err != nil {
			return o, err
		}
		// Energy at rest exists for days without a watch too.
		if b, err := parse(ingest.Message{Kind: r.kind, Body: body}); err == nil && r.kind != kindDay && len(b.Readings)+len(b.Sessions) > 0 {
			o.found = true
		}
	}
	return o, nil
}

// note keeps a failure that concerns only one request, and returns the others.
func (o *outcome) note(kind string, err error) error {
	f, ok := errors.AsType[*failure](err)
	if !ok || f.stop {
		return err
	}
	code := strings.ReplaceAll(kind, "-", "_") + "_" + f.code
	if f.temporary() {
		o.failed = code
	} else {
		o.refused = code
	}
	return nil
}

func (s *Service) activities(ctx context.Context, a account, o *outcome, from, to string) error {
	for start := 0; ; start += pageSize {
		body, err := s.client.get(ctx, a.tenant, a.key, "/activitylist-service/activities/search/activities", url.Values{
			"startDate": {from}, "endDate": {to}, "start": {strconv.Itoa(start)}, "limit": {strconv.Itoa(pageSize)}})
		if err := o.note(kindActivities, err); err != nil || body == nil {
			return err
		}
		if err := s.receive(ctx, a.tenant, o, kindActivities, fmt.Sprintf("%s..%s/%d", from, to, start), body); err != nil {
			return err
		}
		var page []json.RawMessage
		if json.Unmarshal(body, &page) != nil {
			o.refused = "activities_unreadable"
			return nil
		}
		for _, item := range page {
			o.found = true
			if err := s.activity(ctx, a, o, item); err != nil {
				return err
			}
		}
		if len(page) < pageSize {
			return nil
		}
	}
}

// activity stores one activity with its file. The file is only fetched when the activity is
// new or changed, or when it was missing so far.
func (s *Service) activity(ctx context.Context, a account, o *outcome, item []byte) error {
	var l struct {
		ID int64 `json:"activityId"`
	}
	if json.Unmarshal(item, &l) != nil || l.ID <= 0 {
		o.refused = "activities_unreadable"
		return nil
	}
	var message bytes.Buffer
	if err := json.Compact(&message, item); err != nil {
		return errors.New("compact activity")
	}
	id := strconv.FormatInt(l.ID, 10)
	sum := sha256.Sum256(message.Bytes())
	known, err := s.answered(ctx, a.tenant, kindActivity, id)
	if err != nil {
		return err
	}
	file, err := s.answered(ctx, a.tenant, kindFile, id)
	if err != nil {
		return err
	}
	same := bytes.Equal(known, sum[:])
	if same && file != nil {
		return nil
	}
	body, err := s.client.get(ctx, a.tenant, a.key, "/download-service/files/activity/"+id, nil)
	if err := o.note(kindFile, err); err != nil {
		return err
	}
	// A new message replaces the session, so it must not take away a curve that is there.
	if body == nil && (same || file != nil) {
		return nil
	}
	message.Write(body)
	if err := s.store(ctx, a.tenant, o, kindActivity, id, message.Bytes()); err != nil {
		return err
	}
	if err := s.remember(ctx, a.tenant, kindActivity, id, sum[:]); err != nil || body == nil {
		return err
	}
	fileSum := sha256.Sum256(body)
	return s.remember(ctx, a.tenant, kindFile, id, fileSum[:])
}

// kindFile only marks in garmin_answer that the file of an activity was stored.
const kindFile = "activity-file"

// receive stores an answer unless it is the same as last time.
func (s *Service) receive(ctx context.Context, tenant string, o *outcome, kind, subject string, body []byte) error {
	sum := sha256.Sum256(body)
	known, err := s.answered(ctx, tenant, kind, subject)
	if err != nil || bytes.Equal(known, sum[:]) {
		return err
	}
	if err := s.store(ctx, tenant, o, kind, subject, body); err != nil {
		return err
	}
	// After storing: a crash in between stores the answer twice, which does no harm.
	return s.remember(ctx, tenant, kind, subject, sum[:])
}

func (s *Service) store(ctx context.Context, tenant string, o *outcome, kind, subject string, body []byte) error {
	_, err := s.in.Receive(ctx, tenant, ingest.Message{Adapter: Name, Kind: kind, Subject: subject, Body: body})
	if errors.Is(err, ingest.ErrUnparseable) {
		slog.Warn("a garmin answer is stored but cannot be parsed", "tenant", tenant, "kind", kind)
		err = nil
	}
	if err == nil {
		o.stored++
	}
	return err
}

func (s *Service) answered(ctx context.Context, tenant, kind, subject string) (sum []byte, err error) {
	err = s.inTenant(ctx, tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT sha256 FROM garmin_answer WHERE kind = $1 AND subject = $2", kind, subject).Scan(&sum)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return sum, err
}

func (s *Service) remember(ctx context.Context, tenant, kind, subject string, sum []byte) error {
	return s.inTenant(ctx, tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO garmin_answer (tenant_id, kind, subject, sha256) VALUES ($1, $2, $3, $4)
			ON CONFLICT (tenant_id, kind, subject) DO UPDATE SET sha256 = excluded.sha256`, tenant, kind, subject, sum)
		return err
	})
}
