package garmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Everything besides the kinds in fetch. Each kind has a row in garmin_kind with its own
// progress. So a kind that a new version adds gets its whole history also where the import
// is over, and one that Garmin refuses stops no other.

const (
	// A kind that Garmin refuses is probably not for this account. But that can change.
	refusedPause = 7 * 24 * time.Hour
	// How long to wait for the hourly sync, which always goes first.
	holdFor = 10 * time.Minute
)

// more is a kind of data that the hourly sync does not wait for.
type more struct {
	kind  string
	days  int  // how many days one request can cover
	shown bool // the pages have it, so its history does not wait for the import
	path  func(from, to string) (string, url.Values)
}

// moreKinds are in the order in which they are fetched.
var moreKinds = []more{
	{kindVO2Max, 28, true, func(from, to string) (string, url.Values) {
		return "/metrics-service/metrics/maxmet/daily/" + from + "/" + to, nil
	}},
}

// errHeld ends a run because the hourly sync still waits. The next run continues.
var errHeld = errors.New("the hourly sync goes first")

// More fetches the last days of all these kinds after each hourly sync, and their history.
func (s *Service) More(ctx context.Context) error {
	stop := time.Now().Add(importTime)
	for {
		rows, _ := s.in.Pool.Query(ctx, "SELECT t::text FROM tenants_with_more_garmin() t")
		tenants, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return fmt.Errorf("find garmin tenants: %w", db.Safe(err))
		}
		again := false
		for _, tenant := range tenants {
			if time.Now().After(stop) {
				return nil
			}
			left, err := s.moreTurn(ctx, tenant)
			if errors.Is(err, errHeld) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("garmin kinds of tenant %s: %w", tenant, db.Safe(err))
			}
			again = again || left
		}
		if !again {
			return nil
		}
	}
}

// progress is one row of garmin_kind.
type progress struct {
	Kind      string
	AskedAt   *time.Time
	From, To  *time.Time
	EmptyDays int
	Done      bool
	Seen      bool
	Tries     int
	Wait      bool // next_at is in the future
}

// moreTurn does a limited part of the work of one tenant. It returns whether some is left.
func (s *Service) moreTurn(ctx context.Context, tenant string) (left bool, err error) {
	a, err := s.load(ctx, tenant)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err == nil {
		left, err = s.turnOf(ctx, a)
	}
	f, ok := errors.AsType[*failure](err)
	if !ok || ctx.Err() != nil {
		return left, err
	}
	if f.status == http.StatusUnauthorized || f.code == "key_unreadable" {
		_, err := s.stopped(ctx, a, outcome{}, f, "more_next_at")
		return false, err
	}
	// Garmin is away or asked to wait. The hourly sync meets the same and tells the person.
	at := time.Now().Add(retryAfter)
	if !f.until.IsZero() {
		at = f.until
	}
	return false, s.inTenant(ctx, tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE garmin_account SET more_next_at = $1", at)
		return err
	})
}

func (s *Service) turnOf(ctx context.Context, a account) (left bool, err error) {
	var lastSuccess *time.Time
	var imported bool
	var state map[string]progress
	err = s.inTenant(ctx, a.tenant, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT last_success_at, import_done FROM garmin_account").Scan(&lastSuccess, &imported); err != nil {
			return err
		}
		rows, _ := tx.Query(ctx, `SELECT kind, asked_at, asked_from, asked_to, empty_days, done, seen, tries, next_at > now() FROM garmin_kind`)
		list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[progress])
		state = map[string]progress{}
		for _, p := range list {
			state[p.Kind] = p
		}
		return err
	})
	if err != nil {
		return false, err
	}
	for _, m := range moreKinds {
		p := state[m.kind]
		// After each success of the hourly sync, or an hour later if that one fails.
		due := p.AskedAt == nil || lastSuccess != nil && p.AskedAt.Before(*lastSuccess) || time.Since(*p.AskedAt) > syncEvery
		if p.Wait || !due {
			continue
		}
		if err := s.lastDays(ctx, a, m, p); err != nil {
			return false, err
		}
		left = true
	}
	if left {
		return true, nil // the history goes on with what is stored now
	}
	var floor time.Time
	for _, m := range moreKinds {
		p := state[m.kind]
		if p.Wait || p.Done || p.From == nil {
			continue
		}
		if !imported && (!m.shown || p.EmptyDays >= maxEmptyDays) {
			continue // the import finds out how far back this account goes
		}
		if imported && floor.IsZero() {
			if floor, err = s.start(ctx, a); err != nil {
				return false, err
			}
		}
		return true, s.earlier(ctx, a, m, p, floor)
	}
	return false, nil
}

