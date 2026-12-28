package retention

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/thereisnotime/vitalsink/internal/db"
	"github.com/thereisnotime/vitalsink/internal/identity"
)

// The functions in this file need the operator role, or the transaction of the tenant.

// The shortest and longest period in days, as in the table retention.
const (
	MinDays = 30
	MaxDays = 36500
)

// Policy says for how many days a tenant keeps originals and readings. Nil means forever.
type Policy struct{ Originals, Readings *int }

// Shorter tells which periods of p are shorter than in old, so that more would be deleted.
func (p Policy) Shorter(old Policy) (originals, readings bool) {
	shorter := func(days, before *int) bool { return days != nil && (before == nil || *days < *before) }
	return shorter(p.Originals, old.Originals), shorter(p.Readings, old.Readings)
}

// Get returns the policy of a tenant.
func Get(ctx context.Context, pool db.DB, tenant string) (Policy, error) {
	var p Policy
	id, err := identity.TenantID(ctx, pool, tenant)
	if err != nil {
		return p, err
	}
	err = pool.QueryRow(ctx, "SELECT original_days, reading_days FROM retention WHERE tenant_id = $1", id).Scan(&p.Originals, &p.Readings)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return p, err
}

// Set changes the policy. When it returns, nothing is deleted under the old one any more.
func Set(ctx context.Context, pool db.DB, tenant string, p Policy) error {
	for _, days := range []*int{p.Originals, p.Readings} {
		if days != nil && (*days < MinDays || *days > MaxDays) {
			return fmt.Errorf("a period needs %d to %d days", MinDays, MaxDays)
		}
	}
	id, err := identity.TenantID(ctx, pool, tenant)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		// The functions that delete hold this lock and read the policy after taking it.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('vitalsink ingest ' || $1, 0))", id); err != nil {
			return err
		}
		if p.Originals == nil && p.Readings == nil {
			_, err := tx.Exec(ctx, "DELETE FROM retention WHERE tenant_id = $1", id)
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO retention (tenant_id, original_days, reading_days) VALUES ($1, $2, $3)
			ON CONFLICT (tenant_id) DO UPDATE SET original_days = excluded.original_days, reading_days = excluded.reading_days`,
			id, p.Originals, p.Readings)
		return err
	})
}

// Due counts rows with their first and last day, which are nil without rows.
type Due struct {
	Count    int64
	From, To *time.Time
}

// Preview says what a policy would delete now.
type Preview struct {
	Originals, Readings Due
	OnlyCopy            int64 // originals of that age that stay, because they are not parsed
	Unread              int64 // of the originals, those with items that no parser could use
	NoSummary           int64 // readings of that age that stay, because their metric has no summaries
}

// Look calculates the preview.
func Look(ctx context.Context, pool db.DB, tenant string, p Policy) (Preview, error) {
	var v Preview
	id, err := identity.TenantID(ctx, pool, tenant)
	if err != nil {
		return v, err
	}
	err = pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE parsed), min(day) FILTER (WHERE parsed), max(day) FILTER (WHERE parsed),
			count(*) FILTER (WHERE NOT parsed), count(*) FILTER (WHERE parsed AND unread)
		FROM (SELECT status = 'parsed' AS parsed, (received_at AT TIME ZONE 'UTC')::date AS day, unknown IS NOT NULL OR rejected > 0 AS unread
			FROM raw_message WHERE tenant_id = $1 AND received_at < now() - make_interval(hours => 24 * $2::int)) m`, id, p.Originals).
		Scan(&v.Originals.Count, &v.Originals.From, &v.Originals.To, &v.OnlyCopy, &v.Unread)
	if err != nil {
		return v, err
	}
	err = pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE summarised), min(day) FILTER (WHERE summarised), max(day) FILTER (WHERE summarised),
			count(*) FILTER (WHERE NOT summarised)
		FROM (SELECT local_day(r.start_at, r.offset_minutes, t.time_zone) AS day, coalesce(s.hourly OR s.daily, true) AS summarised
			FROM reading r JOIN tenant t ON t.id = r.tenant_id
			LEFT JOIN metric_setting s ON s.tenant_id = r.tenant_id AND s.metric_id = r.metric_id
			WHERE r.tenant_id = $1 AND r.start_at < first_kept_day($2)::timestamp AT TIME ZONE 'UTC' + interval '18 hours') r
		WHERE day < first_kept_day($2)`, id, p.Readings).
		Scan(&v.Readings.Count, &v.Readings.From, &v.Readings.To, &v.NoSummary)
	return v, err
}

// Kept sums up days that are old enough but had to stay in the last run.
type Kept struct {
	Tenant, Metric string
	Source         int64
	Reason         string
	Days, Readings int64
	From, To       time.Time
}

// Status reads all tenants.
func Status(ctx context.Context, pool db.DB) ([]Kept, error) {
	rows, err := pool.Query(ctx, `
		SELECT t.name, m.name, k.source_id, k.reason, count(*), sum(k.readings)::bigint, min(k.day), max(k.day)
		FROM kept_day k JOIN tenant t ON t.id = k.tenant_id JOIN metric m ON m.id = k.metric_id
		JOIN retention c ON c.tenant_id = k.tenant_id AND c.reading_days IS NOT NULL
		GROUP BY t.name, m.name, k.source_id, k.reason ORDER BY t.name, m.name, k.source_id, k.reason`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Kept])
}
