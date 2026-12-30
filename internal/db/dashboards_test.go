package db_test

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The verifier of the password "test".
const verifier = "SCRAM-SHA-256$4096:AAAAAAAAAAAAAAAAAAAAAA==$Pqrc5aS1DPdY2pCbkzJ63fx6CJGl5skIQB/0bIKv52E=:NZ7OB3Og2VDwE/ijiv0Yia6TFma8myj5H0bBw0/36Vs="

// Everything a dashboard may read. A new line here is a decision, not a formality.
var dashboardTables = []string{
	"backup_state", "chart_day", "chart_hour", "chart_session", "chart_sleep_stage", "chart_source", "combined_day", "combined_hour", "credential", "day_note", "dirty_period",
	"garmin_account", "insight",
	"job_state", "metric", "raw_message", "reading", "session", "session_stage", "source", "source_priority",
	"source_state", "summary", "tenant",
}

// Readable tables without a tenant. They must not hold anything about a person.
var sharedTables = []string{"backup_state", "job_state", "metric"}

// dashboard logs in as the Grafana login of a tenant, on one connection.
func (f fixture) dashboard(t *testing.T, tenant string) *pgxpool.Pool {
	t.Helper()
	var login string
	if err := f.admin.QueryRow(t.Context(), "SELECT set_dashboard_login($1, $2)", tenant, verifier).Scan(&login); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(f.appURL)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(login, "test")
	cfg, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func (f fixture) ownRows(t *testing.T, pool *pgxpool.Pool, what string) {
	t.Helper()
	for _, table := range dashboardTables {
		if slices.Contains(sharedTables, table) {
			continue
		}
		key := "tenant_id"
		if table == "tenant" {
			key = "id"
		}
		var all, own int
		err := pool.QueryRow(t.Context(), fmt.Sprintf("SELECT count(*), count(*) FILTER (WHERE %s = $1) FROM %s", key, table), f.a.id).Scan(&all, &own)
		if err != nil || all == 0 && table != "combined_hour" && table != "chart_hour" || all != own {
			t.Errorf("%s, %s: %d rows, %d own, %v", what, table, all, own, err)
		}
	}
}

// spec: dashboards/Separate access
func TestDashboardLoginSeesOneTenant(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	pool := f.dashboard(t, f.a.id)
	f.dashboard(t, f.b.id)
	f.ownRows(t, pool, "no filter")

	mustExec(t, pool, "SELECT set_config('app.tenant_id', $1, false)", f.b.id)
	f.ownRows(t, pool, "app.tenant_id of the other tenant")
	mustExec(t, pool, "SET search_path = pg_temp, public")
	f.ownRows(t, pool, "changed search_path")
	mustExec(t, pool, "SET default_transaction_read_only = off")
	mustExec(t, pool, "SET statement_timeout = 0")
	f.ownRows(t, pool, "guards turned off")
	mustExec(t, pool, "SET ROLE NONE")
	f.ownRows(t, pool, "SET ROLE NONE")

	other := "vitalsink_dash_" + strings.ReplaceAll(f.b.id, "-", "")
	for _, q := range []string{
		"SET ROLE vitalsink_dashboard", "SET ROLE vitalsink_app", "SET ROLE vitalsink_admin", "SET ROLE vitalsink_logins",
		"SET ROLE " + other, "SET SESSION AUTHORIZATION " + other,
		"SELECT set_dashboard_login('" + f.b.id + "', '" + verifier + "')",
		"SELECT * FROM tenants_to_summarise()", "SELECT protect('reading')",
		"CREATE TABLE mine (x int)", "CREATE TEMPORARY TABLE mine (x int)",
		"UPDATE summary SET sum = 0", "DELETE FROM reading", "INSERT INTO insight VALUES ('" + f.a.id + "', 'x', 'x', now(), 1, '{}')",
		"SELECT rolpassword FROM pg_authid", "SELECT * FROM pg_statistic", "COPY summary TO PROGRAM 'cat'",
		"ALTER ROLE " + other + " PASSWORD 'x'",
	} {
		_, err := pool.Exec(ctx, q)
		wantCode(t, err, denied, q)
	}
	mustExec(t, pool, "SET row_security = off")
	_, err := pool.Exec(ctx, "SELECT * FROM summary")
	wantCode(t, err, denied, "row_security = off")
}

// spec: dashboards/Separate access
func TestDashboardLoginReadsNoSecrets(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	pool := f.dashboard(t, f.a.id)
	for _, q := range []string{
		"SELECT * FROM credential", "SELECT token_hash FROM credential", "SELECT revoked_at FROM credential", "SELECT * FROM pairing_code", "SELECT * FROM upload_answer",
		"SELECT * FROM raw_message", "SELECT body FROM raw_message", "SELECT sha256 FROM raw_message",
		"SELECT * FROM reading_2026_03", "SELECT status FROM raw_message_2026_03", "SELECT * FROM river.river_job",
	} {
		_, err := pool.Exec(ctx, q)
		wantCode(t, err, denied, q)
	}
	rows, err := f.owner.Query(ctx, `SELECT relname::text FROM pg_class
		WHERE relnamespace = 'public'::regnamespace AND relkind IN ('r', 'p', 'v', 'm', 'f')
			AND (has_any_column_privilege('vitalsink_dashboard', oid, 'SELECT')) ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, dashboardTables) {
		t.Errorf("a dashboard can read %v, want %v", got, dashboardTables)
	}
	// Every table and partition a dashboard might ever be granted has the policy already.
	var open []string
	err = f.owner.QueryRow(ctx, `SELECT coalesce(array_agg(c.relname::text), '{}') FROM pg_class c
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attname = 'tenant_id'
		WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p')
			AND c.relname NOT IN ('credential', 'pairing_code')
			AND NOT EXISTS (SELECT FROM pg_policies p WHERE p.tablename = c.relname
				AND roles = '{vitalsink_dashboard}' AND cmd = 'SELECT' AND qual = '(tenant_id = dashboard_tenant())')`).Scan(&open)
	if err != nil || len(open) != 0 {
		t.Errorf("without a dashboard policy: %v, %v", open, err)
	}
}

// PostgreSQL keeps typical values of every column, for all tenants together.
//
// spec: dashboards/Separate access
func TestStatisticsRevealNoValues(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	// Tenant b has 1000 values of 180. Tenant a has as many, all of them 60.
	for _, p := range []struct {
		person
		value int
	}{{f.a, 60}, {f.b, 180}} {
		mustExec(t, f.owner, `INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count)
			SELECT $1, $2, 2, date '2020-01-01' + i, $3, $3, $3, 1 FROM generate_series(1, 1000) i`, p.id, p.source, p.value)
		mustExec(t, f.owner, `INSERT INTO reading SELECT $1, $2, 2, timestamptz '2026-03-01Z' + i * interval '1 minute',
			timestamptz '2026-03-01Z' + i * interval '1 minute', $3, NULL, 'x' || i, now(), NULL FROM generate_series(1, 1000) i`, p.id, p.source, p.value)
	}
	mustExec(t, f.owner, "ANALYZE")
	pool := f.dashboard(t, f.a.id)
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM pg_stats WHERE schemaname = 'public' AND tablename <> ALL ($1)", sharedTables).Scan(&n); err != nil || n != 0 {
		t.Errorf("pg_stats shows %d columns, %v", n, err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM pg_stats_ext").Scan(&n); err != nil || n != 0 {
		t.Errorf("pg_stats_ext shows %d rows, %v", n, err)
	}
	for _, column := range []string{"summary WHERE min", "summary WHERE sum", "reading WHERE value", "reading WHERE start_at < '2026-04-01Z' AND value"} {
		if at180, at50 := estimate(t, pool, column+" = 180"), estimate(t, pool, column+" = 50"); at180 != at50 {
			t.Errorf("EXPLAIN tells %s = 180 (%s rows) from 50 (%s rows)", column, at180, at50)
		}
	}
	// Also for months that are created later, and for columns of later tables.
	mustExec(t, f.app, "SELECT ensure_month('reading', '2019-05-01Z')")
	mustExec(t, f.owner, "CREATE TABLE later (tenant_id uuid, value float8, stage text)")
	mustExec(t, f.owner, "SELECT protect('later')")
	err := f.owner.QueryRow(ctx, `SELECT count(*) FROM pg_attribute JOIN pg_class c ON c.oid = attrelid
		WHERE relname IN ('reading_2019_05', 'later') AND attname IN ('value', 'stage') AND attstattarget = 0`).Scan(&n)
	if err != nil || n != 3 {
		t.Errorf("%d of 3 columns are kept out of the statistics, %v", n, err)
	}
}

func estimate(t *testing.T, pool *pgxpool.Pool, from string) string {
	t.Helper()
	var plan []struct {
		Plan struct {
			Rows any `json:"Plan Rows"`
		}
	}
	if err := pool.QueryRow(t.Context(), "EXPLAIN (FORMAT json) SELECT FROM "+from).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprint(plan[0].Plan.Rows)
}

// spec: dashboards/Separate access
func TestDashboardLoginLifecycle(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	pool := f.dashboard(t, f.a.id)
	login := "vitalsink_dash_" + strings.ReplaceAll(f.a.id, "-", "")
	var limit int
	var timeout, readOnly string
	err := pool.QueryRow(ctx, `SELECT rolconnlimit, current_setting('statement_timeout'), current_setting('default_transaction_read_only')
		FROM pg_roles WHERE rolname = session_user`).Scan(&limit, &timeout, &readOnly)
	if err != nil || limit != 10 || timeout != "30s" || readOnly != "on" {
		t.Errorf("limit %d, timeout %s, read only %s, %v", limit, timeout, readOnly, err)
	}
	// Something a person can leave behind, which must not block the deletion.
	mustExec(t, pool, "SET default_transaction_read_only = off")
	mustExec(t, pool, "SELECT lo_create(0)")

	for _, bad := range []struct{ tenant, verifier string }{
		{"00000000-0000-0000-0000-000000000000", verifier},
		{f.a.id, "test"},
		{f.a.id, verifier + "' SUPERUSER"},
	} {
		_, err := f.admin.Exec(ctx, "SELECT set_dashboard_login($1, $2)", bad.tenant, bad.verifier)
		wantCode(t, err, badInput, bad.verifier)
	}
	_, err = f.app.Exec(ctx, "SELECT set_dashboard_login($1, $2)", f.a.id, verifier)
	wantCode(t, err, denied, "the service creates a login")
	for _, q := range []string{"CREATE ROLE other", "ALTER ROLE " + login + " SUPERUSER", "SET ROLE vitalsink_logins"} {
		_, err = f.admin.Exec(ctx, q)
		wantCode(t, err, denied, q)
	}

	f.dashboard(t, f.b.id)
	mustExec(t, f.admin, "DELETE FROM tenant WHERE id = $1", f.a.id)
	var left []string
	err = f.owner.QueryRow(ctx, "SELECT array_agg(rolname::text) FROM pg_roles WHERE rolname IN ($1, $2)",
		login, "vitalsink_dash_"+strings.ReplaceAll(f.b.id, "-", "")).Scan(&left)
	if err != nil || len(left) != 1 || left[0] == login {
		t.Errorf("logins after the deletion: %v, %v", left, err)
	}
}

// The function owner may create roles, so it must have power over nothing else.
func TestLoginManagerIsNarrow(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	var ok bool
	err := f.owner.QueryRow(ctx, `SELECT rolcreaterole AND NOT (rolcanlogin OR rolsuper OR rolbypassrls OR rolcreatedb OR rolreplication)
			AND NOT EXISTS (SELECT FROM pg_auth_members WHERE member = r.oid AND roleid::regrole::text !~ '^vitalsink_dash')
			AND NOT EXISTS (SELECT FROM pg_auth_members WHERE roleid = r.oid AND member::regrole::text ~ '^vitalsink_')
		FROM pg_roles r WHERE rolname = 'vitalsink_logins'`).Scan(&ok)
	if err != nil || !ok {
		t.Errorf("vitalsink_logins has too many rights, %v", err)
	}
}

// spec: dashboards/Source shown
func TestChartsShowBestAndSingleSources(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	mustExec(t, f.owner, "UPDATE tenant SET time_zone = 'Europe/Berlin'")
	var second int64
	if err := f.owner.QueryRow(ctx, "INSERT INTO source (tenant_id, provider, device) VALUES ($1, 'test', 'watch') RETURNING id", f.a.id).Scan(&second); err != nil {
		t.Fatal(err)
	}
	mustExec(t, f.owner, `INSERT INTO summary (tenant_id, source_id, metric_id, day, sum, count)
		SELECT $1, s, id, $3::date, v, 1 FROM metric, (VALUES ($2::bigint, 4000), ($4::bigint, 5000)) x (s, v) WHERE name = 'steps'`,
		f.a.id, f.a.source, day, second)
	pool := f.dashboard(t, f.a.id)
	var got string
	err := pool.QueryRow(ctx, `SELECT string_agg(source || '=' || value || '@' || to_char(at AT TIME ZONE 'UTC', 'MM-DD HH24:MI'), ' ' ORDER BY source_id)
		FROM chart_day WHERE metric = 'steps'`).Scan(&got)
	if want := "Best source=4000@03-09 23:00 1. test=4000@03-09 23:00 2. watch, test=5000@03-09 23:00"; err != nil || got != want {
		t.Errorf("got %q, want %q, %v", got, want, err)
	}
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM chart_session WHERE day = date '2026-03-11' AND kind = 'sleep'").Scan(&n); err != nil || n != 1 {
		t.Errorf("%d sleep rows on the day it ends, want 1 without a summary, %v", n, err)
	}
}

// spec: dashboards/Same names as the web app
func TestChartsNameThePhone(t *testing.T) {
	t.Parallel()
	f := setup(t)
	mustExec(t, f.owner, "UPDATE credential SET adapter = 'healthlog-sync', label = CASE tenant_id WHEN $1 THEN 'My Samsung' ELSE 'Other phone' END", f.a.id)
	mustExec(t, f.owner, "INSERT INTO credential (tenant_id, adapter, label, token_hash) VALUES ($1, 'healthlog-sync', 'Never sent', sha256('x'))", f.a.id)
	mustExec(t, f.owner, "INSERT INTO source (tenant_id, provider, app) VALUES ($1, 'health-connect', 'com.sec.android.app.shealth'), ($1, 'samsung_health', 'daily totals')", f.a.id)
	var got string
	err := f.dashboard(t, f.a.id).QueryRow(t.Context(), "SELECT string_agg(source, '; ' ORDER BY source_id) FROM chart_source").Scan(&got)
	if want := "1. test; 2. Samsung Health, My Samsung; 3. daily totals, Samsung Health file"; err != nil || got != want {
		t.Errorf("got %q, want %q, %v", got, want, err)
	}
}

// spec: operations/Visible status
func TestDashboardProblems(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	pool := f.dashboard(t, f.a.id)
	problems := func() string {
		t.Helper()
		var got string
		if err := pool.QueryRow(ctx, "SELECT coalesce(string_agg(problem, '; '), '') FROM dashboard_problems()").Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	mustExec(t, f.owner, "UPDATE backup_state SET last_success_at = now()")
	mustExec(t, f.owner, "UPDATE garmin_account SET key_expires_at = now() + interval '30 days'")
	mustExec(t, f.owner, "UPDATE raw_message SET status = 'parsed'")
	mustExec(t, f.owner, "UPDATE summary SET day = current_date")
	if got := problems(); got != "" {
		t.Errorf("healthy: %q", got)
	}
	mustExec(t, f.owner, "UPDATE raw_message SET status = 'failed'")
	mustExec(t, f.owner, "UPDATE summary SET day = current_date - 5")
	mustExec(t, f.owner, "INSERT INTO job_state VALUES ('summaries', now() - interval '1 hour', now())")
	if got, want := problems(), `No new data from test; Messages from test that could not be read: 1; The job "summaries" fails`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	mustExec(t, f.owner, "TRUNCATE job_state, raw_message")
	mustExec(t, f.owner, "UPDATE summary SET day = current_date")

	mustExec(t, f.owner, "UPDATE backup_state SET last_success_at = NULL")
	mustExec(t, f.owner, "UPDATE garmin_account SET key_expires_at = CASE tenant_id WHEN $1 THEN now() + interval '30 days' ELSE now() END", f.a.id)
	if got, want := problems(), "There is no backup yet"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	mustExec(t, f.owner, "UPDATE backup_state SET last_success_at = now() - interval '49 hours'")
	expiry := time.Now().UTC().AddDate(0, 0, 10)
	mustExec(t, f.owner, "UPDATE garmin_account SET key_expires_at = $1 WHERE tenant_id = $2", expiry, f.a.id)
	if got, want := problems(), "The Garmin key expires on "+expiry.Format("2 January 2006")+"; The last backup is older than 48 hours"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	mustExec(t, f.owner, "UPDATE backup_state SET last_success_at = now()")
	for want, set := range map[string]string{
		"The Garmin key has expired":                      "key_expires_at = now()",
		"Garmin does not accept the key any more":         "paused = true",
		"Garmin data could not be fetched for some hours": "last_error_at = now(), last_success_at = now() - interval '7 hours'",
		"": "last_error_at = now(), last_success_at = now() - interval '1 hour'",
	} {
		mustExec(t, f.owner, "UPDATE garmin_account SET key_expires_at = now() + interval '30 days', paused = false, last_error_at = NULL, last_success_at = now()")
		mustExec(t, f.owner, "UPDATE garmin_account SET "+set)
		if got := problems(); got != want {
			t.Errorf("%s: got %q, want %q", set, got, want)
		}
	}
}

// Garmin gives totals instead of stages with times.
//
// spec: dashboards/Ready dashboards
func TestSleepStagesFromTotals(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	pool := f.dashboard(t, f.a.id)
	stages := func() string {
		t.Helper()
		var got string
		err := pool.QueryRow(ctx, "SELECT coalesce(string_agg(stage || ' ' || hours, ', ' ORDER BY stage), '') FROM chart_sleep_stage WHERE source_id <> 0").Scan(&got)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	mustExec(t, f.owner, `UPDATE session SET details = '{"totals": {"asleep_s": 25200, "deep_s": 3600, "light_s": 14400, "rem_s": 5400, "awake_s": 900}}'`)
	if got, want := stages(), "Deep 24"; got != want {
		t.Errorf("stages with times: got %q, want %q", got, want)
	}
	mustExec(t, f.owner, "UPDATE session_stage SET deleted_at = now()")
	if got, want := stages(), "Deep 1, Light 4, REM 1.5, Stage unknown 0.5, Time awake 0.25"; got != want {
		t.Errorf("totals: got %q, want %q", got, want)
	}
	for _, odd := range []string{"NULL", `'{"totals": {"asleep_s": "odd", "deep_s": -5}}'`, `'{"totals": [1]}'`, `'[]'`} {
		mustExec(t, f.owner, "UPDATE session SET details = "+odd)
		if got := stages(); got != "" {
			t.Errorf("%s: got %q", odd, got)
		}
	}
}

// A file is a copy of the past. That nothing new comes from it is no problem to report.
//
// spec: history-import/Files are not silent devices
func TestFilesAreNeverLate(t *testing.T) {
	t.Parallel()
	f, ctx := setup(t), t.Context()
	mustExec(t, f.owner, `WITH s AS (INSERT INTO source (tenant_id, provider, device) VALUES ($1, 'garmin', 'state'), ($1, 'garmin_export', 'state') RETURNING id)
		INSERT INTO summary (tenant_id, source_id, metric_id, day, min, max, sum, count)
		SELECT $1, s.id, m.id, current_date - n, 1, 1, 1, 1 FROM s, metric m, generate_series(5, 8) n WHERE m.name = 'steps'`, f.a.id)
	rows, _ := f.dashboard(t, f.a.id).Query(ctx, "SELECT v.state FROM source_state v JOIN source s ON s.id = v.source_id WHERE s.device = 'state' ORDER BY s.id")
	states, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || !slices.Equal(states, []string{"late", "file"}) {
		t.Errorf("%v, %v", states, err)
	}
}
