package identity_test

import (
	"context"
	"crypto/rand"
	"errors"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/db"
	"github.com/thereisnotime/vitalsink/internal/identity"
	"github.com/thereisnotime/vitalsink/internal/testdb"
)

const adapter = "health-bridge"

// setup returns the operator pool, the service pool and a code for tenant anna.
func setup(t *testing.T) (admin, app *pgxpool.Pool, code string) {
	t.Helper()
	d := testdb.New(t)
	admin, app = testdb.Pool(t, d.AdminURL), testdb.Pool(t, d.AppURL)
	must(t, identity.CreateTenant(t.Context(), admin, "anna", "Europe/Berlin"))
	return admin, app, newCode(t, admin)
}

func newCode(t *testing.T, admin *pgxpool.Pool) string {
	t.Helper()
	code, err := identity.CreateCode(t.Context(), admin, "anna", adapter, "test phone")
	must(t, err)
	return code
}

func pair(t *testing.T, app *pgxpool.Pool, code string) (string, identity.Principal) {
	t.Helper()
	token, p, err := identity.Redeem(t.Context(), app, adapter, code)
	must(t, err)
	return token, p
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	_, err := pool.Exec(t.Context(), sql, args...)
	must(t, err)
}

func wantRejected(t *testing.T, err error) {
	t.Helper()
	// Compared directly: a wrapped error could carry the reason.
	if err != identity.ErrRejected { //nolint:errorlint // see above
		t.Fatalf("got %v, want ErrRejected", err)
	}
}

func redeemFails(t *testing.T, app *pgxpool.Pool, adapter, code string) {
	t.Helper()
	token, p, err := identity.Redeem(t.Context(), app, adapter, code)
	wantRejected(t, err)
	if token != "" || p != (identity.Principal{}) {
		t.Fatal("a failed pairing returned data")
	}
}

// wrong keeps the selector and changes the secret part.
func wrong(code string) string {
	last := "A"
	if strings.HasSuffix(code, "A") {
		last = "B"
	}
	return code[:len(code)-1] + last
}

// spec: tenancy/Single-use pairing
func TestCodeWorksOnce(t *testing.T) {
	t.Parallel()
	_, app, code := setup(t)
	token, paired := pair(t, app, strings.ToLower(strings.ReplaceAll(code, "-", " ")))
	used, err := identity.Authenticate(t.Context(), app, adapter, token)
	must(t, err)
	if used != paired || used.TenantID == "" {
		t.Fatalf("got %+v, want %+v", used, paired)
	}
	redeemFails(t, app, adapter, code)
}

// spec: tenancy/Single-use pairing
func TestConcurrentRedemptions(t *testing.T) {
	t.Parallel()
	admin, app, _ := setup(t)
	for range 20 {
		code := newCode(t, admin)
		var wg sync.WaitGroup
		start, errs := make(chan struct{}), make([]error, 2)
		for i := range errs {
			wg.Go(func() {
				<-start
				_, _, errs[i] = identity.Redeem(context.Background(), app, adapter, code)
			})
		}
		close(start)
		wg.Wait()
		if errs[0] == nil {
			errs[0], errs[1] = errs[1], errs[0]
		}
		must(t, errs[1])
		wantRejected(t, errs[0])
	}
	devices, err := identity.ListDevices(t.Context(), admin)
	must(t, err)
	if len(devices) != 20 {
		t.Fatalf("got %d devices, want 20", len(devices))
	}
}

// spec: tenancy/Single-use pairing
func TestCodeExpires(t *testing.T) {
	t.Parallel()
	admin, app, code := setup(t)
	var minutes float64
	must(t, admin.QueryRow(t.Context(),
		"SELECT extract(epoch FROM expires_at - created_at) / 60 FROM pairing_code").Scan(&minutes))
	if minutes != 20 {
		t.Fatalf("code lives %v minutes, want 20", minutes)
	}
	exec(t, admin, "UPDATE pairing_code SET expires_at = now()")
	redeemFails(t, app, adapter, code)
}

