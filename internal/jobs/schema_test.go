package jobs

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/thereisnotime/vitalsink/internal/testdb"
)

// Our migrations must build the same tables as the River version in go.mod.
// If this fails after an upgrade, see "Upgrading River" in docs/development.md.
func TestSchemaMatchesRiver(t *testing.T) {
	t.Parallel()
	owner := testdb.Pool(t, testdb.New(t).OwnerURL)
	if _, err := owner.Exec(t.Context(), "CREATE SCHEMA wanted"); err != nil {
		t.Fatal(err)
	}
	m, err := rivermigrate.New(riverpgxv5.New(owner), &rivermigrate.Config{Schema: "wanted"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Migrate(t.Context(), rivermigrate.DirectionUp, nil); err != nil {
		t.Fatal(err)
	}
	got, want := describe(t, owner, "river"), describe(t, owner, "wanted")
	if len(want) < 40 {
		t.Fatalf("only %d objects found", len(want))
	}
	for _, line := range want {
		if !slices.Contains(got, line) {
			t.Errorf("missing: %s", line)
		}
	}
	for _, line := range got {
		if !slices.Contains(want, line) {
			t.Errorf("not in River: %s", line)
		}
	}
}

func describe(t *testing.T, pool *pgxpool.Pool, name string) []string {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT replace(line, $1 || '.', '') FROM (
		SELECT format('column %s.%s %s null:%s %s', c.relname, attname, format_type(atttypid, atttypmod),
			NOT attnotnull, pg_get_expr(adbin, adrelid)) line, c.relname, c.relnamespace
		FROM pg_attribute JOIN pg_class c ON c.oid = attrelid AND relkind = 'r'
		LEFT JOIN pg_attrdef ON adrelid = attrelid AND adnum = attnum WHERE attnum > 0 AND NOT attisdropped
		UNION ALL SELECT pg_get_indexdef(c.oid), i.relname, c.relnamespace
		FROM pg_index JOIN pg_class c ON c.oid = indexrelid JOIN pg_class i ON i.oid = indrelid
		UNION ALL SELECT format('constraint %s %s', c.relname, pg_get_constraintdef(o.oid)), c.relname, c.relnamespace
		FROM pg_constraint o JOIN pg_class c ON c.oid = conrelid
		UNION ALL SELECT format('trigger %s %s', c.relname, pg_get_triggerdef(g.oid)), c.relname, c.relnamespace
		FROM pg_trigger g JOIN pg_class c ON c.oid = tgrelid
		UNION ALL SELECT format('table %s %s', relname, relpersistence), relname, relnamespace FROM pg_class WHERE relkind = 'r'
		UNION ALL SELECT pg_get_functiondef(oid), '', pronamespace FROM pg_proc WHERE prokind = 'f'
		UNION ALL SELECT format('enum %s %s', enumlabel, row_number() OVER (PARTITION BY enumtypid ORDER BY enumsortorder)), '', typnamespace
		FROM pg_enum JOIN pg_type y ON y.oid = enumtypid
	) d WHERE relnamespace = $1::text::regnamespace AND relname <> 'river_migration' ORDER BY 1`, name)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return lines
}

// spec: operations/Visible status
func TestRights(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	app, admin := testdb.Pool(t, d.AppURL), testdb.Pool(t, d.AdminURL)
	if _, err := NewRiver(admin).Status(t.Context()); err != nil {
		t.Errorf("the operator cannot read the status: %v", err)
	}
	for _, c := range []struct {
		name, sql string
		pool      *pgxpool.Pool
	}{
		{"service creates in the schema", "CREATE TABLE river.x ()", app},
		{"service changes a table", "ALTER TABLE river.river_job ADD x int", app},
		{"service truncates", "TRUNCATE river.river_job", app},
		{"service reads an unused table", "SELECT FROM river.river_notification", app},
		{"service deletes history", "DELETE FROM job_state", app},
		{"operator reads job errors", "SELECT errors FROM river.river_job", admin},
		{"operator changes jobs", "DELETE FROM river.river_job", admin},
	} {
		if _, err := c.pool.Exec(t.Context(), c.sql); err == nil {
			t.Errorf("%s: want an error", c.name)
		}
	}
}
