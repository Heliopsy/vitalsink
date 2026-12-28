// Package upload is what all adapters that receive data over HTTP share: checking the
// token, reading a body within limits and answering a repeated upload the same way.
package upload

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/db"
	"github.com/thereisnotime/vitalsink/internal/identity"
)

var (
	// ErrTooLarge means that the body is over the limit, before or after decompression.
	ErrTooLarge = errors.New("the body is too large")
	// ErrBody means that the body could not be read or decompressed.
	ErrBody = errors.New("the body cannot be read")
	// ErrKeyReused means that the key came before with another body.
	ErrKeyReused = errors.New("the idempotency key was used for another body")
)

// Authenticate finds the device of the bearer token. It returns identity.ErrRejected for
// a bad token. Any other error is a temporary fault.
func Authenticate(r *http.Request, pool *pgxpool.Pool, adapter string) (identity.Principal, error) {
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") || token == "" {
		return identity.Principal{}, identity.ErrRejected
	}
	return identity.Authenticate(r.Context(), pool, adapter, strings.TrimSpace(token))
}

// ReadBody reads the body, unpacks gzip and stops at limit bytes in both forms.
func ReadBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	packed, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return nil, ErrTooLarge
	}
	if err != nil {
		return nil, ErrBody
	}
	switch strings.ToLower(r.Header.Get("Content-Encoding")) {
	case "", "identity":
		return packed, nil
	case "gzip":
	default:
		return nil, ErrBody
	}
	z, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, ErrBody
	}
	body, err := io.ReadAll(io.LimitReader(z, limit+1))
	if err != nil {
		return nil, ErrBody
	}
	if int64(len(body)) > limit {
		return nil, ErrTooLarge
	}
	return body, nil
}

// Answer is an HTTP status and body.
type Answer struct {
	Status int
	Body   []byte // ids and counts, never health values, because it is stored
}

// Once returns the stored answer if this device sent the same key and body before.
// Otherwise it calls handle and stores what it returns. An error from handle is passed on
// and nothing is stored, so the device can try again.
//
// Two equal uploads at the same moment may both be handled. That stores the original
// twice, but never a reading, because readings are told apart by their record.
func Once(ctx context.Context, pool *pgxpool.Pool, p identity.Principal, key string, body []byte,
	handle func(context.Context) (Answer, error),
) (Answer, error) {
	sum := sha256.Sum256(body)
	find := func(tx pgx.Tx) (a Answer, found bool, err error) {
		var same bool
		err = tx.QueryRow(ctx, `SELECT sha256 = $4, status, answer FROM upload_answer
			WHERE tenant_id = $1 AND credential_id = $2 AND key = $3`,
			p.TenantID, p.DeviceID, key, sum[:]).Scan(&same, &a.Status, &a.Body)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return Answer{}, false, nil
		case err != nil:
			return Answer{}, false, fmt.Errorf("find earlier answer: %w", err)
		case !same:
			return Answer{}, true, ErrKeyReused
		}
		return a, true, nil
	}
	var a Answer
	var found bool
	err := db.InTenant(ctx, pool, p.TenantID, func(tx pgx.Tx) (err error) {
		a, found, err = find(tx)
		return err
	})
	if err != nil || found {
		return a, err
	}
	if a, err = handle(ctx); err != nil {
		return Answer{}, err
	}
	if a.Body == nil {
		a.Body = []byte{} // nil would be stored as NULL
	}
	err = db.InTenant(ctx, pool, p.TenantID, func(tx pgx.Tx) error {
		// Nobody repeats an upload after a month.
		if _, err := tx.Exec(ctx, `DELETE FROM upload_answer
			WHERE tenant_id = $1 AND created_at < now() - interval '30 days'`, p.TenantID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO upload_answer (tenant_id, credential_id, key, sha256, status, answer)
			VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING`,
			p.TenantID, p.DeviceID, key, sum[:], a.Status, a.Body)
		if err != nil || tag.RowsAffected() == 1 {
			return err
		}
		// An equal key was handled at the same moment. Its answer stands.
		a, _, err = find(tx)
		return err
	})
	if err != nil {
		return Answer{}, err
	}
	return a, nil
}
