// Package retention deletes old originals and readings of tenants that asked for it. The
// rules are in the database functions expire_originals and expire_readings, which check
// everything themselves. This package only decides what to try.
package retention

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/db"
)

type day struct {
	Source   int64
	Metric   int16
	Day      time.Time
	Readings int64
	Kept     *string // why the readings stay
}

// Run deletes what is due for all tenants. A fault of one tenant does not stop the others.
func Run(ctx context.Context, pool *pgxpool.Pool) error {
	rows, _ := pool.Query(ctx, "SELECT t::text FROM tenants_with_retention() t")
	tenants, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("find tenants with retention: %w", db.Safe(err))
	}
	var errs []error
	for _, tenant := range tenants {
		if err := originals(ctx, pool, tenant); err != nil {
			errs = append(errs, fmt.Errorf("originals of tenant %s: %w", tenant, db.Safe(err)))
		}
		if err := readings(ctx, pool, tenant); err != nil {
			errs = append(errs, fmt.Errorf("readings of tenant %s: %w", tenant, db.Safe(err)))
		}
	}
	return errors.Join(errs...)
}

func originals(ctx context.Context, pool *pgxpool.Pool, tenant string) error {
	var total int64
	defer func() {
		if total > 0 {
			slog.Info("deleted old originals", "tenant", tenant, "count", total)
		}
	}()
	for {
		var n int64
		err := db.InTenant(ctx, pool, tenant, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT expire_originals()").Scan(&n)
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		total += n
	}
}

// readings handles one day of one source and metric per transaction, so a crash leaves
// each day either whole or gone, and uploads wait for a moment only.
func readings(ctx context.Context, pool *pgxpool.Pool, tenant string) error {
	var days []day
	err := db.InTenant(ctx, pool, tenant, func(tx pgx.Tx) error {
		var limit *time.Time
		err := tx.QueryRow(ctx, "SELECT first_kept_day(max(reading_days)) FROM retention").Scan(&limit)
		if err != nil || limit == nil {
			return err
		}
		// A day before the limit starts at most 18 hours after it in UTC.
		rows, _ := tx.Query(ctx, `
			SELECT r.source_id, r.metric_id, local_day(r.start_at, r.offset_minutes, t.time_zone) AS day, count(*), NULL::text
			FROM reading r JOIN tenant t ON t.id = r.tenant_id
			WHERE r.start_at < $1
			GROUP BY 1, 2, 3 HAVING local_day(r.start_at, r.offset_minutes, t.time_zone) < $2::date
			ORDER BY 3, 1, 2`, limit.Add(18*time.Hour), *limit)
		days, err = pgx.CollectRows(rows, pgx.RowToStructByPos[day])
		return err
	})
	if err != nil {
		return err
	}
	var kept []day
	var deletedDays, deleted, failed int64
	var first error
	defer func() {
		if deletedDays > 0 {
			slog.Info("deleted old readings", "tenant", tenant, "days", deletedDays, "count", deleted)
		}
	}()
	for _, d := range days {
		err := db.InTenant(ctx, pool, tenant, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT readings, kept FROM expire_readings($1, $2, $3)", d.Source, d.Metric, d.Day).
				Scan(&d.Readings, &d.Kept)
		})
		switch {
		case err != nil && (ctx.Err() != nil || !db.Refused(err)):
			return err // no connection, so the rest would fail as well
		case err != nil:
			failed++
			if first == nil {
				first = fmt.Errorf("source %d, metric %d: %w", d.Source, d.Metric, db.Safe(err))
			}
			d.Kept = new("failed")
			kept = append(kept, d)
		case d.Kept != nil:
			kept = append(kept, d)
		case d.Readings > 0:
			deletedDays++
			deleted += d.Readings
		}
	}
	if err := report(ctx, pool, tenant, kept); err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("%d days failed and stay, the first with %w", failed, first)
	}
	return nil
}

// report replaces the list of kept days that the status command shows.
func report(ctx context.Context, pool *pgxpool.Pool, tenant string, kept []day) error {
	sources, metrics := make([]int64, len(kept)), make([]int16, len(kept))
	days, counts, reasons := make([]time.Time, len(kept)), make([]int64, len(kept)), make([]string, len(kept))
	for i, d := range kept {
		sources[i], metrics[i], days[i], counts[i], reasons[i] = d.Source, d.Metric, d.Day, d.Readings, *d.Kept
	}
	return db.InTenant(ctx, pool, tenant, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM kept_day"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO kept_day (tenant_id, source_id, metric_id, day, readings, reason)
			SELECT $1, * FROM unnest($2::bigint[], $3::smallint[], $4::date[], $5::bigint[], $6::text[])`,
			tenant, sources, metrics, days, counts, reasons)
		return err
	})
}
