package garmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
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
		if m.activity {
			continue // they follow the list of activities
		}
		p := state[m.kind]
		// After each success of the hourly sync, or an hour later if that one fails.
		due := p.AskedAt == nil || lastSuccess != nil && p.AskedAt.Before(*lastSuccess) || time.Since(*p.AskedAt) > syncEvery
		if m.once {
			due = p.To == nil || p.To.Before(a.today)
		}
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
		if p.Wait || p.Done {
			continue
		}
		if m.activity {
			if !imported {
				continue
			}
			if left, err := s.ofActivities(ctx, a, m, p); left || err != nil {
				return left, err
			}
			continue
		}
		if p.From == nil {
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

// lastDays fetches, oldest first, from three days before the last time until today.
func (s *Service) lastDays(ctx context.Context, a account, m more, p progress) error {
	from := a.today.AddDate(0, 0, -againDays)
	if p.To != nil {
		from = p.To.AddDate(0, 0, -againDays)
	}
	if m.once {
		from = a.today
	}
	for !from.After(a.today) {
		to := from.AddDate(0, 0, max(m.days, 1)-1)
		if to.After(a.today) {
			to = a.today
		}
		seen, err := s.ask(ctx, a, m, p, from, to)
		if err != nil {
			return s.postpone(ctx, a, m.kind, err, p.Seen, false)
		}
		p.Seen = p.Seen || seen
		err = s.inTenant(ctx, a.tenant, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO garmin_kind AS k (tenant_id, kind, asked_at, asked_from, asked_to, seen, done)
				VALUES ($1, $2, CASE WHEN $6 THEN $7::timestamptz END, $3, $4, $5, $8)
				ON CONFLICT (tenant_id, kind) DO UPDATE SET asked_at = coalesce(excluded.asked_at, k.asked_at),
					asked_from = coalesce(k.asked_from, excluded.asked_from), asked_to = excluded.asked_to,
					seen = k.seen OR excluded.seen, problem = NULL`,
				a.tenant, m.kind, from, to, seen, to.Equal(a.today), a.started, m.once)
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
	from := p.From.AddDate(0, 0, -m.days)
	if from.Before(floor) {
		from = floor
	}
	if !to.Before(from) {
		seen, err := s.ask(ctx, a, m, p, from, to)
		if s.again(err, p) {
			return s.postpone(ctx, a, m.kind, err, p.Seen, true)
		}
		if err != nil {
			slog.Warn("garmin did not give one kind of data for some days", "tenant", a.tenant, "kind", m.kind)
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

// again reports whether a failed step of the history has to wait for another try. A kind that
// has worked is not stopped for good by a single day that Garmin cannot give.
func (s *Service) again(err error, p progress) bool {
	f, ok := errors.AsType[*failure](err)
	if err == nil || !ok || f.stop {
		return err != nil
	}
	return p.Tries+1 < maxImportTries || !f.temporary() && !p.Seen
}

// postpone notes that a kind failed and lets the others go on. A failure that stops all is
// returned.
func (s *Service) postpone(ctx context.Context, a account, kind string, cause error, seen, history bool) error {
	f, ok := errors.AsType[*failure](cause)
	if !ok || f.stop {
		return cause
	}
	wait, tries := retryAfter, 0
	switch {
	case history && (seen || f.temporary()):
		tries = 1
	case f.temporary():
	case seen:
		wait = 24 * time.Hour
	default:
		wait = refusedPause
	}
	return s.inTenant(ctx, a.tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO garmin_kind AS k (tenant_id, kind, next_at, tries, problem) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (tenant_id, kind) DO UPDATE SET next_at = excluded.next_at, tries = k.tries + excluded.tries, problem = excluded.problem`,
			a.tenant, kind, time.Now().Add(wait), tries, f.code)
		return err
	})
}

