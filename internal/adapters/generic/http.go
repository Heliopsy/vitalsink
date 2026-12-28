package generic

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/db"
	"github.com/thereisnotime/vitalsink/internal/identity"
	"github.com/thereisnotime/vitalsink/internal/ingest"
	"github.com/thereisnotime/vitalsink/internal/upload"
)

const (
	adapter = "generic"
	kind    = "upload"

	// MaxBytes limits a message, before and after decompression.
	MaxBytes     = 4 << 20
	maxPairBytes = 4 << 10
)

type api struct {
	pool *pgxpool.Pool
	in   *ingest.Ingester
}

// Routes adds the addresses of this adapter. They all start with /v1/generic/, which no
// phone app uses.
func Routes(mux *http.ServeMux, pool *pgxpool.Pool, in *ingest.Ingester) {
	a := api{pool, in}
	mux.HandleFunc("POST /v1/generic/pair", a.pair)
	mux.HandleFunc("POST /v1/generic/upload", a.upload)
}

type failure struct {
	Error    string `json:"error"`
	Position string `json:"position,omitempty"`
	MaxBytes int    `json:"max_bytes,omitempty"`
}

func (a api) pair(w http.ResponseWriter, r *http.Request) {
	body, err := upload.ReadBody(w, r, maxPairBytes)
	if err != nil {
		refuseBody(w, err, maxPairBytes)
		return
	}
	var code string
	p := newReader(body)
	err = p.object(func(name string) error {
		if name != "code" {
			return p.unknownField()
		}
		return p.text(&code, idPattern, "must be a pairing code")
	}, "code")
	if err == nil {
		err = p.end()
	}
	if err != nil {
		send(w, invalid(err))
		return
	}
	token, _, err := identity.Redeem(r.Context(), a.pool, adapter, code)
	switch {
	case errors.Is(err, identity.ErrRejected):
		send(w, answer(http.StatusUnauthorized, failure{Error: "the code is wrong, used or expired"}))
	case err != nil:
		unavailable(w, "pairing failed", err)
	default:
		send(w, answer(http.StatusOK, struct {
			Token    string `json:"token"`
			MaxBytes int    `json:"max_bytes"`
		}{token, MaxBytes}))
	}
}

func (a api) upload(w http.ResponseWriter, r *http.Request) {
	device, err := upload.Authenticate(r, a.pool, adapter)
	if errors.Is(err, identity.ErrRejected) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		send(w, answer(http.StatusUnauthorized, failure{Error: "the token is missing, wrong or revoked"}))
		return
	}
	if err != nil {
		unavailable(w, "login failed", err)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if key != "" && !idPattern.MatchString(key) {
		send(w, answer(http.StatusBadRequest, failure{Error: "Idempotency-Key must be 1 to 200 printable ASCII characters"}))
		return
	}
	body, err := upload.ReadBody(w, r, MaxBytes)
	if err != nil {
		refuseBody(w, err, MaxBytes)
		return
	}
	handle := func(ctx context.Context) (upload.Answer, error) {
		return a.receive(ctx, device, body)
	}
	var got upload.Answer
	if key == "" {
		got, err = handle(r.Context())
	} else {
		got, err = upload.Once(r.Context(), a.pool, device, key, body, handle)
	}
	switch {
	case errors.Is(err, upload.ErrKeyReused):
		send(w, answer(http.StatusConflict, failure{Error: "this Idempotency-Key was used for another message"}))
	case err != nil:
		unavailable(w, "upload failed", err)
	default:
		send(w, got)
	}
}

// receive returns an error only for a temporary fault.
func (a api) receive(ctx context.Context, device identity.Principal, body []byte) (upload.Answer, error) {
	res, err := a.in.Receive(ctx, device.TenantID, ingest.Message{Adapter: adapter, Kind: kind, DeviceID: device.DeviceID, Body: body})
	if errors.Is(err, ingest.ErrUnparseable) {
		return invalid(err), nil
	}
	if err != nil {
		return upload.Answer{}, err
	}
	return answer(http.StatusOK, struct {
		Status   string         `json:"status"`
		Rejected int            `json:"rejected"`
		Unknown  map[string]int `json:"unknown"`
		Expired  int            `json:"expired"`
	}{"stored", len(res.Rejected), res.Unknown, res.Expired}), nil
}

func invalid(err error) upload.Answer {
	f := failure{Error: "the message cannot be read"}
	if p, ok := errors.AsType[*problem](err); ok {
		f = failure{Error: p.reason, Position: p.position}
	}
	return answer(http.StatusUnprocessableEntity, f)
}

func refuseBody(w http.ResponseWriter, err error, limit int) {
	if errors.Is(err, upload.ErrTooLarge) {
		send(w, answer(http.StatusRequestEntityTooLarge, failure{Error: "the message is too large, split it", MaxBytes: limit}))
		return
	}
	send(w, answer(http.StatusBadRequest, failure{Error: "the body cannot be read, only gzip compression is supported"}))
}

func unavailable(w http.ResponseWriter, what string, err error) {
	slog.Error(what, "adapter", adapter, "error", db.Safe(err))
	w.Header().Set("Retry-After", "60")
	send(w, answer(http.StatusServiceUnavailable, failure{Error: "temporary fault, send it again later"}))
}

func answer(status int, v any) upload.Answer {
	b, err := json.Marshal(v)
	if err != nil { // only possible with a type that JSON does not have
		panic(err)
	}
	return upload.Answer{Status: status, Body: append(b, '\n')}
}

func send(w http.ResponseWriter, a upload.Answer) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(a.Status)
	_, _ = w.Write(a.Body)
}
