// Package healthbridge is the receiver for the iPhone app Health Bridge, over its direct
// connection. Paths, answers and rules follow the app and its own receiver, version 1 of the
// batch format: https://github.com/roian6/apple-health-ai-bridge (Apache License 2.0),
// commit 4bcc49c0d63afebbce14a5ad9c875d3e6b63e3a7.
package healthbridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/upload"
)

const (
	// Name is the name of the adapter.
	Name = "health-bridge"
	// The app never sends more. Its own receiver has the same limit.
	maxBatch = 5_000_000
	// The app gives up after two minutes without progress. The server's usual limit is too
	// short for a full batch over a slow mobile connection.
	slowUpload = 2 * time.Minute
)

type failure struct {
	Error string `json:"error"`
}

// Routes adds the four addresses the app calls.
func Routes(mux *http.ServeMux, pool *pgxpool.Pool, in *ingest.Ingester) {
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /v1/capabilities", authenticated(pool, func(w http.ResponseWriter, _ *http.Request, _ identity.Principal) {
		answer(w, http.StatusOK, struct {
			Schema      string `json:"schema_id"`
			BatchSchema string `json:"batch_schema_id"`
			// No metric exists for food yet, but without a yes the app keeps it on the phone,
			// and it belongs into the originals.
			Nutrition bool `json:"nutrition_supported"`
		}{"health_bridge.receiver_capabilities.v1", batchSchema, true})
	}))
	mux.HandleFunc("POST "+redeemPath, redeem(pool))
	mux.HandleFunc("POST "+batchPath, authenticated(pool, func(w http.ResponseWriter, r *http.Request, p identity.Principal) {
		receive(w, r, p, pool, in)
	}))
}

func authenticated(pool *pgxpool.Pool, next func(http.ResponseWriter, *http.Request, identity.Principal)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := upload.Authenticate(r, pool, Name)
		switch {
		case errors.Is(err, identity.ErrRejected):
			w.Header().Set("WWW-Authenticate", "Bearer")
			answer(w, http.StatusUnauthorized, failure{"unauthorized"})
		case err != nil:
			fault(w, "authenticate", err, "authentication_temporarily_unavailable")
		default:
			next(w, r, p)
		}
	}
}

func receive(w http.ResponseWriter, r *http.Request, p identity.Principal, pool *pgxpool.Pool, in *ingest.Ingester) {
	// Fails only for a writer without deadlines, as in tests.
	c := http.NewResponseController(w)
	_ = c.SetReadDeadline(time.Now().Add(slowUpload))
	_ = c.SetWriteDeadline(time.Now().Add(2 * slowUpload))

	body, err := upload.ReadBody(w, r, maxBatch)
	switch {
	case errors.Is(err, upload.ErrTooLarge):
		answer(w, http.StatusRequestEntityTooLarge, failure{"batch_too_large"})
		return
	case err != nil:
		answer(w, http.StatusBadRequest, failure{"invalid_body"})
		return
	}
	// Batches have no id, but a retry sends the same bytes, and they contain the time the
	// batch was made. So the hash can serve as the id.
	sum := sha256.Sum256(body)
	a, err := upload.Once(r.Context(), pool, p, hex.EncodeToString(sum[:]), body, func(ctx context.Context) (upload.Answer, error) {
		result, err := in.Receive(ctx, p.TenantID, ingest.Message{Adapter: Name, Kind: "batch.v1", DeviceID: p.DeviceID, Body: body})
		if err != nil {
			return upload.Answer{}, err
		}
		if len(result.Rejected) > 0 || result.Expired > 0 {
			slog.Info("left out parts of a batch", "adapter", Name, "device", p.DeviceID, "rejected", len(result.Rejected), "expired", result.Expired)
		}
		b, err := decode(body)
		if err != nil {
			return upload.Answer{}, err
		}
		out, err := json.Marshal(b.receipt())
		return upload.Answer{Status: http.StatusAccepted, Body: out}, err
	})
	switch {
	case errors.Is(err, ingest.ErrUnparseable):
		// Not remembered as an answer, so that a later version can accept the same batch.
		// The app keeps it until the user tries again.
		slog.Warn("refused a batch", "adapter", Name, "device", p.DeviceID, "error", err)
		answer(w, http.StatusUnprocessableEntity, failure{"payload does not match health_bridge.batch.v1 schema"})
	case err != nil:
		fault(w, "store a batch", err, "records could not be stored")
	default:
		write(w, a.Status, a.Body)
	}
}

// fault answers with 500, which the app takes as "try again later".
func fault(w http.ResponseWriter, what string, err error, code string) {
	slog.Error("cannot "+what, "adapter", Name, "error", db.Safe(err))
	answer(w, http.StatusInternalServerError, failure{code})
}

func answer(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		status, body = http.StatusInternalServerError, nil
	}
	write(w, status, body)
}

func write(w http.ResponseWriter, status int, body []byte) {
	// The app checks both before it believes an answer.
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(body) //nolint:gosec // our own JSON
}
