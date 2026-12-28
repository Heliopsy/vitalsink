// Package identity manages tenants, pairing codes and device credentials.
//
// Redeem and Authenticate work with the service role. Everything else needs the operator
// role, or for one tenant its transaction, because row-level security hides the others.
package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/db"
)

// Adapters are the sources a device can be paired with. Garmin is missing because it uses a key.
var Adapters = []string{"healthlog-sync", "health-bridge", "generic"}

// CodeLifetime is how long a pairing code can be redeemed.
const CodeLifetime = 20 * time.Minute

// ErrRejected covers every failed pairing or login, so that callers cannot reveal the reason.
var ErrRejected = errors.New("not accepted")

// Tenant is one person.
type Tenant struct{ Name, TimeZone string }

// Device is one credential. State is active, expired or revoked.
type Device struct {
	ID, Tenant, Adapter, Label, State string
	LastUsedAt                        *time.Time
}

// Principal is who a token belongs to.
type Principal struct{ DeviceID, TenantID string }

// CreateTenant adds a tenant.
func CreateTenant(ctx context.Context, pool db.DB, name, timeZone string) error {
	if err := CheckTimeZone(ctx, pool, timeZone); err != nil {
		return err
	}
	_, err := pool.Exec(ctx, "INSERT INTO tenant (name, time_zone) VALUES ($1, $2)", name, timeZone)
	return NameError(err, name)
}

// The excluded names depend on the host.
const timeZones = `name FROM pg_timezone_names WHERE name !~ '^(posix|right)/' AND name NOT IN ('localtime', 'posixrules', 'Factory')`

// TimeZones lists the names that CheckTimeZone accepts.
func TimeZones(ctx context.Context, pool db.DB) ([]string, error) {
	rows, err := pool.Query(ctx, "SELECT "+timeZones+` ORDER BY name COLLATE "C"`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// CheckTimeZone asks PostgreSQL, which calculates local days, so its list decides.
func CheckTimeZone(ctx context.Context, pool db.DB, timeZone string) error {
	var known bool
	err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT "+timeZones+" AND name = $1)", timeZone).Scan(&known)
	if err == nil && !known {
		err = fmt.Errorf("unknown time zone %q, use a name like Europe/Berlin", timeZone)
	}
	return err
}

// Why a name was refused.
var (
	ErrNameTaken   = errors.New("already exists")
	ErrNameInvalid = errors.New("use up to 63 of a-z, 0-9, - and _, starting with a letter or digit")
)

// NameError explains why a new tenant was refused.
func NameError(err error, name string) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch pgErr.Code {
		case "23505":
			return fmt.Errorf("tenant %q %w", name, ErrNameTaken)
		case "23514":
			return fmt.Errorf("invalid tenant name %q, %w", name, ErrNameInvalid)
		}
	}
	return err
}

// ListTenants returns all tenants by name.
func ListTenants(ctx context.Context, pool db.DB) ([]Tenant, error) {
	rows, err := pool.Query(ctx, "SELECT name, time_zone FROM tenant ORDER BY name")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Tenant])
}

// TenantID finds a tenant by name.
func TenantID(ctx context.Context, pool db.DB, name string) (string, error) {
	var id string
	err := pool.QueryRow(ctx, "SELECT id::text FROM tenant WHERE name = $1", name).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", noTenant(name)
	}
	return id, err
}

// DeleteTenant removes a tenant and everything that references it.
func DeleteTenant(ctx context.Context, pool db.DB, name string) error {
	tag, err := pool.Exec(ctx, "DELETE FROM tenant WHERE name = $1", name)
	if err == nil && tag.RowsAffected() == 0 {
		return noTenant(name)
	}
	return err
}

// CreateCode returns a new pairing code. It needs the operator role.
func CreateCode(ctx context.Context, pool db.DB, tenant, adapter, label string) (string, error) {
	// Selectors are short, so dead codes must not use them up.
	if _, err := pool.Exec(ctx, "DELETE FROM pairing_code WHERE expires_at <= now()"); err != nil {
		return "", err
	}
	return AddCode(ctx, pool, tenant, adapter, label)
}

