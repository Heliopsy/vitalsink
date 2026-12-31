package db_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

const (
	denied     = "42501" // missing privilege, and also a row refused by a policy
	foreignKey = "23503"
	badInput   = "22023"
	day        = "2026-03-10"
)

var healthTables = []string{
	"source", "raw_message", "reading", "session", "session_stage", "summary",
	"insight", "dirty_period", "metric_setting", "source_priority", "deleted_record",
	"retention", "expired_day", "expired_record", "kept_day",
	"garmin_account", "garmin_key", "garmin_answer", "garmin_run", "garmin_kind", "region_setting", "nickname", "import", "import_reminder",
	"app_token", "changed_day", "day_note", "goal",
}

type person struct {
	id, credential  string
	source, session int64
}

type fixture struct {
	owner, app, admin *pgxpool.Pool
	appURL            string
	a, b              person
}

// setup gives two tenants one synthetic row in every health table.
func setup(t *testing.T) fixture {
	t.Helper()
	d := testdb.New(t)
	f := fixture{owner: testdb.Pool(t, d.OwnerURL), app: testdb.Pool(t, d.AppURL), admin: testdb.Pool(t, d.AdminURL), appURL: d.AppURL}
	at, err := time.Parse(time.DateOnly, day)
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"raw_message", "reading"} {
		if err := db.EnsureMonths(t.Context(), f.app, table, at); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(t, f.owner, "INSERT INTO metric (name, unit, kind) VALUES ('test', 'x', 'sample')")
	f.a, f.b = f.addPerson(t, "a"), f.addPerson(t, "b")
	return f
}

func (f fixture) addPerson(t *testing.T, name string) person {
	t.Helper()
	ctx := t.Context()
	var p person
	if err := f.admin.QueryRow(ctx, "INSERT INTO tenant (name) VALUES ($1) RETURNING id", name).Scan(&p.id); err != nil {
		t.Fatal(err)
	}
	if err := f.admin.QueryRow(ctx, `INSERT INTO credential (tenant_id, adapter, label, token_hash)
		VALUES ($1, 'test', 'phone', sha256($2)) RETURNING id`, p.id, []byte(name)).Scan(&p.credential); err != nil {
		t.Fatal(err)
	}
	err := db.InTenant(ctx, f.app, p.id, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "INSERT INTO source (tenant_id, provider) VALUES ($1, 'test') RETURNING id", p.id).Scan(&p.source); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO session (tenant_id, source_id, kind, start_at, end_at, record_id, record_version)
			VALUES ($1, $2, 'sleep', $3::date, $3::date + 1, 'r', now()) RETURNING id`, p.id, p.source, day).Scan(&p.session); err != nil {
			return err
		}
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO raw_message (tenant_id, received_at, adapter, kind, credential_id, body, sha256)
				VALUES ($1, $2::date, 'test', 'batch', $3, '{}', sha256('{}'))`, []any{p.id, day, p.credential}},
			{insertReading, []any{p.id, p.source}},
			{`INSERT INTO session_stage (tenant_id, session_id, start_at, end_at, stage, record_version)
				VALUES ($1, $2, $3::date, $3::date + 1, 'deep', now())`, []any{p.id, p.session, day}},
			{"INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count) VALUES ($1, $2, 1, $3::date, 1, 1)", []any{p.id, p.source, day}},
			{"INSERT INTO insight VALUES ($1, 'test', 'test', $2::date, 1, '{}')", []any{p.id, day}},
			{"INSERT INTO deleted_record VALUES ($1, 'test', 'gone', now(), now())", []any{p.id}},
			{"INSERT INTO dirty_period VALUES ($1, $2, 1, $3::date)", []any{p.id, p.source, day}},
		} {
			if _, err := tx.Exec(ctx, q.sql, q.args...); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, f.owner, "INSERT INTO retention VALUES ($1, 30, 30)", p.id)
	mustExec(t, f.owner, "INSERT INTO expired_day VALUES ($1, $2, 1, $3::date)", p.id, p.source, day)
	mustExec(t, f.owner, "INSERT INTO expired_record VALUES ($1, $2, 'r', now())", p.id, p.source)
	mustExec(t, f.owner, "INSERT INTO kept_day VALUES ($1, $2, 1, $3::date, 1, 'test')", p.id, p.source, day)
	mustExec(t, f.admin, "INSERT INTO garmin_account (tenant_id, key_expires_at, imported_from) VALUES ($1, now(), $2::date)", p.id, day)
	mustExec(t, f.admin, "INSERT INTO garmin_key VALUES ($1, 'sealed')", p.id)
	mustExec(t, f.owner, "INSERT INTO garmin_answer VALUES ($1, 'test', 'test', sha256('{}'))", p.id)
	mustExec(t, f.owner, "INSERT INTO garmin_run VALUES ($1, now(), 0, false)", p.id)
	mustExec(t, f.owner, "INSERT INTO garmin_kind (tenant_id, kind) VALUES ($1, 'test')", p.id)
	mustExec(t, f.admin, "INSERT INTO metric_setting (tenant_id, metric_id) VALUES ($1, 1)", p.id)
	mustExec(t, f.admin, "INSERT INTO source_priority VALUES ($1, 1, $2, 1)", p.id, p.source)
	mustExec(t, f.owner, "INSERT INTO import (tenant_id, format, size) VALUES ($1, 'test', 1)", p.id)
	mustExec(t, f.owner, "INSERT INTO region_setting (tenant_id) VALUES ($1)", p.id)
	mustExec(t, f.owner, "INSERT INTO nickname VALUES ($1, 'test')", p.id)
	mustExec(t, f.owner, "INSERT INTO app_token (tenant_id, name, token_hash) VALUES ($1, 'test', sha256($2))", p.id, []byte(name))
	mustExec(t, f.owner, "INSERT INTO changed_day (tenant_id, metric_id, day) VALUES ($1, 1, $2::date)", p.id, day)
	mustExec(t, f.owner, "INSERT INTO day_note (tenant_id, first_day, last_day, text) VALUES ($1, $2::date, $2::date, 'test')", p.id, day)
	mustExec(t, f.owner, "INSERT INTO import_reminder VALUES ($1, 'garmin-export', 30)", p.id)
	mustExec(t, f.owner, "INSERT INTO goal VALUES ($1, 'steps', $2::date, 8000)", p.id, day)
	return p
}