// spec: tenancy/Single-use pairing
func TestCodeLocksAfterWrongAttempts(t *testing.T) {
	t.Parallel()
	admin, app, code := setup(t)
	other := newCode(t, admin)
	for range 4 {
		redeemFails(t, app, adapter, wrong(code))
	}
	redeemFails(t, app, "generic", code) // the wrong adapter counts too
	redeemFails(t, app, adapter, code)
	for range 4 {
		redeemFails(t, app, adapter, wrong(other))
	}
	pair(t, app, other) // four wrong attempts are still allowed
}

// spec: tenancy/Single-use pairing
func TestMalformedAndUnknownCodes(t *testing.T) {
	t.Parallel()
	_, app, _ := setup(t)
	for _, code := range []string{"", "short", "AAAAA-AAAAA-AAAAA", "AAAAA-AA!AA-AAAAA", strings.Repeat("A", 1000)} {
		redeemFails(t, app, adapter, code)
	}
}

// spec: tenancy/Upload credentials
func TestTokenStopsWorking(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*testing.T, *pgxpool.Pool, string){
		"revoked": func(t *testing.T, admin *pgxpool.Pool, id string) {
			must(t, identity.RevokeDevice(t.Context(), admin, id))
			must(t, identity.RevokeDevice(t.Context(), admin, id)) // safe to repeat
		},
		"expired": func(t *testing.T, admin *pgxpool.Pool, id string) {
			exec(t, admin, "UPDATE credential SET expires_at = now() WHERE id = $1", id)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			admin, app, code := setup(t)
			token, p := pair(t, app, code)
			_, err := identity.Authenticate(t.Context(), app, "generic", token)
			wantRejected(t, err) // a token belongs to one adapter
			_, err = identity.Authenticate(t.Context(), app, adapter, token)
			must(t, err)
			end(t, admin, p.DeviceID)
			_, err = identity.Authenticate(t.Context(), app, adapter, token)
			wantRejected(t, err)
			devices, err := identity.ListDevices(t.Context(), admin)
			must(t, err)
			if len(devices) != 1 || devices[0].State != name || devices[0].LastUsedAt == nil {
				t.Fatalf("got %+v", devices)
			}
		})
	}
}

// spec: tenancy/Upload credentials
func TestOnlyHashesAreStored(t *testing.T) {
	t.Parallel()
	admin, app, code := setup(t)
	token, _ := pair(t, app, code)
	var rows string
	must(t, admin.QueryRow(t.Context(), `SELECT concat((SELECT string_agg(c::text, '') FROM credential c),
		(SELECT string_agg(p::text, '') FROM pairing_code p))`).Scan(&rows))
	secret := strings.ReplaceAll(code, "-", "")[5:]
	if rows == "" || strings.Contains(rows, token) || strings.Contains(rows, secret) {
		t.Fatal("a token or code is stored in clear text")
	}
}

// spec: tenancy/Tenant isolation in the database
func TestServiceCannotEnumerate(t *testing.T) {
	t.Parallel()
	admin, app, code := setup(t)
	pair(t, app, code)
	newCode(t, admin)
	ctx := t.Context()
	var n int
	must(t, app.QueryRow(ctx, "SELECT count(*) FROM credential").Scan(&n))
	if n != 0 {
		t.Fatalf("the service sees %d credentials without a tenant", n)
	}
	for _, sql := range []string{
		"SELECT FROM pairing_code",
		"INSERT INTO credential (tenant_id, adapter, label, token_hash) VALUES (uuidv7(), 'x', 'x', sha256('x'))",
		"UPDATE credential SET revoked_at = NULL",
		"SET ROLE vitalsink_identity",
	} {
		_, err := app.Exec(ctx, sql)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("%s: got %v, want permission denied", sql, err)
		}
	}
	must(t, app.QueryRow(ctx, "SELECT count(*) FROM redeem_pairing_code(NULL, NULL, NULL, NULL)").Scan(&n))
	if n != 0 {
		t.Fatal("NULL arguments matched a code")
	}
	// Any other login, such as a dashboard one, must not call the functions.
	must(t, admin.QueryRow(ctx, `SELECT count(*) FROM pg_proc p, aclexplode(p.proacl) a
		WHERE p.proname IN ('authenticate_token', 'redeem_pairing_code')
			AND a.grantee NOT IN ('vitalsink_app'::regrole, 'vitalsink_identity'::regrole)`).Scan(&n))
	if n != 0 {
		t.Fatalf("%d unexpected grants on the functions", n)
	}
}

