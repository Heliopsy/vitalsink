package ingest

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/db"
)

// Filter picks messages. Empty fields do not limit anything.
type Filter struct {
	Adapter, Status string
	From, To        time.Time // by time of arrival. From is included, To is not
}

// Replayed counts messages. Skipped ones have no parser and stay as they are.
type Replayed struct{ Parsed, Failed, Skipped int }

// Replay parses stored messages again, in the order they came. It is safe to repeat and
// stops at the first temporary fault.
func (in *Ingester) Replay(ctx context.Context, tenantID string, f Filter) (Replayed, error) {
	var done Replayed
	if f.To.IsZero() {
		f.To = time.Now() // otherwise it could chase new messages forever
	}
	last := Message{ReceivedAt: f.From, id: "00000000-0000-0000-0000-000000000000"}
	if f.From.IsZero() {
		last.ReceivedAt = time.Unix(0, 0)
	}
	for {
		m, err := in.next(ctx, tenantID, f, last)
		if errors.Is(err, pgx.ErrNoRows) {
			return done, nil
		}
		if err != nil {
			return done, fmt.Errorf("read original: %w", err)
		}
		_, err = in.process(ctx, tenantID, m)
		switch {
		case err == nil:
			done.Parsed++
		case errors.Is(err, ErrUnparseable):
			done.Failed++
		case errors.Is(err, errNoParser):
			done.Skipped++
		default:
			return done, fmt.Errorf("message %s: %w", m.id, err)
		}
		last = m
	}
}

// next loads one message at a time, because bodies can be large.
func (in *Ingester) next(ctx context.Context, tenantID string, f Filter, last Message) (Message, error) {
	var m Message
	err := db.InTenant(ctx, in.Pool, tenantID, func(tx pgx.Tx) error {
		// The first comparison lets PostgreSQL skip partitions, the second one continues.
		return tx.QueryRow(ctx, `
			SELECT id::text, received_at, adapter, kind, coalesce(credential_id::text, ''), body FROM raw_message
			WHERE tenant_id = $1 AND received_at >= $2 AND (received_at, id) > ($2, $3::uuid) AND received_at < $4
				AND ($5 = '' OR adapter = $5) AND ($6 = '' OR status = $6)
			ORDER BY received_at, id LIMIT 1`,
			tenantID, last.ReceivedAt, last.id, f.To, f.Adapter, f.Status).
			Scan(&m.id, &m.ReceivedAt, &m.Adapter, &m.Kind, &m.DeviceID, &m.Body)
	})
	return m, err
}

// AdapterStatus sums up the messages of one tenant and adapter.
type AdapterStatus struct {
	Tenant, Adapter string
	LastMessage     time.Time
	Messages        int
	Waiting         int // stored, but not parsed yet
	Failed          int
	Rejected        int   // items left out because they cannot be right
	Bytes           int64 // size of the originals as stored, compressed
}

// UnknownType is a type that no parser or metric covers yet.
type UnknownType struct {
	Tenant, Adapter, Name string
	Count                 int64
}

// Status reads all tenants, so it needs the operator role.
func Status(ctx context.Context, pool *pgxpool.Pool) ([]AdapterStatus, []UnknownType, error) {
	rows, err := pool.Query(ctx, `
		SELECT t.name, m.adapter, max(m.received_at), count(*),
			count(*) FILTER (WHERE m.status = 'stored'), count(*) FILTER (WHERE m.status = 'failed'),
			sum(m.rejected), sum(pg_column_size(m.body))
		FROM raw_message m JOIN tenant t ON t.id = m.tenant_id
		GROUP BY t.name, m.adapter ORDER BY t.name, m.adapter`)
	if err != nil {
		return nil, nil, err
	}
	adapters, err := pgx.CollectRows(rows, pgx.RowToStructByPos[AdapterStatus])
	if err != nil {
		return nil, nil, err
	}
	rows, err = pool.Query(ctx, `
		SELECT t.name, m.adapter, u.key, sum(u.value::bigint)::bigint
		FROM raw_message m JOIN tenant t ON t.id = m.tenant_id CROSS JOIN jsonb_each_text(m.unknown) u
		GROUP BY t.name, m.adapter, u.key ORDER BY t.name, m.adapter, 4 DESC, u.key`)
	if err != nil {
		return nil, nil, err
	}
	unknown, err := pgx.CollectRows(rows, pgx.RowToStructByPos[UnknownType])
	return adapters, unknown, err
}
