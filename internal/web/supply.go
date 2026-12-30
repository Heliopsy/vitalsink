package web

import (
	"context"
	"math"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/adapters/garmin"
	"github.com/heliopsy/vitalsink/internal/summary"
)

// Whether data still arrives. Devices are watched by the hour, because we know when each
// message came. Sources, such as a watch that sends through a phone, are watched by the day.

const (
	oneDay = 24 * time.Hour
	// Phones often send nothing at night, and a short break is no news.
	leastQuiet = 12 * time.Hour
	// Garmin is asked every hour.
	garminQuiet = 2 * oneDay
	// After this the device is most likely no longer used.
	forgotten = 30 * oneDay
	// How far back the usual breaks are looked for, and how many days with data that needs.
	habitDays, habitMin = 60, 3
)

// supply is one way on which data comes.
type supply struct {
	Key, Name string
	Last      time.Time // of a source only the day is known
	Daily     bool      // a source
	Stale     bool
	Old       bool // stale for so long that it is no news
	Connected bool // false for a source without a device or account that is still allowed to send
	adapter   string
}

// quietLimit is how long a device may be silent. usual is the longest break of an ordinary
// day, in seconds, and nil with too little data. Without a limit it returns 0.
func quietLimit(usual *float64, c *client) time.Duration {
	if usual != nil {
		return max(leastQuiet, time.Duration(2*float64(time.Second)**usual))
	}
	if c != nil {
		return time.Duration(c.Quiet) * oneDay
	}
	return 0
}

// supplies returns everything that sent data in the last 60 days and may still do so. Files
// with old data are not among it.
func supplies(ctx context.Context, tx pgx.Tx, v visitor, now time.Time) ([]supply, error) {
	names, err := namesOf(ctx, tx)
	if err != nil {
		return nil, err
	}
	var out []supply
	// A device that was paired again has a new row with the same name.
	rows, _ := tx.Query(ctx, `SELECT c.id::text, c.adapter, c.label, m.last, h.usual
		FROM credential c
		CROSS JOIN LATERAL (SELECT max(received_at) AS last FROM raw_message m
			WHERE m.tenant_id = c.tenant_id AND m.credential_id = c.id AND m.received_at > $1::timestamptz - $2 * interval '1 day') m
		CROSS JOIN LATERAL (SELECT CASE WHEN count(*) >= $3 THEN percentile_cont(0.8) WITHIN GROUP (ORDER BY longest) END AS usual FROM (
			SELECT max(gap) AS longest FROM (
				SELECT received_at, extract(epoch FROM received_at - lag(received_at) OVER (ORDER BY received_at))::float8 AS gap FROM raw_message r
				WHERE r.tenant_id = c.tenant_id AND r.credential_id = c.id AND r.received_at > $1::timestamptz - $2 * interval '1 day') g
			WHERE gap IS NOT NULL GROUP BY (received_at AT TIME ZONE 'UTC')::date) d) h
		WHERE c.revoked_at IS NULL AND (c.expires_at IS NULL OR c.expires_at > $1) AND m.last IS NOT NULL
			AND NOT EXISTS (SELECT FROM credential n WHERE n.adapter = c.adapter AND lower(n.label) = lower(c.label)
				AND n.created_at > c.created_at AND n.revoked_at IS NULL AND n.last_used_at IS NOT NULL)
		ORDER BY m.last DESC`, now, habitDays, habitMin)
	var s supply
	var usual *float64
	var id, label string
	if _, err := pgx.ForEachRow(rows, []any{&id, &s.adapter, &label, &s.Last, &usual}, func() error {
		limit, quiet := quietLimit(usual, clientOf(s.adapter)), now.Sub(s.Last)
		out = append(out, supply{Key: "device:" + id, Name: names.title(summary.Source{Provider: generic, Device: label}), Last: s.Last, adapter: s.adapter,
			Stale: limit > 0 && quiet > limit, Old: quiet > forgotten, Connected: true})
		return nil
	}); err != nil {
		return nil, err
	}

	// allowed says for each adapter that ever had a device whether one may still send.
	allowed := map[string]bool{}
	var on bool
	rows, _ = tx.Query(ctx, "SELECT adapter, bool_or(revoked_at IS NULL AND (expires_at IS NULL OR expires_at > $1)) FROM credential GROUP BY adapter", now)
	if _, err := pgx.ForEachRow(rows, []any{&s.adapter, &on}, func() error { allowed[s.adapter] = on; return nil }); err != nil {
		return nil, err
	}
	accounts, err := garmin.Accounts(ctx, tx)
	if err != nil {
		return nil, err
	}
	for _, a := range accounts {
		allowed[garmin.Name] = !a.Paused && a.KeyExpiresAt.After(now)
		if allowed[garmin.Name] && a.LastSuccessAt != nil {
			quiet := now.Sub(*a.LastSuccessAt)
			out = append(out, supply{Key: "device:garmin", Name: "Garmin", Last: *a.LastSuccessAt, adapter: garmin.Name,
				Stale: quiet > garminQuiet, Old: quiet > forgotten, Connected: true})
		}
	}

	y, m, d := now.In(v.location()).Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	// New data that is not calculated yet counts as arrived. source_order knows the files.
	rows, _ = tx.Query(ctx, `SELECT o.id::text, o.id, o.provider, o.device, o.app, $1::date - x.last, x.gap
		FROM (SELECT source_id, max(day) AS last, (max(day) - min(day))::float8 / nullif(count(DISTINCT day) - 1, 0) AS gap
			FROM summary WHERE hour_at IS NULL AND day > $1::date - $2::int GROUP BY source_id) x
		JOIN source o ON o.id = x.source_id
		WHERE source_order(o.provider, o.app) < 2 AND NOT EXISTS (SELECT FROM dirty_period p WHERE p.source_id = o.id AND p.day > x.last)
		ORDER BY x.last DESC`, today, habitDays)
	devices := out
	var o summary.Source
	var ago int
	_, err = pgx.ForEachRow(rows, []any{&id, &o.ID, &o.Provider, &o.Device, &o.App, &ago, &usual}, func() error {
		s := supply{Key: "source:" + id, Name: names.short(o), Last: today.AddDate(0, 0, -ago), Daily: true, adapter: adapterOf(o.Provider), Old: ago > int(forgotten/oneDay)}
		// After a single day nobody knows how often it sends.
		s.Stale = usual != nil && float64(ago) > math.Max(2, 2**usual)
		may, known := allowed[s.adapter]
		if known && !may {
			return nil
		}
		s.Connected = may
		// A silent phone takes all its sources with it. One line about the phone is enough.
		for _, by := range devices {
			if by.adapter == s.adapter && by.Stale && !s.Last.Before(by.Last.Add(-2*oneDay)) {
				return nil
			}
		}
		out = append(out, s)
		return nil
	})
	return out, err
}
