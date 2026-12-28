package summary

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// SetTimeZone changes the zone of a signed-in person in the transaction of their tenant. The
// next Rebuild calculates the days again. It returns false if the session has ended.
//
// A day that would now reach into one whose readings retention has deleted keeps its figures.
func SetTimeZone(ctx context.Context, tx pgx.Tx, tenant string, session []byte, zone string) (ok bool, err error) {
	// The order of expire_readings, which also takes both.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('vitalsink ingest ' || $1, 0))", tenant); err != nil {
		return false, err
	}
	if err := lock(ctx, tx, tenant); err != nil {
		return false, err
	}
	// The days that will be final have to be up to date before, still in the old zone.
	rows, _ := tx.Query(ctx, `SELECT d.source_id, d.metric_id, d.day FROM split_days($1) d
		WHERE $1 <> (SELECT time_zone FROM tenant)
			AND EXISTS (SELECT FROM dirty_period p WHERE p.source_id = d.source_id AND p.metric_id = d.metric_id AND p.day = d.day)`, zone)
	type marked struct {
		Source int64
		Metric int16
		Day    time.Time
	}
	days, err := pgx.CollectRows(rows, pgx.RowToStructByPos[marked])
	if err != nil {
		return false, err
	}
	for _, d := range days {
		if err := rebuild(ctx, tx, tenant, batch{d.Source, d.Metric, []time.Time{d.Day}}); err != nil {
			return false, err
		}
	}
	err = tx.QueryRow(ctx, "SELECT web_set_time_zone($1, $2)", session, zone).Scan(&ok)
	return ok, err
}
