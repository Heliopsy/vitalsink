package db_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/thereisnotime/vitalsink/internal/db"
	"github.com/thereisnotime/vitalsink/internal/testdb"
)

func TestTenantSeesOnlyItself(t *testing.T) {
	t.Parallel()
	d, ctx := testdb.New(t), context.Background()
	admin, app := testdb.Pool(t, d.AdminURL), testdb.Pool(t, d.AppURL)
	var a string
	if err := admin.QueryRow(ctx, "INSERT INTO tenant (name) VALUES ('a') RETURNING id").Scan(&a); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "INSERT INTO tenant (name) VALUES ('b')"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := app.QueryRow(ctx, "SELECT count(*) FROM tenant").Scan(&n); err != nil || n != 0 {
		t.Fatalf("no tenant set: got %d rows, %v", n, err)
	}
	var name string
	err := db.InTenant(ctx, app, a, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT string_agg(name, ',') FROM tenant").Scan(&name)
	})
	if err != nil || name != "a" {
		t.Fatalf("got %q, %v", name, err)
	}
}
