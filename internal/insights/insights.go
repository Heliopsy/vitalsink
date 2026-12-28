// Package insights finds simple patterns in the summaries and sessions of each tenant.
// The formulas are explained in docs/insights.md.
package insights

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/db"
)

// formula is one insight. Raise the version when its results change, then all of them are
// calculated again.
type formula struct {
	name    string
	version int
	parts   func(*input) []part
}

var formulas = []formula{
	{"normal_range", 1, normalRanges},
	{"unusual_days", 1, unusualDays},
	{"trend", 1, trends},
	{"workout_zones", 1, workoutZones},
	{"training_load", 1, trainingLoad},
	{"sleep_regularity", 1, sleepRegularity},
	{"sleep_target", 1, sleepTarget},
	{"links", 1, links},
}

// part is the work for one period, a month or a single day. The rows are only calculated
// when the hash of everything they depend on has changed.
type part struct {
	first, last int
	hash        []byte
	rows        func() []row
}

// row is one result. Result becomes JSON.
type row struct {
	subject string
	day     int
	result  any
}

// Run brings the insights of all tenants up to date. One failing tenant does not stop the
// others. The error names tenants by id only.
func Run(ctx context.Context, pool *pgxpool.Pool) error { return run(ctx, pool, time.Now()) }

func run(ctx context.Context, pool *pgxpool.Pool, now time.Time) error {
	rows, _ := pool.Query(ctx, "SELECT t::text FROM tenants_for_insights() t")
	tenants, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("find tenants for insights: %w", db.Safe(err))
	}
	var errs []error
	for _, tenant := range tenants {
		err := readCurves(ctx, pool, tenant)
		if err == nil {
			err = db.InTenant(ctx, pool, tenant, func(tx pgx.Tx) error { return update(ctx, tx, tenant, now) })
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("insights of tenant %s: %w", tenant, db.Safe(err)))
		}
	}
	return errors.Join(errs...)
}

type partKey struct {
	name  string
	first int
}

type stored struct {
	last, version int
	hash          []byte
}

// update compares the hashes first. What it reads may be newer than the hash of a
// previous run, never older, so a change during the run is found by the next one.
func update(ctx context.Context, tx pgx.Tx, tenant string, now time.Time) error {
	if err := lock(ctx, tx, tenant); err != nil {
		return err
	}
	old, err := storedParts(ctx, tx)
	if err != nil {
		return err
	}
	in, err := load(ctx, tx, now)
	if err != nil {
		return err
	}
	type job struct {
		formula
		part
	}
	var todo []job
	for _, f := range formulas {
		if in.off[f.name] {
			continue
		}
		for _, p := range f.parts(in) {
			key := partKey{f.name, p.first}
			was, ok := old[key]
			delete(old, key)
			if !ok || was.version != f.version || !bytes.Equal(was.hash, p.hash) {
				todo = append(todo, job{f, p})
			}
		}
	}
	// What is left has no data any more, or its insight is off.
	for key, was := range old {
		if err := save(ctx, tx, tenant, key.name, 0, part{first: key.first, last: was.last}, nil); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM insight_part WHERE name = $1 AND first_day = "+toDate("$2"), key.name, key.first); err != nil {
			return err
		}
	}
	for _, j := range todo {
		if err := save(ctx, tx, tenant, j.name, j.version, j.part, j.rows()); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO insight_part (tenant_id, name, first_day, last_day, formula_version, input)
			VALUES ($1, $2, `+toDate("$3")+`, `+toDate("$4")+`, $5, $6)
			ON CONFLICT (tenant_id, name, first_day) DO UPDATE SET last_day = excluded.last_day,
				formula_version = excluded.formula_version, input = excluded.input`,
			tenant, j.name, j.first, j.last, j.version, j.hash)
		if err != nil {
			return err
		}
	}
	return nil
}

func storedParts(ctx context.Context, tx pgx.Tx) (map[partKey]stored, error) {
	rows, _ := tx.Query(ctx, "SELECT name, "+dayNumber("first_day")+", "+dayNumber("last_day")+", formula_version, input FROM insight_part")
	old := map[partKey]stored{}
	var k partKey
	var s stored
	_, err := pgx.ForEachRow(rows, []any{&k.name, &k.first, &s.last, &s.version, &s.hash}, func() error {
		old[k] = s
		return nil
	})
	return old, err
}

// save replaces the results of one period and leaves equal ones untouched.
func save(ctx context.Context, tx pgx.Tx, tenant, name string, version int, p part, rows []row) error {
	subjects, days, results := []string{}, []int{}, []string{}
	for _, r := range rows {
		b, err := json.Marshal(r.result)
		if err != nil {
			return fmt.Errorf("%s: a result is not a number", name) // the error of json quotes the value
		}
		subjects, days, results = append(subjects, r.subject), append(days, r.day), append(results, string(b))
	}
	_, err := tx.Exec(ctx, `DELETE FROM insight i WHERE name = $1 AND day BETWEEN `+toDate("$2")+` AND `+toDate("$3")+`
		AND NOT EXISTS (SELECT FROM unnest($4::text[], $5::int[]) n (subject, day)
			WHERE n.subject = i.subject AND `+toDate("n.day")+` = i.day)`, name, p.first, p.last, subjects, days)
	if err != nil || len(rows) == 0 {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO insight AS i (tenant_id, name, subject, day, formula_version, result)
		SELECT $1, $2, n.subject, `+toDate("n.day")+`, $3, n.result::jsonb
		FROM unnest($4::text[], $5::int[], $6::text[]) n (subject, day, result)
		ON CONFLICT (tenant_id, name, subject, day) DO UPDATE
		SET formula_version = excluded.formula_version, result = excluded.result
		WHERE (i.formula_version, i.result) IS DISTINCT FROM (excluded.formula_version, excluded.result)`,
		tenant, name, version, subjects, days, results)
	return err
}

// lock makes runs and changed settings of one tenant take turns.
func lock(ctx context.Context, tx pgx.Tx, tenant string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('vitalsink insights ' || $1, 0))", tenant)
	return err
}

// Days are counted from 1970-01-01 in this package, which makes windows simple.
func dayNumber(date string) string { return "(" + date + " - date '1970-01-01')" }
func toDate(number string) string  { return "(date '1970-01-01' + " + number + "::int)" }

func dateOf(day int) time.Time { return time.Unix(int64(day)*86400, 0).UTC() }
func dayOf(t time.Time) int    { return int(t.Unix() / 86400) }