// AddCode returns a new pairing code. Only its hash is stored. The service may use it inside
// the transaction of the tenant.
func AddCode(ctx context.Context, pool db.DB, tenant, adapter, label string) (string, error) {
	if !slices.Contains(Adapters, adapter) {
		return "", fmt.Errorf("unknown adapter %q, use one of: %s", adapter, strings.Join(Adapters, ", "))
	}
	if strings.TrimSpace(label) == "" || len(label) > 100 ||
		strings.ContainsFunc(label, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "", errors.New("invalid label, use 1 to 100 printable characters")
	}
	code := newCode()
	selector, secretHash, _ := splitCode(code)
	tag, err := pool.Exec(ctx, `INSERT INTO pairing_code (selector, tenant_id, adapter, label, secret_hash, expires_at)
		SELECT $1, id, $3, $4, $5, now() + $6::interval FROM tenant WHERE name = $2`,
		selector, tenant, adapter, label, secretHash, CodeLifetime)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "", noTenant(tenant)
	}
	return code, nil
}

// Redeem turns a pairing code into a device token, which is returned only here.
// It takes a pool, not a transaction: a rollback by the caller would undo the counted attempt.
func Redeem(ctx context.Context, pool *pgxpool.Pool, adapter, code string) (string, Principal, error) {
	token := rand.Text()
	p, err := redeem(ctx, pool, adapter, code, token)
	if err != nil {
		return "", Principal{}, err
	}
	return token, p, nil
}

// RedeemWithToken is for apps that make their own token. The caller checks that it is long
// and random. Such an app repeats the request when the answer got lost. The code is used by
// then, but a valid token shows that this device is already paired.
func RedeemWithToken(ctx context.Context, pool *pgxpool.Pool, adapter, code, token string) (Principal, error) {
	p, err := redeem(ctx, pool, adapter, code, token)
	if errors.Is(err, ErrRejected) {
		return Authenticate(ctx, pool, adapter, token)
	}
	return p, err
}

func redeem(ctx context.Context, pool *pgxpool.Pool, adapter, code, token string) (Principal, error) {
	selector, secretHash, ok := splitCode(code)
	if !ok {
		return Principal{}, ErrRejected
	}
	p, err := principal(ctx, pool, "SELECT * FROM redeem_pairing_code($1, $2, $3, $4)",
		selector, secretHash, adapter, hash(token))
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" {
		return Principal{}, ErrRejected // the token exists already
	}
	return p, err
}

// Authenticate finds the device of a token and records the use.
func Authenticate(ctx context.Context, pool *pgxpool.Pool, adapter, token string) (Principal, error) {
	return principal(ctx, pool, "SELECT * FROM authenticate_token($1, $2)", hash(token), adapter)
}

// ListDevices returns the devices of all tenants, including expired and revoked ones.
func ListDevices(ctx context.Context, pool db.DB) ([]Device, error) {
	rows, err := pool.Query(ctx, `SELECT c.id::text, t.name, c.adapter, c.label,
			CASE WHEN c.revoked_at IS NOT NULL THEN 'revoked'
				WHEN c.expires_at <= now() THEN 'expired'
				ELSE 'active' END,
			c.last_used_at
		FROM credential c JOIN tenant t ON t.id = c.tenant_id
		ORDER BY t.name, c.created_at`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Device])
}

// RevokeDevice blocks a device's token for good. Repeating it keeps the first time.
func RevokeDevice(ctx context.Context, pool db.DB, id string) error {
	// Comparing as text makes a malformed id simply unknown.
	tag, err := pool.Exec(ctx,
		"UPDATE credential SET revoked_at = coalesce(revoked_at, now()) WHERE id::text = lower($1)", id)
	if err == nil && tag.RowsAffected() == 0 {
		return fmt.Errorf("no device with id %q", id)
	}
	return err
}

func principal(ctx context.Context, pool *pgxpool.Pool, sql string, args ...any) (Principal, error) {
	var p Principal
	err := pool.QueryRow(ctx, sql, args...).Scan(&p.DeviceID, &p.TenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, ErrRejected
	}
	return p, err
}

func noTenant(name string) error { return fmt.Errorf("no tenant named %q", name) }

// Health Bridge accepts typed codes only as 15 characters of this alphabet.
const (
	codeAlphabet   = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	codeLength     = 15
	selectorLength = 5
)

func newCode() string {
	b := make([]byte, codeLength)
	_, _ = rand.Read(b) // never fails, it ends the program instead
	for i := range b {
		b[i] = codeAlphabet[b[i]%32] // 32 divides 256, so every character is equally likely
	}
	return fmt.Sprintf("%s-%s-%s", b[:5], b[5:10], b[10:])
}

// splitCode ignores case, spaces and dashes, since people type codes by hand.
func splitCode(code string) (selector string, secretHash []byte, ok bool) {
	code = strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(code))
	if len(code) != codeLength || strings.Trim(code, codeAlphabet) != "" {
		return "", nil, false
	}
	return code[:selectorLength], hash(code[selectorLength:]), true
}

func hash(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}
