package insights

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/thereisnotime/vitalsink/internal/db"
	"github.com/thereisnotime/vitalsink/internal/identity"
)

// The functions in this file need the operator role, or the transaction of the tenant.

// DefaultSleepTarget is 7 hours in minutes, the least that sleep societies recommend for adults.
const DefaultSleepTarget = 420

// The limits of the table insight_setting, in minutes and beats per minute.
const (
	MinSleepTarget = 180
	MaxSleepTarget = 840
	MinHeartRate   = 100
	MaxHeartRate   = 240
)

// Settings are the choices of one tenant.
type Settings struct {
	Insights                  []State
	SleepTarget, MaxHeartRate *int // nil when not set
}

// State is one insight. Last is nil without results.
type State struct {
	Name    string
	On      bool
	Results int64
	Last    *time.Time
}

// Show returns the settings of a tenant.
func Show(ctx context.Context, pool db.DB, tenant string) (Settings, error) {
	var s Settings
	id, err := identity.TenantID(ctx, pool, tenant)
	if err != nil {
		return s, err
	}
	var off []string
	err = pool.QueryRow(ctx, "SELECT turned_off, sleep_target_minutes, max_heart_rate FROM insight_setting WHERE tenant_id = $1", id).
		Scan(&off, &s.SleepTarget, &s.MaxHeartRate)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return s, err
	}
	for _, f := range formulas {
		st := State{Name: f.name, On: !slices.Contains(off, f.name)}
		err := pool.QueryRow(ctx, "SELECT count(*), max(day)::timestamp FROM insight WHERE tenant_id = $1 AND name = $2", id, f.name).Scan(&st.Results, &st.Last)
		if err != nil {
			return s, err
		}
		s.Insights = append(s.Insights, st)
	}
	return s, nil
}

// Turn switches one insight on or off. Off removes its results at once.
func Turn(ctx context.Context, pool db.DB, tenant, name string, on bool) error {
	if !slices.ContainsFunc(formulas, func(f formula) bool { return f.name == name }) {
		return fmt.Errorf("unknown insight or setting %q, see: vitalsink insights show <tenant>", name)
	}
	return change(ctx, pool, tenant, func(tx pgx.Tx, id string) error {
		sql := `UPDATE insight_setting SET turned_off = array_remove(turned_off, $2) WHERE tenant_id = $1`
		if !on {
			sql = `UPDATE insight_setting SET turned_off = array_append(array_remove(turned_off, $2), $2) WHERE tenant_id = $1`
		}
		if _, err := tx.Exec(ctx, sql, id, name); err != nil || on {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM insight WHERE tenant_id = $1 AND name = $2", id, name); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM insight_part WHERE tenant_id = $1 AND name = $2", id, name)
		return err
	})
}

// SetSleepTarget changes the target in minutes. Nil is the default.
func SetSleepTarget(ctx context.Context, pool db.DB, tenant string, minutes *int) error {
	return change(ctx, pool, tenant, func(tx pgx.Tx, id string) error {
		_, err := tx.Exec(ctx, "UPDATE insight_setting SET sleep_target_minutes = $2 WHERE tenant_id = $1", id, minutes)
		return err
	})
}

// SetMaxHeartRate changes the maximum heart rate. Nil turns off what depends on it.
func SetMaxHeartRate(ctx context.Context, pool db.DB, tenant string, bpm *int) error {
	return change(ctx, pool, tenant, func(tx pgx.Tx, id string) error {
		_, err := tx.Exec(ctx, "UPDATE insight_setting SET max_heart_rate = $2 WHERE tenant_id = $1", id, bpm)
		return err
	})
}

// change waits for a running calculation, which could otherwise bring back removed results.
func change(ctx context.Context, pool db.DB, tenant string, fn func(tx pgx.Tx, id string) error) error {
	id, err := identity.TenantID(ctx, pool, tenant)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO insight_setting (tenant_id) VALUES ($1) ON CONFLICT DO NOTHING", id); err != nil {
			return err
		}
		return fn(tx, id)
	})
}
