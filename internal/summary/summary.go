// Package summary keeps the hourly and daily figures and the settings behind them.
package summary

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/db"
)

// batch is the work of one transaction: marked days of one source and metric in one month.
type batch struct {
	Source int64
	Metric int16
	Days   []time.Time
}

// Metrics calculated from sessions, with the kind of session.
var sessionKinds = map[string]string{"sleep_duration": "sleep", "workout_duration": "workout"}

// Rebuild summarises all marked days of all tenants. Days that fail stay marked and do
// not stop the others. The error names tenants, sources and metrics by id only.
func Rebuild(ctx context.Context, pool *pgxpool.Pool) error {
	rows, _ := pool.Query(ctx, "SELECT t::text FROM tenants_to_summarise() t")
	tenants, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("find tenants to summarise: %w", db.Safe(err))
	}
	var errs []error
	for _, tenant := range tenants {
		if err := rebuildTenant(ctx, pool, tenant); err != nil {
			errs = append(errs, fmt.Errorf("summaries of tenant %s: %w", tenant, err))
		}
	}
	return errors.Join(errs...)
}

func rebuildTenant(ctx context.Context, pool *pgxpool.Pool, tenant string) error {
	var todo []batch
	err := db.InTenant(ctx, pool, tenant, func(tx pgx.Tx) error {
		// Newest first, so that an imported history does not delay today.
		rows, _ := tx.Query(ctx, `SELECT source_id, metric_id, array_agg(DISTINCT day ORDER BY day)
			FROM dirty_period GROUP BY source_id, metric_id, date_trunc('month', day)
			ORDER BY max(day) DESC, source_id, metric_id`)
		var err error
		todo, err = pgx.CollectRows(rows, pgx.RowToStructByPos[batch])
		return err
	})
	if err != nil {
		return db.Safe(err)
	}
	failed := 0
	var first error
	for len(todo) > 0 {
		b := todo[0]
		todo = todo[1:]
		err := db.InTenant(ctx, pool, tenant, func(tx pgx.Tx) error { return rebuild(ctx, tx, tenant, b) })
		switch {
		case err == nil:
		case ctx.Err() != nil || !db.Refused(err):
			return db.Safe(err) // no connection, so the rest would fail as well
		case len(b.Days) > 1:
			// Halve until the bad days are alone.
			half := len(b.Days) / 2
			todo = append([]batch{{b.Source, b.Metric, b.Days[:half]}, {b.Source, b.Metric, b.Days[half:]}}, todo...)
		default:
			failed++
			if first == nil {
				first = fmt.Errorf("source %d, metric %d: %w", b.Source, b.Metric, db.Safe(err))
			}
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d days failed and stay marked, the first with %w", failed, first)
	}
	return nil
}

// rebuild relies on READ COMMITTED: each statement sees what was committed before it
// started. The marks go first, so the data of every mark taken here is visible to the
// statements after it. Data that arrives later brings a mark of its own, which stays.
func rebuild(ctx context.Context, tx pgx.Tx, tenant string, b batch) error {
	if err := lock(ctx, tx, tenant); err != nil {
		return err
	}
	var days []time.Time
	err := tx.QueryRow(ctx, `WITH taken AS (
			DELETE FROM dirty_period WHERE source_id = $1 AND metric_id = $2 AND day = ANY($3::date[]) RETURNING day)
		SELECT array_agg(DISTINCT day ORDER BY day) FROM taken t
		-- What is left of a day after retention would give wrong figures.
		WHERE NOT EXISTS (SELECT FROM expired_day e WHERE e.source_id = $1 AND e.metric_id = $2 AND e.day = t.day)`,
		b.Source, b.Metric, b.Days).Scan(&days)
	if err != nil || len(days) == 0 {
		return err
	}
	var name string
	var hourly, daily bool
	err = tx.QueryRow(ctx, `SELECT m.name, coalesce(s.hourly, true), coalesce(s.daily, true)
		FROM metric m LEFT JOIN metric_setting s ON s.metric_id = m.id WHERE m.id = $1`,
		b.Metric).Scan(&name, &hourly, &daily)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "DELETE FROM summary WHERE source_id = $1 AND metric_id = $2 AND day = ANY($3::date[])",
		b.Source, b.Metric, days)
	if err != nil {
		return err
	}
	if err := Changed(ctx, tx, tenant, b.Metric, days); err != nil {
		return err
	}
	if kind, ok := sessionKinds[name]; ok {
		if daily {
			_, err = tx.Exec(ctx, fromSessions, b.Source, b.Metric, days, kind)
		}
		return err
	}
	if !hourly && !daily {
		return nil
	}
	// A local day starts up to 18 hours before or after the UTC day, the limit of
	// offset_minutes. The fixed range lets PostgreSQL skip all other partitions.
	const maxOffset = 18 * time.Hour
	_, err = tx.Exec(ctx, fromReadings, b.Source, b.Metric, days,
		days[0].Add(-maxOffset), days[len(days)-1].AddDate(0, 0, 1).Add(maxOffset), hourly, daily)
	return err
}