const insertReading = `INSERT INTO reading (tenant_id, source_id, metric_id, start_at, end_at, value, record_id, record_version)
	VALUES ($1, $2, 1, '` + day + `Z', '` + day + `Z', 1, 'r', '` + day + `Z')`

// spec: tenancy/Tenant isolation in the database
func TestHealthRowsNeedTheirTenant(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	for _, table := range healthTables {
		q := "SELECT count(*), count(*) FILTER (WHERE tenant_id = $1) FROM " + table
		var all, own int
		if err := f.app.QueryRow(ctx, q, f.a.id).Scan(&all, &own); err != nil || all != 0 {
			t.Errorf("%s without a tenant: %d rows, %v", table, all, err)
		}
		err := db.InTenant(ctx, f.app, f.a.id, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, q, f.a.id).Scan(&all, &own)
		})
		if err != nil || all != 1 || own != 1 {
			t.Errorf("%s without a tenant filter: %d rows, %d own, %v", table, all, own, err)
		}
	}
}

// spec: tenancy/Tenant isolation in the database
func TestPartitionsCannotBeUsedDirectly(t *testing.T) {
	t.Parallel()
	f := setup(t)
	for _, q := range []string{
		"SELECT * FROM reading_2026_03",
		"SELECT * FROM raw_message_2026_03",
		"DELETE FROM reading_2026_03",
		"UPDATE raw_message_2026_03 SET status = 'parsed'",
	} {
		f.refused(t, denied, q)
	}
}