// spec: tenancy/Tenant administration
func TestDeleteTenantRemovesCredentials(t *testing.T) {
	t.Parallel()
	admin, app, code := setup(t)
	token, _ := pair(t, app, code)
	open := newCode(t, admin)
	must(t, identity.CreateTenant(t.Context(), admin, "ben", "UTC"))
	must(t, identity.DeleteTenant(t.Context(), admin, "anna"))
	_, err := identity.Authenticate(t.Context(), app, adapter, token)
	wantRejected(t, err)
	redeemFails(t, app, adapter, open)
	tenants, err := identity.ListTenants(t.Context(), admin)
	must(t, err)
	if len(tenants) != 1 || tenants[0].Name != "ben" {
		t.Fatalf("got %+v", tenants)
	}
	if identity.DeleteTenant(t.Context(), admin, "anna") == nil {
		t.Fatal("deleting an unknown tenant: want an error")
	}
}

// Forced row-level security binds a table owner that is not a superuser,
// so the functions must not depend on who ran the migration.
func TestMigrationOwnerWithoutSuperuser(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := testdb.New(t) // also makes sure that the shared roles exist
	root := testdb.Pool(t, d.OwnerURL)
	name := "m_" + strings.ToLower(rand.Text())
	exec(t, root, "CREATE ROLE "+name+" LOGIN CREATEROLE PASSWORD 'test'")
	t.Cleanup(func() {
		for _, sql := range []string{"DROP DATABASE IF EXISTS " + name + " WITH (FORCE)", "DROP ROLE " + name} {
			if _, err := root.Exec(ctx, sql); err != nil {
				t.Error(err)
			}
		}
	})
	exec(t, root, "CREATE DATABASE "+name+" OWNER "+name)
	// What PostgreSQL gives a CREATEROLE user for a role it created itself.
	exec(t, root, "GRANT vitalsink_identity, vitalsink_retention, vitalsink_dashboard, vitalsink_logins TO "+name+" WITH ADMIN TRUE, INHERIT FALSE, SET FALSE")

	in := func(base, user string) string {
		u, err := url.Parse(base)
		must(t, err)
		u.Path = "/" + name
		if user != "" {
			u.User = url.UserPassword(user, "test")
		}
		return u.String()
	}
	must(t, db.Migrate(ctx, in(d.OwnerURL, name)))
	owner, err := pgx.Connect(ctx, in(d.OwnerURL, name))
	must(t, err)
	defer func() { _ = owner.Close(ctx) }()
	admin, app := testdb.Pool(t, in(d.AdminURL, "")), testdb.Pool(t, in(d.AppURL, ""))
	must(t, identity.CreateTenant(ctx, admin, "anna", "UTC"))
	code := newCode(t, admin)
	redeemFails(t, app, adapter, wrong(code))
	token, _ := pair(t, app, code)
	_, err = identity.Authenticate(ctx, app, adapter, token)
	must(t, err)
	var n int
	must(t, owner.QueryRow(ctx, "SELECT count(*) FROM credential").Scan(&n))
	if n != 0 {
		t.Fatal("the owner sees rows, so this test does not cover forced row-level security")
	}
}