// ofActivities asks for what the list of activities does not have, newest first. An activity
// that changed is asked again. It returns false if nothing is left.
func (s *Service) ofActivities(ctx context.Context, a account, m more, p progress) (left bool, err error) {
	type todo struct {
		ID  string
		Sum []byte
	}
	var list []todo
	marker := m.kind + "-of" // the state of the activity for which this was asked
	err = s.inTenant(ctx, a.tenant, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, `SELECT l.subject, l.sha256 FROM garmin_answer l WHERE l.kind = $1 AND l.subject ~ '^[0-9]{1,18}$' AND NOT EXISTS (
				SELECT FROM garmin_answer d WHERE d.tenant_id = l.tenant_id AND d.kind = $2 AND d.subject = l.subject AND d.sha256 = l.sha256)
			ORDER BY l.subject::bigint DESC LIMIT 20`, kindActivity, marker)
		list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[todo])
		return err
	})
	if err != nil || len(list) == 0 {
		return false, err
	}
	for _, x := range list {
		seen, err := s.ofActivity(ctx, a, m, x.ID)
		if s.again(err, p) {
			return true, s.postpone(ctx, a, m.kind, err, p.Seen, true)
		}
		if err != nil {
			slog.Warn("garmin did not give one kind of data for an activity", "tenant", a.tenant, "kind", m.kind)
		}
		if err := s.remember(ctx, a.tenant, marker, x.ID, x.Sum); err != nil {
			return false, err
		}
		p.Seen, p.Tries = p.Seen || seen, 0
		err = s.inTenant(ctx, a.tenant, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO garmin_kind (tenant_id, kind, asked_at, seen) VALUES ($1, $2, now(), $3)
				ON CONFLICT (tenant_id, kind) DO UPDATE SET asked_at = now(), seen = excluded.seen, tries = 0, problem = NULL`, a.tenant, m.kind, p.Seen)
			return err
		})
		if err != nil {
			return false, err
		}
	}
	return true, nil
}

// ofActivity stores the answers for one activity and its parts. The parts of a multisport
// activity, such as the swim of a triathlon, are not in the list.
func (s *Service) ofActivity(ctx context.Context, a account, m more, id string) (seen bool, err error) {
	ids := []string{id}
	for i := 0; i < len(ids); i++ {
		if err := s.hold(ctx); err != nil {
			return seen, err
		}
		path, query := m.path(ids[i], "", "")
		body, err := s.client.get(ctx, a.tenant, a.key, path, query)
		if err != nil {
			return seen, err
		}
		if empty(body) {
			continue
		}
		seen = true
		if err := s.receive(ctx, a.tenant, &outcome{}, m.kind, ids[i], body); err != nil {
			return seen, err
		}
		var parent struct {
			Metadata struct {
				Children []int64 `json:"childIds"`
			} `json:"metadataDTO"`
		}
		if i == 0 && json.Unmarshal(body, &parent) == nil {
			for _, child := range parent.Metadata.Children {
				ids = append(ids, strconv.FormatInt(child, 10))
			}
		}
	}
	return seen, nil
}

// ask fetches one kind with a single request and stores the answer if it is new. It returns
// whether there was any data.
func (s *Service) ask(ctx context.Context, a account, m more, p progress, first, last time.Time) (seen bool, err error) {
	from, to := first.Format(time.DateOnly), last.Format(time.DateOnly)
	subject := to
	switch {
	case m.once:
		subject = "now"
	case m.days > 1 && !m.latest:
		subject = from + ".." + to
	}
	if err := s.hold(ctx); err != nil {
		return false, err
	}
	path, query := m.path(from, to, a.today.Format(time.DateOnly))
	body, missing, err := s.client.find(ctx, a.tenant, a.key, path, query)
	if err != nil {
		return false, err
	}
	// For a day, 404 can mean that there is nothing. For weeks or a setting without a single
	// answer so far it more likely means that the address is not for this account.
	if missing && m.days != 1 && !m.latest && !p.Seen {
		return false, &failure{code: "http_404", status: http.StatusNotFound}
	}
	if empty(body) {
		return false, nil
	}
	if err := s.receive(ctx, a.tenant, &outcome{}, m.kind, subject, body); err != nil {
		return false, err
	}
	if !m.shown {
		return true, nil
	}
	b, err := parse(ingest.Message{Kind: m.kind, Subject: subject, Body: body})
	return err == nil && len(b.Readings) > 0, nil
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
