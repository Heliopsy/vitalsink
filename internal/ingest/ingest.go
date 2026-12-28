package ingest

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/db"
)

const (
	// A request that takes longer gives up, so an older message without a result has nobody
	// who still works on it.
	receiveLimit = 5 * time.Minute
	waitingAge   = 15 * time.Minute
)

// ErrUnparseable means that the original is stored and marked failed. Sending it again
// does not help. Only a better parser and a replay do.
var ErrUnparseable = errors.New("the message is stored but cannot be parsed")

var errNoParser = errors.New("no parser for this adapter")

// Ingester stores and parses messages. Its pool uses the service role.
type Ingester struct {
	Pool    *pgxpool.Pool
	Parsers map[string]Parser // by adapter
}

// Receive stores a message, then parses it and saves the result. There are three outcomes:
//   - no error: stored and parsed. The result lists what was left out.
//   - ErrUnparseable: stored, but the content is unusable. The sender must not retry.
//   - any other error: a temporary fault. The sender must send the message again.
//
// After a temporary fault the original may be stored already, and a retry stores it once
// more. That is harmless, because readings are told apart by their record. Identical
// originals are not merged: they are rare, a unique key cannot span the monthly partitions,
// and the same words can mean something new, such as deleting a record a second time.
func (in *Ingester) Receive(ctx context.Context, tenantID string, m Message) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, receiveLimit)
	defer cancel()
	m.ReceivedAt = micro(time.Now())
	if err := in.store(ctx, tenantID, &m); err != nil {
		return Result{}, fmt.Errorf("store original: %w", err)
	}
	return in.process(ctx, tenantID, m)
}

func (in *Ingester) store(ctx context.Context, tenantID string, m *Message) error {
	if err := db.EnsureMonths(ctx, in.Pool, "raw_message", m.ReceivedAt); err != nil {
		return err
	}
	if m.Body == nil {
		m.Body = []byte{} // nil would be stored as NULL
	}
	sum := sha256.Sum256(m.Body)
	return db.InTenant(ctx, in.Pool, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO raw_message (tenant_id, received_at, adapter, kind, credential_id, body, sha256, subject)
			VALUES ($1, $2, $3, $4, nullif($5, '')::uuid, $6, $7, nullif($8, '')) RETURNING id::text`,
			tenantID, m.ReceivedAt, m.Adapter, m.Kind, m.DeviceID, m.Body, sum[:], m.Subject).Scan(&m.id)
	})
}

// process parses a stored message. If it ends early, the message keeps its old status.
func (in *Ingester) process(ctx context.Context, tenantID string, m Message) (Result, error) {
	parser, ok := in.Parsers[m.Adapter]
	if !ok {
		return Result{}, errNoParser
	}
	batch, err := safely(parser, m)
	if err != nil {
		return Result{}, in.fail(ctx, tenantID, m, parser, err)
	}
	metrics, err := loadMetrics(ctx, in.Pool)
	if err != nil {
		return Result{}, err
	}
	p := prepare(batch, metrics, time.Now())
	if len(p.readings) > 0 {
		starts := make([]time.Time, len(p.readings))
		for i, r := range p.readings {
			starts[i] = r.start
		}
		if err := db.EnsureMonths(ctx, in.Pool, "reading", starts...); err != nil {
			return Result{}, err
		}
	}
	err = db.InTenant(ctx, in.Pool, tenantID, func(tx pgx.Tx) error {
		if err := save(ctx, tx, tenantID, m.ReceivedAt, &p); err != nil {
			return err
		}
		return setStatus(ctx, tx, tenantID, m, "parsed", parser, p.result, p.found())
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && (strings.HasPrefix(pgErr.Code, "22") || strings.HasPrefix(pgErr.Code, "23")) {
		// PostgreSQL refuses the data itself, so a retry would fail forever. Its message can
		// contain the data, the code cannot.
		return Result{}, in.fail(ctx, tenantID, m, parser, fmt.Errorf("refused by the database (%s)", pgErr.Code))
	}
	if err != nil {
		return Result{}, fmt.Errorf("save: %w", err)
	}
	return p.result, nil
}

// fail marks the message. Unless that works, the fault counts as temporary.
func (in *Ingester) fail(ctx context.Context, tenantID string, m Message, parser Parser, cause error) error {
	err := db.InTenant(ctx, in.Pool, tenantID, func(tx pgx.Tx) error {
		return setStatus(ctx, tx, tenantID, m, "failed", parser, Result{}, found{})
	})
	if err != nil {
		return fmt.Errorf("mark as failed: %w", err)
	}
	return fmt.Errorf("%w: %w", ErrUnparseable, cause)
}

func setStatus(ctx context.Context, tx pgx.Tx, tenantID string, m Message, status string, parser Parser, r Result, f found) error {
	var unknown any
	if len(r.Unknown) > 0 {
		unknown = r.Unknown
	}
	tag, err := tx.Exec(ctx, `UPDATE raw_message SET status = $4, parser_version = $5, unknown = $6::jsonb, rejected = $7, expired = $8,
			readings = $9, sleeps = $10, workouts = $11, stored_size = pg_column_size(body)
		WHERE tenant_id = $1 AND received_at = $2 AND id = $3::uuid`,
		tenantID, m.ReceivedAt, m.id, status, parser.Version, unknown, len(r.Rejected), r.Expired, f.readings, f.sleeps, f.workouts)
	if err == nil && tag.RowsAffected() != 1 {
		err = errors.New("the original is gone")
	}
	return err
}

// found is what a message held, for the history. It is empty if the message could not be read.
type found struct{ readings, sleeps, workouts *int }

func (p *prepared) found() found {
	readings, sleeps, workouts := len(p.readings), 0, 0
	for _, s := range p.sessions {
		if s.Kind == Sleep {
			sleeps++
		} else {
			workouts++
		}
	}
	return found{&readings, &sleeps, &workouts}
}

// safely turns a panic into an error, so that one broken parser cannot stop a replay.
func safely(p Parser, m Message) (b Batch, err error) {
	defer func() {
		if v := recover(); v != nil {
			// The panic value could contain health data. The stack does not.
			slog.Error("parser panicked", "adapter", m.Adapter, "message", m.id, "stack", string(debug.Stack()))
			err = errors.New("the parser crashed")
		}
	}()
	return p.Parse(m)
}

// loadMetrics leaves out what is calculated from sessions. A source that sends it anyway
// gets it counted as unknown.
func loadMetrics(ctx context.Context, pool *pgxpool.Pool) (map[string]metric, error) {
	rows, err := pool.Query(ctx, "SELECT name, id, unit FROM metric WHERE name NOT IN ('sleep_duration', 'workout_duration')")
	if err != nil {
		return nil, fmt.Errorf("load metrics: %w", err)
	}
	metrics := map[string]metric{}
	var name string
	var m metric
	_, err = pgx.ForEachRow(rows, []any{&name, &m.id, &m.unit}, func() error {
		metrics[name] = m
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("load metrics: %w", err)
	}
	return metrics, nil
}
