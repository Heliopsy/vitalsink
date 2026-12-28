package web

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/thereisnotime/vitalsink/internal/db"
	"github.com/thereisnotime/vitalsink/internal/identity"
)

const (
	// As OWASP recommends for PBKDF2 with SHA-256. Older hashes keep the number they were made with.
	rounds      = 600_000
	minPassword = 12
	maxPassword = 200
)

// SetPassword stores a new random password for the web app and returns it. All sessions of
// that person end. It uses the operator role.
func SetPassword(ctx context.Context, pool db.DB, tenant string) (string, error) {
	id, err := identity.TenantID(ctx, pool, tenant)
	if err != nil {
		return "", err
	}
	password := rand.Text()
	stored, err := hashPassword(password)
	if err != nil {
		return "", err
	}
	return password, pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO web_login (tenant_id, password) VALUES ($1, $2)
			ON CONFLICT (tenant_id) DO UPDATE SET password = $2, changed_at = now()`, id, stored)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "DELETE FROM web_session WHERE tenant_id = $1", id)
		return err
	})
}

// SetAdmin decides who may add people. It uses the operator role.
func SetAdmin(ctx context.Context, pool db.DB, tenant string, admin bool) error {
	id, err := identity.TenantID(ctx, pool, tenant)
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `INSERT INTO web_login (tenant_id, admin) VALUES ($1, $2)
		ON CONFLICT (tenant_id) DO UPDATE SET admin = $2`, id, admin)
	return err
}

func checkNewPassword(password string) error {
	if n := utf8.RuneCountInString(password); n < minPassword || n > maxPassword {
		return fmt.Errorf("the password needs %d to %d characters", minPassword, maxPassword)
	}
	return nil
}

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt) // never fails, it ends the program instead
	key, err := pbkdf2.Key(sha256.New, password, salt, rounds, sha256.Size)
	if err != nil {
		return "", err
	}
	b64 := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", rounds, b64(salt), b64(key)), nil
}

// limited runs slow password work, a few at a time.
func (a *app) limited(ctx context.Context, fn func() error) error {
	select {
	case a.hashing <- struct{}{}:
		defer func() { <-a.hashing }()
		return fn()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// newHash makes the hash of a new password.
func (a *app) newHash(ctx context.Context, password string) (hash string, err error) {
	err = a.limited(ctx, func() error {
		hash, err = hashPassword(password)
		return err
	})
	return hash, err
}

func passwordFits(password, stored string) (bool, error) {
	broken := errors.New("a stored password hash is not readable")
	part := strings.Split(stored, "$")
	if len(part) != 4 || part[0] != "pbkdf2-sha256" {
		return false, broken
	}
	n, err1 := strconv.Atoi(part[1])
	salt, err2 := base64.RawStdEncoding.DecodeString(part[2])
	want, err3 := base64.RawStdEncoding.DecodeString(part[3])
	if errors.Join(err1, err2, err3) != nil || len(want) != sha256.Size {
		return false, broken
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, n, sha256.Size)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// throttle slows down guessing. It lives in memory: only the operator can restart the service,
// and names that do not exist would otherwise fill a table.
type throttle struct {
	mu    sync.Mutex
	names map[string]attempts
}

type attempts struct {
	failed int
	next   time.Time
}

const (
	freeAttempts = 5
	longestWait  = 5 * time.Minute
	maxNames     = 1000
)

// start counts an attempt, so that parallel ones cannot get around the limit. It returns how
// long to wait when there were too many.
func (t *throttle) start(name string, now time.Time) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	a := t.names[name]
	if wait := a.next.Sub(now); wait > 0 {
		return wait
	}
	if now.Sub(a.next) > time.Hour {
		a.failed = 0
	}
	a.failed++
	a.next = now
	if over := a.failed - freeAttempts; over >= 0 {
		a.next = now.Add(min(longestWait, time.Second<<min(over, 10)))
	}
	if _, known := t.names[name]; !known && len(t.names) >= maxNames {
		var oldest string
		for n, other := range t.names {
			if oldest == "" || other.next.Before(t.names[oldest].next) {
				oldest = n
			}
		}
		delete(t.names, oldest)
	}
	t.names[name] = a
	return 0
}

func (t *throttle) succeeded(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.names, name)
}