// spec: tenancy/Tenant isolation in the database
func TestWritesStayInTheTenant(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	f.refused(t, denied, "INSERT INTO source (tenant_id, provider) VALUES ($1, 'other')", f.b.id)
	f.refused(t, denied, insertReading, f.b.id, f.b.source)
	f.refused(t, denied, "INSERT INTO app_token (tenant_id, name, token_hash) VALUES ($1, 'x', sha256('x'))", f.b.id)
	f.refused(t, denied, "INSERT INTO changed_day (tenant_id, metric_id, day) VALUES ($1, 1, current_date)", f.b.id)
	// Only functions that check the session or the token change an app token.
	f.refused(t, denied, "UPDATE app_token SET revoked_at = NULL")
	f.refused(t, denied, "UPDATE app_token SET last_used_at = now()")
	for _, table := range []string{"reading", "session", "session_stage", "summary", "insight"} {
		f.refused(t, denied, "UPDATE "+table+" SET tenant_id = $1", f.b.id)
	}
	err := db.InTenant(ctx, f.app, f.a.id, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE reading SET value = 2 WHERE tenant_id = $1", f.b.id)
		if err == nil && tag.RowsAffected() != 0 {
			t.Errorf("changed %d rows of the other tenant", tag.RowsAffected())
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Foreign key checks ignore policies, so the keys themselves have to hold the tenant.
func TestForeignKeysStayInTheTenant(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.refused(t, foreignKey, insertReading, f.a.id, f.b.source)
	f.refused(t, foreignKey, `INSERT INTO raw_message (tenant_id, received_at, adapter, kind, credential_id, body, sha256)
		VALUES ($1, $2::date, 'test', 'batch', $3, '{}', sha256('{}'))`, f.a.id, day, f.b.credential)
	f.refused(t, foreignKey, `INSERT INTO session_stage (tenant_id, session_id, start_at, end_at, stage, record_version)
		VALUES ($1, $2, now(), now(), 'deep', now())`, f.a.id, f.b.session)
	f.refused(t, foreignKey, "UPDATE session SET source_id = $1", f.b.source)
	f.refused(t, foreignKey, "UPDATE summary SET source_id = $1", f.b.source)
	f.refused(t, foreignKey, "INSERT INTO dirty_period VALUES ($1, $2, 1, current_date)", f.a.id, f.b.source)
	_, err := f.admin.Exec(t.Context(), "INSERT INTO source_priority VALUES ($1, 1, $2, 2)", f.a.id, f.b.source)
	wantCode(t, err, foreignKey, "source_priority")
}

// spec: tenancy/Tenant isolation in the database
func TestViewKeepsTheTenant(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	mustExec(t, f.owner, "CREATE VIEW test_view WITH (security_invoker = true) AS SELECT tenant_id FROM reading")
	mustExec(t, f.owner, "GRANT SELECT ON test_view TO vitalsink_app")
	var got []string
	err := db.InTenant(ctx, f.app, f.a.id, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT array_agg(tenant_id::text) FROM test_view").Scan(&got)
	})
	if err != nil || !slices.Equal(got, []string{f.a.id}) {
		t.Fatalf("got %v, %v", got, err)
	}
}

// spec: tenancy/Tenant isolation in the database
func TestSessionSettings(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	cfg, err := pgxpool.ParseConfig(f.appURL)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1 // every step gets the same connection
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	count := func(q interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}, tenant string) (all, own int) {
		t.Helper()
		if err := q.QueryRow(ctx, "SELECT count(*), count(*) FILTER (WHERE tenant_id::text = $1) FROM reading", tenant).Scan(&all, &own); err != nil {
			t.Fatal(err)
		}
		return all, own
	}

	failed := errors.New("rolled back")
	for _, result := range []error{nil, failed} {
		if err := db.InTenant(ctx, pool, f.a.id, func(pgx.Tx) error { return result }); !errors.Is(err, result) {
			t.Fatal(err)
		}
		if all, _ := count(pool, f.a.id); all != 0 {
			t.Errorf("tenant left on the connection after %v: %d rows", result, all)
		}
	}

	// Code that wrongly sets the tenant for the whole session must not affect the next tenant.
	mustExec(t, pool, "SELECT set_config('app.tenant_id', $1, false)", f.a.id)
	err = db.InTenant(ctx, pool, f.b.id, func(tx pgx.Tx) error {
		if all, own := count(tx, f.b.id); all != 1 || own != 1 {
			t.Errorf("leftover tenant: %d rows, %d own", all, own)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, "RESET app.tenant_id")

	mustExec(t, pool, "SET row_security = off")
	_, err = pool.Exec(ctx, "SELECT * FROM reading")
	wantCode(t, err, denied, "row_security = off")
	mustExec(t, pool, "RESET row_security")
	_, err = pool.Exec(ctx, "SET ROLE vitalsink_admin")
	wantCode(t, err, denied, "SET ROLE")
}

// spec: tenancy/Tenant administration
func TestDeleteTenantRemovesItsData(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	mustExec(t, f.admin, "DELETE FROM tenant WHERE id = $1", f.a.id)
	for _, table := range append([]string{"credential"}, healthTables...) {
		var gone, kept int
		err := f.owner.QueryRow(ctx, "SELECT count(*) FILTER (WHERE tenant_id = $1), count(*) FILTER (WHERE tenant_id = $2) FROM "+table,
			f.a.id, f.b.id).Scan(&gone, &kept)
		if err != nil || gone != 0 || kept != 1 {
			t.Errorf("%s: %d rows left, %d rows of the other tenant, %v", table, gone, kept, err)
		}
	}
}

// spec: health-data/No duplicate rows
func TestRepeatedReadingIsRefused(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.refused(t, "23505", insertReading, f.a.id, f.a.source)
}

func TestOriginalsCannotBeChanged(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.refused(t, denied, "UPDATE raw_message SET body = ''")
	f.refused(t, denied, "DELETE FROM raw_message")
	f.refused(t, denied, "DELETE FROM reading")
}

func TestEnsureMonths(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	// A long read, like a backup, must not hold up new months.
	reader, err := f.owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Rollback(ctx) }()
	if _, err := reader.Exec(ctx, "SELECT * FROM reading, source, metric"); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	months := []time.Time{
		time.Date(1987, 2, 28, 23, 59, 59, 0, time.UTC),
		time.Date(1987, 3, 1, 0, 0, 0, 0, time.UTC),
		time.Now(),
	}
	// Several rounds, because callers have to meet in a narrow gap to collide.
	for round := range 10 {
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				if err := db.EnsureMonths(short, f.app, "reading", append(months[:3:3], months[0].AddDate(-round, 0, 0))...); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
	}
	for _, at := range months[:2] {
		var part string
		err := db.InTenant(ctx, f.app, f.a.id, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `INSERT INTO reading (tenant_id, source_id, metric_id, start_at, end_at, value, record_id, record_version)
				VALUES ($1, $2, 1, $3, $3, 1, 'old', $3) RETURNING tableoid::regclass::text`, f.a.id, f.a.source, at).Scan(&part)
		})
		if want := at.Format("reading_2006_01"); err != nil || part != want {
			t.Errorf("stored in %q, want %q, %v", part, want, err)
		}
	}
	f.refused(t, denied, "SELECT * FROM reading_1987_02")
	if got := unprotected(t, f.owner); len(got) != 0 {
		t.Errorf("new partitions are not protected: %v", got)
	}

	for _, bad := range []struct {
		table string
		at    time.Time
	}{
		{"tenant", months[0]},
		{"reading; DROP TABLE tenant", months[0]},
		{"reading", time.Date(1969, 12, 31, 0, 0, 0, 0, time.UTC)},
		{"reading", time.Now().AddDate(1, 0, 0)},
	} {
		wantCode(t, db.EnsureMonths(ctx, f.app, bad.table, bad.at), badInput, bad.table)
	}
	_, err = f.app.Exec(ctx, "SELECT ensure_month('reading', NULL)")
	wantCode(t, err, badInput, "no month")
	_, err = f.app.Exec(ctx, "SELECT protect('reading')")
	wantCode(t, err, denied, "protect")
	_, err = f.admin.Exec(ctx, "SELECT ensure_month('reading', now())")
	wantCode(t, err, denied, "ensure_month as another role")
}

