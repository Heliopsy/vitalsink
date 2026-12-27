// Package testdb gives each test its own migrated database.
package testdb

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/db"
)

// DB holds one URL per role.
type DB struct{ OwnerURL, AppURL, AdminURL string }

// New creates a database that is dropped after the test. It skips without VITALSINK_TEST_URL.
func New(t *testing.T) DB {
	t.Helper()
	base := os.Getenv("VITALSINK_TEST_URL")
	if base == "" {
		t.Skip("VITALSINK_TEST_URL is not set, run: just test")
	}
	ctx := context.Background()
	root, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	name := "t_" + strings.ToLower(rand.Text())
	exec(t, root, "CREATE DATABASE "+name)
	t.Cleanup(func() {
		exec(t, root, "DROP DATABASE "+name+" WITH (FORCE)")
		_ = root.Close(ctx)
	})
	owner := with(t, base, name, "", "")
	// Roles are shared by parallel tests, and creating or altering one concurrently fails.
	// The lock in the migration does not help, because it only covers one database.
	exec(t, root, "SELECT pg_advisory_lock(42)")
	if err := db.Migrate(ctx, owner); err != nil {
		t.Fatal(err)
	}
	exec(t, root, "ALTER ROLE vitalsink_app LOGIN PASSWORD 'test'")
	exec(t, root, "ALTER ROLE vitalsink_admin LOGIN PASSWORD 'test'")
	exec(t, root, "SELECT pg_advisory_unlock(42)")
	return DB{owner, with(t, base, name, "vitalsink_app", "test"), with(t, base, name, "vitalsink_admin", "test")}
}

// Pool opens a pool that is closed after the test.
func Pool(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	p, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func exec(t *testing.T, c *pgx.Conn, sql string) {
	t.Helper()
	if _, err := c.Exec(context.Background(), sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func with(t *testing.T, base, name, user, password string) string {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	if user != "" {
		u.User = url.UserPassword(user, password)
	}
	return u.String()
}