// start is the first day that can have data. After a break, imported_from is the end of the
// gap that was filled last, so the data itself is asked too.
func (s *Service) start(ctx context.Context, a account) (first time.Time, err error) {
	err = s.inTenant(ctx, a.tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT least(a.imported_from, (SELECT min(day) FROM summary y JOIN source o ON o.tenant_id = y.tenant_id AND o.id = y.source_id
				WHERE o.provider = $1 AND y.hour_at IS NULL)) FROM garmin_account a`, source.Provider).Scan(&first)
	})
	return first, err
}

// lastDays fetches from three days before the last time until today.
func (s *Service) lastDays(ctx context.Context, a account, m more, p progress) error {
	from := a.today.AddDate(0, 0, -againDays)
	if p.To != nil {
		from = p.To.AddDate(0, 0, -againDays)
	}
	for !from.After(a.today) {
		to := from.AddDate(0, 0, max(m.days, importDays)-1)
		if to.After(a.today) {
			to = a.today
		}
		seen, err := s.ask(ctx, a, m, p, from, to)
		if err != nil {
			return s.postpone(ctx, a, m.kind, err, false)
		}
		p.Seen = p.Seen || seen
		err = s.inTenant(ctx, a.tenant, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO garmin_kind AS k (tenant_id, kind, asked_at, asked_from, asked_to, seen)
				VALUES ($1, $2, CASE WHEN $6 THEN $7::timestamptz END, $3, $4, $5)
				ON CONFLICT (tenant_id, kind) DO UPDATE SET asked_at = coalesce(excluded.asked_at, k.asked_at),
					asked_from = coalesce(k.asked_from, excluded.asked_from), asked_to = excluded.asked_to,
					seen = k.seen OR excluded.seen, problem = NULL`,
				a.tenant, m.kind, from, to, seen, to.Equal(a.today), a.started)
			return err
		})
		if err != nil {
			return err
		}
		from = to.AddDate(0, 0, 1)
	}
	return nil
}

// earlier fetches the next part of the history. floor is zero as long as the import runs.
func (s *Service) earlier(ctx context.Context, a account, m more, p progress, floor time.Time) error {
	to := p.From.AddDate(0, 0, -1)
	from := p.From.AddDate(0, 0, -max(m.days, importDays))
	if from.Before(floor) {
		from = floor
	}
	if !to.Before(from) {
		seen, err := s.ask(ctx, a, m, p, from, to)
		if err != nil && (!temporary(err) || p.Tries+1 < maxImportTries) {
			return s.postpone(ctx, a, m.kind, err, true)
		}
		if err != nil {
			slog.Warn("garmin history left out some days of one kind", "tenant", a.tenant, "kind", m.kind)
		}
		p.EmptyDays += int(to.Sub(from).Hours()/24) + 1
		if seen {
			p.Seen, p.EmptyDays = true, 0
		}
	} else {
		from = *p.From
	}
	return s.inTenant(ctx, a.tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE garmin_kind SET asked_from = $2, empty_days = $3, seen = $4, done = $5, tries = 0, problem = NULL WHERE kind = $1`,
			m.kind, from, p.EmptyDays, p.Seen, !floor.IsZero() && !from.After(floor))
		return err
	})
}

func temporary(err error) bool {
	f, ok := errors.AsType[*failure](err)
	return ok && !f.stop && f.temporary()
}

// postpone notes that a kind failed and lets the others go on. A failure that stops all is
// returned.
func (s *Service) postpone(ctx context.Context, a account, kind string, cause error, history bool) error {
	f, ok := errors.AsType[*failure](cause)
	if !ok || f.stop {
		return cause
	}
	at, tries := time.Now().Add(refusedPause), 0
	if f.temporary() {
		if at = time.Now().Add(retryAfter); history {
			tries = 1
		}
	}
	return s.inTenant(ctx, a.tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO garmin_kind AS k (tenant_id, kind, next_at, tries, problem) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (tenant_id, kind) DO UPDATE SET next_at = excluded.next_at, tries = k.tries + excluded.tries, problem = excluded.problem`,
			a.tenant, kind, at, tries, f.code)
		return err
	})
}

// ask fetches one kind for some days, newest first, and stores what is new. It returns
// whether there was any data.
func (s *Service) ask(ctx context.Context, a account, m more, p progress, first, last time.Time) (seen bool, err error) {
	for to := last; !to.Before(first); to = to.AddDate(0, 0, -m.days) {
		from := to.AddDate(0, 0, 1-m.days)
		if from.Before(first) {
			from = first
		}
		subject := from.Format(time.DateOnly)
		if m.days > 1 {
			subject += ".." + to.Format(time.DateOnly)
		}
		path, query := m.path(from.Format(time.DateOnly), to.Format(time.DateOnly))
		if err := s.hold(ctx); err != nil {
			return seen, err
		}
		body, missing, err := s.client.find(ctx, a.tenant, a.key, path, query)
		if err != nil {
			return seen, err
		}
		// For a day, 404 can mean that there is nothing. For weeks without a single answer so
		// far it more likely means that the address is wrong or not for this account.
		if missing && m.days > 1 && !p.Seen && !seen {
			return seen, &failure{code: "http_404", status: http.StatusNotFound}
		}
		if empty(body) {
			continue
		}
		var o outcome
		if err := s.receive(ctx, a.tenant, &o, m.kind, subject, body); err != nil {
			return seen, err
		}
		if m.shown {
			b, err := parse(ingest.Message{Kind: m.kind, Subject: subject, Body: body})
			seen = seen || err == nil && len(b.Readings) > 0
		} else {
			seen = true
		}
	}
	return seen, nil
}

// empty reports whether an answer says nothing at all.
func empty(body []byte) bool {
	if len(body) > 16 {
		return false
	}
	var v any
	if len(body) > 0 && json.Unmarshal(body, &v) != nil {
		return false
	}
	switch v := v.(type) {
	case nil:
		return true
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	}
	return false
}

// hold waits while an hourly sync is due or running, for any tenant.
func (s *Service) hold(ctx context.Context) error {
	for until := time.Now().Add(holdFor); ; {
		due, err := s.due(ctx, false)
		if err != nil || len(due) == 0 {
			return err
		}
		if time.Now().After(until) {
			return errHeld
		}
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
