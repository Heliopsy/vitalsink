// Package readapi lets programs that a person chose read that person's data, with an app
// token the person created. It only reads, and every request runs as the token's tenant.
package readapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Prefix starts every app token, so that secret scanners and people can tell what it is.
const Prefix = "vsr_"

// MaxTokens is how many tokens a person may have that still work.
const MaxTokens = 20

// Lifetimes are the ends a person can choose, in days. 0 means no end.
var Lifetimes = []int{0, 30, 90, 365}

var (
	// ErrName means the name is empty, too long or has characters that cannot be shown.
	ErrName = errors.New("use 1 to 100 printable characters for the name")
	// ErrTooMany means the person has MaxTokens tokens that work.
	ErrTooMany = errors.New("too many tokens")
	// ErrRejected means the token is unknown, ended or revoked.
	ErrRejected = errors.New("not accepted")
)

// App is one token as the person sees it. State is active, expired or revoked.
type App struct {
	ID, Name, Scope, State           string
	CreatedAt                        time.Time
	LastUsedAt, ExpiresAt, RevokedAt *time.Time
}

// Principal is the token and person of a request.
type Principal struct{ AppID, TenantID string }

// Create adds a token for the tenant of tx and returns it. Only its hash is stored, so this
// is the one moment it can be shown. days 0 means it does not end.
func Create(ctx context.Context, tx pgx.Tx, tenantID, name string, days int) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "", ErrName
	}
	var active int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM app_token
		WHERE revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())`).Scan(&active)
	if err != nil {
		return "", err
	}
	if active >= MaxTokens {
		return "", ErrTooMany
	}
	token := Prefix + rand.Text()
	var ends *time.Time
	if days > 0 {
		t := time.Now().AddDate(0, 0, days)
		ends = &t
	}
	_, err = tx.Exec(ctx, "INSERT INTO app_token (tenant_id, name, token_hash, expires_at) VALUES ($1, $2, $3, $4)",
		tenantID, name, hash(token), ends)
	if err != nil {
		return "", err
	}
	return token, nil
}

// List returns the tokens of the tenant of tx, newest first.
func List(ctx context.Context, tx pgx.Tx) ([]App, error) {
	rows, _ := tx.Query(ctx, `SELECT id::text, name, scope,
			CASE WHEN revoked_at IS NOT NULL THEN 'revoked' WHEN expires_at <= now() THEN 'expired' ELSE 'active' END,
			created_at, last_used_at, expires_at, revoked_at
		FROM app_token ORDER BY created_at DESC`)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[App])
}

// Authenticate finds the person of a token. It returns ErrRejected for a bad token. Any
// other error is a temporary fault.
func Authenticate(ctx context.Context, pool *pgxpool.Pool, token string) (Principal, error) {
	if !strings.HasPrefix(token, Prefix) || len(token) > 100 {
		return Principal{}, ErrRejected
	}
	var p Principal
	err := pool.QueryRow(ctx, "SELECT app_id::text, app_tenant_id::text FROM authenticate_app($1)", hash(token)).Scan(&p.AppID, &p.TenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, ErrRejected
	}
	return p, err
}

func hash(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}
