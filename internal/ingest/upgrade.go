package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/db"
)

// Reread says which originals hold more than an earlier version of the parser took from them.
// They are parsed again after an update, so that new values reach into the past.
type Reread struct{ Versions, Kinds []string }

const (
	rereadPage = 500
	rereadTime = 50 * time.Minute // the next run continues
)

// ReadOldAgain parses what Reread names, oldest first. A message that was parsed carries the
// new version, so an interrupted run goes on where it stopped and a finished one finds
// nothing. A fault of one tenant does not stop the others.
func (in *Ingester) ReadOldAgain(ctx context.Context) error {
	stop := time.Now().Add(rereadTime)
	var errs []error
	for adapter, p := range in.Parsers {
		if len(p.Reread.Kinds) == 0 {
			continue
		}
		rows, _ := in.Pool.Query(ctx, "SELECT t::text FROM tenants_with_old_messages($1, $2, $3) t", adapter, p.Reread.Versions, p.Reread.Kinds)
		tenants, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return fmt.Errorf("find old messages: %w", db.Safe(err))
		}
		for _, tenant := range tenants {
			start := time.Now()
			n, err := in.readOldAgain(ctx, tenant, adapter, p.Reread, stop)
			slog.Info("read old messages again", "tenant", tenant, "adapter", adapter, "messages", n, "seconds", int(time.Since(start).Seconds()))
			if err != nil {
				errs = append(errs, fmt.Errorf("old messages of tenant %s, adapter %s: %w", tenant, adapter, db.Safe(err)))
			}
		}
	}
	return errors.Join(errs...)
}

func (in *Ingester) readOldAgain(ctx context.Context, tenant, adapter string, r Reread, stop time.Time) (n int, err error) {
	for {
		var list []Message // without their bodies, which can be large
		err := db.InTenant(ctx, in.Pool, tenant, func(tx pgx.Tx) error {
			rows, _ := tx.Query(ctx, `SELECT id::text, received_at, kind, coalesce(credential_id::text, ''), coalesce(subject, '') FROM raw_message
				WHERE tenant_id = $1 AND adapter = $2 AND parser_version = ANY($3) AND kind = ANY($4) AND status = 'parsed'
				ORDER BY received_at, id LIMIT $5`, tenant, adapter, r.Versions, r.Kinds, rereadPage)
			m := Message{Adapter: adapter}
			_, err := pgx.ForEachRow(rows, []any{&m.id, &m.ReceivedAt, &m.Kind, &m.DeviceID, &m.Subject}, func() error {
				list = append(list, m)
				return nil
			})
			return err
		})
		if err != nil || len(list) == 0 {
			return n, err
		}
		for _, m := range list {
			if time.Now().After(stop) {
				return n, nil
			}
			err := db.InTenant(ctx, in.Pool, tenant, func(tx pgx.Tx) error {
				return tx.QueryRow(ctx, "SELECT body FROM raw_message WHERE tenant_id = $1 AND received_at = $2 AND id = $3::uuid",
					tenant, m.ReceivedAt, m.id).Scan(&m.Body)
			})
			if errors.Is(err, pgx.ErrNoRows) {
				continue // retention was faster
			}
			if err == nil {
				_, err = in.process(ctx, tenant, m)
			}
			if err != nil && !errors.Is(err, ErrUnparseable) {
				return n, fmt.Errorf("message %s: %w", m.id, err)
			}
			n++
		}
	}
}