// Hours follow the tenant's time zone for every source, so that sources can be compared
// hour by hour. A reading longer than an hour, or a score, has no hour.
const fromReadings = `
INSERT INTO summary (tenant_id, source_id, metric_id, day, hour_at, min, max, sum, count)
SELECT tenant_id, source_id, metric_id, day, hour_at,
	min(value) FILTER (WHERE kind <> 'total'), max(value) FILTER (WHERE kind <> 'total'), sum(value), count(*)
FROM (
	SELECT r.tenant_id, r.source_id, r.metric_id, r.value, m.kind,
		local_day(r.start_at, r.offset_minutes, t.time_zone) AS day,
		CASE WHEN r.end_at - r.start_at <= interval '1 hour' AND m.kind <> 'score'
			THEN date_trunc('hour', r.start_at, t.time_zone) END AS hour_at
	FROM reading r JOIN tenant t ON t.id = r.tenant_id JOIN metric m ON m.id = r.metric_id
	WHERE r.source_id = $1 AND r.metric_id = $2 AND r.deleted_at IS NULL
		AND r.start_at >= $4 AND r.start_at < $5
) x
WHERE day = ANY($3::date[])
GROUP BY GROUPING SETS ((tenant_id, source_id, metric_id, day), (tenant_id, source_id, metric_id, day, hour_at))
HAVING CASE GROUPING(hour_at) WHEN 1 THEN $7::boolean ELSE $6::boolean AND hour_at IS NOT NULL END`

// A sleep session belongs to the day it ends, a workout to the day it starts.
const sessionDay = `local_day(CASE s.kind WHEN 'sleep' THEN s.end_at ELSE s.start_at END, s.offset_minutes, t.time_zone)`

// Ranges are merged before they are measured, so overlapping sessions count once.
// Without a stage that says asleep, the whole session counts. Time awake is taken off
// last, also from an overlapping session that knows no stages. Garmin gives the time asleep
// but not when, so for a session without stages the rest of it is taken off as a number.
const fromSessions = `
INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
SELECT tenant_id, source_id, $2, day,
	greatest(0, (SELECT coalesce(sum(extract(epoch FROM upper(r) - lower(r))), 0) FROM unnest(active - awake) r) - restless) / 60, n
FROM (
	SELECT s.tenant_id, s.source_id, ` + sessionDay + ` AS day, count(*) AS n,
		range_agg(coalesce(g.asleep, tstzmultirange(tstzrange(s.start_at, s.end_at)))) AS active,
		coalesce(range_agg(g.awake), '{}') AS awake,
		coalesce(sum(greatest(0, extract(epoch FROM s.end_at - s.start_at)
			- CASE WHEN jsonb_typeof(s.details #> '{totals,asleep_s}') = 'number' THEN (s.details #>> '{totals,asleep_s}')::numeric END
			)) FILTER (WHERE g.asleep IS NULL AND g.awake IS NULL AND s.details #> '{totals,asleep_s}' IS NOT NULL), 0) AS restless
	FROM session s JOIN tenant t ON t.id = s.tenant_id
	CROSS JOIN LATERAL (
		SELECT range_agg(tstzrange(start_at, end_at)) FILTER (
				WHERE stage NOT IN ('awake', 'awake_in_bed', 'out_of_bed', 'in_bed', 'unknown')) AS asleep,
			range_agg(tstzrange(start_at, end_at)) FILTER (
				WHERE stage IN ('awake', 'awake_in_bed', 'out_of_bed')) AS awake
		FROM session_stage
		WHERE tenant_id = s.tenant_id AND session_id = s.id AND deleted_at IS NULL
	) g
	WHERE s.source_id = $1 AND s.kind = $4 AND s.deleted_at IS NULL
	GROUP BY s.tenant_id, s.source_id, day
) x
WHERE day = ANY($3::date[])`

// lock makes writers of one tenant's summaries take turns. Without it, a slower rebuild
// could overwrite the result of a later one with older figures.
func lock(ctx context.Context, tx pgx.Tx, tenant string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('vitalsink summary ' || $1, 0))", tenant)
	return err
}

// changedDay records that the combined view of these days may differ now, for programs that
// stay in sync through the read API. It runs in the transaction that makes the change.
const changedDay = `INSERT INTO changed_day (tenant_id, metric_id, day) %s
	ON CONFLICT (tenant_id, metric_id, day) DO UPDATE SET changed_xid = pg_current_xact_id()`

// Changed marks days of a metric as changed.
func Changed(ctx context.Context, tx pgx.Tx, tenant string, metric int16, days []time.Time) error {
	_, err := tx.Exec(ctx, fmt.Sprintf(changedDay, "SELECT $1, $2, unnest($3::date[])"), tenant, metric, days)
	return err
}
