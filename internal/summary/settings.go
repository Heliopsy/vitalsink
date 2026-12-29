package summary

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/heliopsy/vitalsink/internal/db"
)

// The functions in this file need the operator role, or the transaction of the tenant.

// Setting says which summaries a metric gets.
type Setting struct {
	Metric        string
	Hourly, Daily bool
}

// Source is one provider, device and app. Rank is nil without a row in source_priority.
type Source struct {
	ID                    int64
	Rank                  *int16
	Provider, Device, App string
}

// Settings returns the setting of every metric, defaults included.
func Settings(ctx context.Context, pool db.DB, tenant string) ([]Setting, error) {
	id, err := tenantID(ctx, pool, tenant)
	if err != nil {
		return nil, err
	}
	rows, _ := pool.Query(ctx, `SELECT m.name, coalesce(s.hourly, true), coalesce(s.daily, true)
		FROM metric m LEFT JOIN metric_setting s ON s.metric_id = m.id AND s.tenant_id = $1
		ORDER BY m.name`, id)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Setting])
}

// Set changes a setting and marks all days that have data, so the next rebuild applies it.
func Set(ctx context.Context, pool db.DB, tenant string, s Setting) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		id, metric, err := lookup(ctx, tx, tenant, s.Metric)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO metric_setting (tenant_id, metric_id, hourly, daily) VALUES ($1, $2, $3, $4)
			ON CONFLICT (tenant_id, metric_id) DO UPDATE SET hourly = excluded.hourly, daily = excluded.daily`,
			id, metric, s.Hourly, s.Daily)
		if err != nil {
			return err
		}
		if kind, ok := sessionKinds[s.Metric]; ok {
			_, err = tx.Exec(ctx, `INSERT INTO dirty_period (tenant_id, source_id, metric_id, day)
				SELECT DISTINCT s.tenant_id, s.source_id, $2::smallint, `+sessionDay+`
				FROM session s JOIN tenant t ON t.id = s.tenant_id
				WHERE s.tenant_id = $1 AND s.kind = $3 AND s.deleted_at IS NULL`, id, metric, kind)
			return err
		}
		// Going through source lets the primary key of reading find the metric.
		_, err = tx.Exec(ctx, `INSERT INTO dirty_period (tenant_id, source_id, metric_id, day)
			SELECT DISTINCT r.tenant_id, r.source_id, r.metric_id, local_day(r.start_at, r.offset_minutes, t.time_zone)
			FROM tenant t JOIN source s ON s.tenant_id = t.id
			JOIN reading r ON r.tenant_id = s.tenant_id AND r.source_id = s.id
			WHERE t.id = $1 AND r.metric_id = $2 AND r.deleted_at IS NULL`, id, metric)
		return err
	})
}

// Order returns all sources of a tenant, best first, as the combined views rank them.
func Order(ctx context.Context, pool db.DB, tenant, metric string) ([]Source, error) {
	id, metricID, err := lookup(ctx, pool, tenant, metric)
	if err != nil {
		return nil, err
	}
	rows, _ := pool.Query(ctx, `SELECT s.id, p.rank, s.provider, s.device, s.app
		FROM source s LEFT JOIN source_priority p
			ON p.tenant_id = s.tenant_id AND p.source_id = s.id AND p.metric_id = $2
		WHERE s.tenant_id = $1 ORDER BY p.rank NULLS LAST, source_order(s.provider, s.app), s.id`, id, metricID)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Source])
}

// SetOrder replaces the order for one metric. No sources means the default order.
func SetOrder(ctx context.Context, pool db.DB, tenant, metric string, sources []int64) error {
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		id, metricID, err := lookup(ctx, tx, tenant, metric)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM source_priority WHERE tenant_id = $1 AND metric_id = $2", id, metricID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO source_priority (tenant_id, metric_id, source_id, rank)
			SELECT $1, $2, s, n FROM unnest($3::bigint[]) WITH ORDINALITY u (s, n)`, id, metricID, sources)
		if err != nil {
			return err
		}
		// Another source may count on every day of the metric now.
		_, err = tx.Exec(ctx, fmt.Sprintf(changedDay,
			"SELECT DISTINCT tenant_id, metric_id, day FROM summary WHERE tenant_id = $1 AND metric_id = $2 AND hour_at IS NULL"),
			id, metricID)
		return err
	})
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch pg.Code {
		case "23503":
			return fmt.Errorf("tenant %q does not have all of these sources", tenant)
		case "23505":
			return errors.New("a source is named twice")
		}
	}
	return err
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func tenantID(ctx context.Context, q querier, name string) (string, error) {
	var id string
	err := q.QueryRow(ctx, "SELECT id::text FROM tenant WHERE name = $1", name).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("no tenant named %q", name)
	}
	return id, err
}

func lookup(ctx context.Context, q querier, tenant, metric string) (string, int16, error) {
	id, err := tenantID(ctx, q, tenant)
	if err != nil {
		return "", 0, err
	}
	var metricID int16
	err = q.QueryRow(ctx, "SELECT id FROM metric WHERE name = $1", metric).Scan(&metricID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", 0, fmt.Errorf("unknown metric %q, see: vitalsink summary show <tenant>", metric)
	}
	return id, metricID, err
}
