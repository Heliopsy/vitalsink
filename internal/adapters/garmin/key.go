package garmin

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/identity"
)

// WarnBefore is how long before the end of a key the warnings start.
const WarnBefore = 14 * 24 * time.Hour

// Garmin offers at most one year.
const maxKeyLife = 367 * 24 * time.Hour

// Why a key was not stored. The messages hold nothing of the key.
var (
	ErrKeyRejected = errors.New("garmin did not accept the key")
	ErrKeyForm     = errors.New("this is not a Garmin key, it was not stored")
	ErrKeyEnd      = errors.New("the end of the key must be a date within the next year, it was not stored")
	ErrNotChecked  = errors.New("could not check the key with Garmin")
)

// Box encrypts keys with AES-256-GCM. The tenant id is part of the check, so an encrypted key
// copied to another tenant does not open.
type Box struct{ aead cipher.AEAD }

// NewBox takes the content of the key file, 64 hexadecimal digits.
func NewBox(secret string) (*Box, error) {
	b, err := hex.DecodeString(secret)
	if err != nil || len(b) != 32 {
		return nil, errors.New("VITALSINK_GARMIN_SECRET must be 64 hexadecimal digits, see: openssl rand -hex 32")
	}
	block, err := aes.NewCipher(b)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead}, nil
}

func (b *Box) seal(tenantID, key string) []byte {
	return b.aead.Seal(nil, nil, []byte(key), []byte(tenantID)) //nolint:gosec // the cipher makes a random nonce itself
}

func (b *Box) open(tenantID string, sealed []byte) (string, error) {
	key, err := b.aead.Open(nil, nil, sealed, []byte(tenantID))
	if err != nil {
		return "", errors.New("the stored Garmin key does not fit VITALSINK_GARMIN_SECRET")
	}
	return string(key), nil
}

// CheckedKey is a key that Garmin accepted. Only Check makes one.
type CheckedKey struct {
	key     string
	expires time.Time
}

// Check asks Garmin whether a key works. It takes a pool, because the answer can take a
// while and no transaction should stay open meanwhile.
func Check(ctx context.Context, pool *pgxpool.Pool, key string, expires time.Time) (CheckedKey, error) {
	key = strings.TrimSpace(key)
	if key == "" || len(key) > 8192 || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return CheckedKey{}, ErrKeyForm
	}
	if now := time.Now(); !expires.After(now) || expires.After(now.Add(maxKeyLife)) {
		return CheckedKey{}, ErrKeyEnd
	}
	if _, err := newClient(pool).exchange(ctx, key); err != nil {
		if f, ok := errors.AsType[*failure](err); ok {
			if f.status == 400 || f.status == 401 || f.status == 403 {
				return CheckedKey{}, fmt.Errorf("%w (HTTP %d), it was not stored", ErrKeyRejected, f.status)
			}
			return CheckedKey{}, fmt.Errorf("%w (%s), it was not stored. Try again later", ErrNotChecked, f.code)
		}
		return CheckedKey{}, err
	}
	return CheckedKey{key, expires}, nil
}

// Store encrypts a checked key. A new key for a connected tenant replaces the old one and
// keeps the progress. It needs the operator role, or the transaction of the tenant.
func Store(ctx context.Context, pool db.DB, box *Box, tenant string, c CheckedKey) (replaced bool, err error) {
	id, err := identity.TenantID(ctx, pool, tenant)
	if err != nil {
		return false, err
	}
	sealed := box.seal(id, c.key)
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		// The hourly sync covers the last days, so the import starts before them.
		err := tx.QueryRow(ctx, `INSERT INTO garmin_account AS a (tenant_id, key_expires_at, imported_from)
			SELECT id, $2, (now() AT TIME ZONE time_zone)::date - $3::int FROM tenant WHERE id = $1
			ON CONFLICT (tenant_id) DO UPDATE SET key_expires_at = $2, paused = false, last_error = NULL, last_error_at = NULL,
				next_sync_at = now(), import_next_at = now(), import_tries = 0
			RETURNING old.tenant_id IS NOT NULL`, id, c.expires, againDays).Scan(&replaced)
		if err != nil {
			return err
		}
		// Parameters instead of "excluded", which would need the right to read the column.
		_, err = tx.Exec(ctx, `INSERT INTO garmin_key (tenant_id, sealed) VALUES ($1, $2)
			ON CONFLICT (tenant_id) DO UPDATE SET sealed = $2`, id, sealed)
		return err
	})
	return replaced, err
}

// Connect checks and stores a key in one step, with the operator role.
func Connect(ctx context.Context, pool *pgxpool.Pool, box *Box, tenant, key string, expires time.Time) (replaced bool, err error) {
	// Before the key goes to Garmin for nothing.
	if _, err := identity.TenantID(ctx, pool, tenant); err != nil {
		return false, err
	}
	c, err := Check(ctx, pool, key, expires)
	if err != nil {
		return false, err
	}
	return Store(ctx, pool, box, tenant, c)
}

// Disconnect forgets the key and the progress. The data stays. It needs the operator role, or
// the transaction of the tenant.
func Disconnect(ctx context.Context, pool db.DB, tenant string) error {
	id, err := identity.TenantID(ctx, pool, tenant)
	if err != nil {
		return err
	}
	tag, err := pool.Exec(ctx, "DELETE FROM garmin_account WHERE tenant_id = $1", id)
	if err == nil && tag.RowsAffected() == 0 {
		return fmt.Errorf("tenant %q has no Garmin key", tenant)
	}
	return err
}

// Account is the state of one connection.
type Account struct {
	Tenant                     string
	KeyExpiresAt               time.Time
	LastSuccessAt, LastErrorAt *time.Time
	LastError                  string
	Paused                     bool
	ImportedFrom               time.Time
	ImportDone                 bool
	MoreDone                   bool     // the history of all other kinds is complete too
	Refused                    []string // kinds that Garmin does not give, by name
	Due                        bool     // the next sync waits for its turn or is running
}

// Accounts lists the connections of everybody for the operator, or of one tenant inside its
// transaction.
func Accounts(ctx context.Context, pool db.DB) ([]Account, error) {
	var history []string
	for _, m := range moreKinds {
		if !m.activity { // these come before the last ones of the others
			history = append(history, m.kind)
		}
	}
	rows, err := pool.Query(ctx, `SELECT t.name, a.key_expires_at, a.last_success_at, a.last_error_at,
			coalesce(a.last_error, ''), a.paused, a.imported_from, a.import_done,
			(SELECT count(*) FROM garmin_kind k WHERE k.tenant_id = a.tenant_id AND k.kind = ANY($1) AND (k.done OR k.problem ~ '^http_4')) = cardinality($1::text[]),
			coalesce((SELECT array_agg(k.kind) FROM garmin_kind k WHERE k.tenant_id = a.tenant_id AND k.problem ~ '^http_4'), '{}'),
			NOT a.paused AND a.next_sync_at <= now()
		FROM garmin_account a JOIN tenant t ON t.id = a.tenant_id ORDER BY t.name`, history)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Account])
	for _, a := range list {
		for i, kind := range a.Refused {
			a.Refused[i] = nameOf(kind)
		}
		slices.Sort(a.Refused)
	}
	return list, err
}