// spec: tenancy/Tenant isolation in the database
func TestEveryTenantTableIsProtected(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	if got := unprotected(t, f.owner); len(got) != 0 {
		t.Errorf("not protected: %v", got)
	}
	// Prove that the check finds each kind of mistake.
	for name, sql := range map[string]string{
		"bad_off":      "CREATE TABLE bad_off (tenant_id uuid)",
		"bad_force":    "CREATE TABLE bad_force (tenant_id uuid); SELECT protect('bad_force'); ALTER TABLE bad_force NO FORCE ROW LEVEL SECURITY",
		"bad_policy":   "CREATE TABLE bad_policy (tenant_id uuid); ALTER TABLE bad_policy ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY",
		"bad_open":     "CREATE TABLE bad_open (tenant_id uuid); SELECT protect('bad_open'); CREATE POLICY open ON bad_open USING (true)",
		"bad_view":     "CREATE VIEW bad_view AS SELECT * FROM reading",
		"reading_2020": "CREATE TABLE reading_2020 PARTITION OF reading FOR VALUES FROM ('2020-01-01Z') TO ('2021-01-01Z')",
	} {
		mustExec(t, f.owner, sql)
		if got := unprotected(t, f.owner); !slices.Equal(got, []string{name}) {
			t.Errorf("after %s: found %v", name, got)
		}
		if name == "bad_view" {
			mustExec(t, f.owner, "DROP VIEW bad_view")
		} else {
			mustExec(t, f.owner, "DROP TABLE "+name)
		}
	}
	var n int
	err := f.owner.QueryRow(ctx, `SELECT count(*) FROM pg_roles r
		LEFT JOIN pg_class c ON c.relowner = r.oid
		WHERE rolname IN ('vitalsink_app', 'vitalsink_admin') AND (rolsuper OR rolbypassrls OR c.oid IS NOT NULL)`).Scan(&n)
	if err != nil || n != 0 {
		t.Errorf("a service role owns something or bypasses policies: %d, %v", n, err)
	}
}

