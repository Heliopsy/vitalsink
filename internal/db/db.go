// Package db opens the database, applies migrations and scopes work to a tenant.
package db

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

//go:embed migrations/*.sql
var files embed.FS

// DB is a pool or a transaction. Functions that take it work for the operator, who passes a
// pool, and for one person inside InTenant.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// InTenant runs fn in a transaction that can only see one tenant's rows.
// The setting ends with the transaction, so a pooled connection never keeps it.
func InTenant(ctx context.Context, pool *pgxpool.Pool, tenantID string, fn func(pgx.Tx) error) error {
	return inTenant(ctx, pool, tenantID, pgx.TxOptions{}, fn)
}

// Snapshot is InTenant for long reading: fn cannot write and sees one moment, however many
// queries it makes. Uploads and jobs go on meanwhile.
func Snapshot(ctx context.Context, pool *pgxpool.Pool, tenantID string, fn func(pgx.Tx) error) error {
	return inTenant(ctx, pool, tenantID, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, fn)
}

func inTenant(ctx context.Context, pool *pgxpool.Pool, tenantID string, o pgx.TxOptions, fn func(pgx.Tx) error) error {
	if tenantID == "" {
		return errors.New("tenant id is empty")
	}
	return pgx.BeginTxFunc(ctx, pool, o, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT set_config('app.tenant_id', $1, true)", tenantID); err != nil {
			return fmt.Errorf("set tenant: %w", err)
		}
		return fn(tx)
	})
}

// Refused reports whether PostgreSQL ran the statement and rejected it.
func Refused(err error) bool {
	_, pg := errors.AsType[*pgconn.PgError](err)
	_, connect := errors.AsType[*pgconn.ConnectError](err)
	return pg && !connect
}

// Safe drops the message of a PostgreSQL error, because it can quote a value.
func Safe(err error) error {
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok {
		return errors.New("database error " + pg.Code)
	}
	return err
}

// EnsureMonths creates the monthly partitions of raw_message or reading that times fall in.
// Call it before the transaction that stores the rows: creating a partition locks source
// and credential against writes, which could deadlock with rows that transaction added.
func EnsureMonths(ctx context.Context, pool *pgxpool.Pool, table string, times ...time.Time) error {
	_, err := pool.Exec(ctx, `SELECT ensure_month($1, m) FROM (
		SELECT DISTINCT date_trunc('month', t, 'UTC') m FROM unnest($2::timestamptz[]) t)`, table, times)
	if err != nil {
		return fmt.Errorf("ensure partitions of %s: %w", table, err)
	}
	return nil
}

// Migrate applies all pending migrations. Concurrent calls wait for each other.
func Migrate(ctx context.Context, url string) error {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return errors.New("the migration URL is not valid")
	}
	conn := stdlib.OpenDB(*cfg)
	defer func() { _ = conn.Close() }()
	dir, err := fs.Sub(files, "migrations")
	if err != nil {
		return err
	}
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return err
	}
	p, err := goose.NewProvider(goose.DialectPostgres, conn, dir, goose.WithSessionLocker(locker))
	if err != nil {
		return err
	}
	if _, err := p.Up(ctx); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}