// unprotected lists tables with a tenant_id, partitions included, that lack enabled and
// forced row-level security or whose policies for the app do not depend on the tenant.
// It also lists views that would run with their owner's rights.
func unprotected(t *testing.T, owner *pgxpool.Pool) []string {
	t.Helper()
	rows, err := owner.Query(t.Context(), `
		SELECT c.relname::text FROM pg_class c
		WHERE c.relnamespace = 'public'::regnamespace AND (
			c.relkind IN ('r', 'p')
			AND EXISTS (SELECT FROM pg_attribute WHERE attrelid = c.oid AND attname = 'tenant_id' AND NOT attisdropped)
			AND (NOT c.relrowsecurity OR NOT c.relforcerowsecurity OR (
				SELECT bool_and(coalesce(qual LIKE '%tenant_id = current_tenant()%', false)) FROM pg_policies
				WHERE schemaname = 'public' AND tablename = c.relname AND roles && '{public,vitalsink_app}'
			) IS NOT TRUE)
			OR c.relkind = 'v' AND NOT coalesce('security_invoker=true' = ANY (c.reloptions), false))
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// refused runs sql as the service for tenant a and expects a PostgreSQL error code.
func (f fixture) refused(t *testing.T, code, sql string, args ...any) {
	t.Helper()
	err := db.InTenant(t.Context(), f.app, f.a.id, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), sql, args...)
		return err
	})
	wantCode(t, err, code, sql)
}

func wantCode(t *testing.T, err error, code, what string) {
	t.Helper()
	if pg, ok := errors.AsType[*pgconn.PgError](err); !ok || pg.Code != code {
		t.Errorf("%s: got %v, want code %s", what, err, code)
	}
}

func mustExec(t *testing.T, p *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := p.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}
