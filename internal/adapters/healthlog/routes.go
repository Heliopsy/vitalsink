// Package healthlog is the server side of the Android app HealthLog Sync. It is written
// from the source of the app (Apache-2.0), see docs/android.md for the reviewed commit.
package healthlog

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/upload"
)

// Name is the name of the adapter.
const Name = "healthlog-sync"

// imitates is the HealthLog version whose protocol this is.
const imitates = "1.51.0"

// The limits the app is told, and held to.
const (
	maxItems         = 500
	maxSamples       = 5000
	maxBytes         = 4 << 20
	batchesPerMinute = 60
)

var validKey = regexp.MustCompile(`^[A-Za-z0-9_:.-]{8,128}$`)

type handler struct {
	pool  *pgxpool.Pool
	in    *ingest.Ingester
	limit limiter
}

// Routes adds the addresses the app calls.
func Routes(mux *http.ServeMux, pool *pgxpool.Pool, in *ingest.Ingester) {
	h := &handler{pool: pool, in: in, limit: limiter{seen: map[string]window{}}}
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, _ *http.Request) {
		send(w, data(map[string]any{"version": imitates, "features": []string{"health-connect.sync"}}))
	})
	mux.HandleFunc("POST /api/health-connect/pair", h.pair)
	mux.HandleFunc("GET /api/health-connect/state", h.state)
	mux.HandleFunc("POST /api/health-connect/batch", h.batch)
}

func (h *handler) pair(w http.ResponseWriter, r *http.Request) {
	body, err := upload.ReadBody(w, r, 16<<10)
	var req struct {
		Code string `json:"code"`
	}
	if err != nil || json.Unmarshal(body, &req) != nil {
		send(w, failure(http.StatusBadRequest, "malformed", "The request cannot be read"))
		return
	}
	token, p, err := identity.Redeem(r.Context(), h.pool, Name, req.Code)
	switch {
	case errors.Is(err, identity.ErrRejected):
		send(w, failure(http.StatusUnauthorized, "health-connect.pair.code_invalid", "The code is unknown, expired or used"))
	case err != nil:
		unavailable(w, "", err)
	default:
		send(w, data(map[string]any{"token": token, "deviceId": p.DeviceID, "server": map[string]string{"version": imitates}}))
	}
}

// state tells the app what to send: everything it can. For a type that was not listed before,
// the app sends the whole history, if the user allowed it.
func (h *handler) state(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.device(w, r); !ok {
		return
	}
	types := slices.Concat(slices.Collect(maps.Keys(spots)), others, kept)
	aggregates := slices.Concat(slices.Collect(maps.Keys(totals)), keptTotals)
	slices.Sort(types)
	slices.Sort(aggregates)
	send(w, data(map[string]any{
		"wantedTypes":      types,
		"wantedAggregates": aggregates,
		// Older heart rate and oxygen would come as hourly averages.
		"rawHeartRateFrom": "1970-01-01T00:00:00Z",
		"rawDenseFrom":     "1970-01-01T00:00:00Z",
		"capabilities":     []string{"record-origin", "record-detail", "gzip", "workout-detail"},
		"storesRoutes":     true,
		"limits": map[string]int{
			"maxItems": maxItems, "maxSamples": maxSamples, "maxBytes": maxBytes, "batchesPerMinute": batchesPerMinute,
		},
	}))
}

func (h *handler) batch(w http.ResponseWriter, r *http.Request) {
	p, ok := h.device(w, r)
	if !ok {
		return
	}
	if wait := h.limit.wait(p.DeviceID, time.Now()); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait/time.Second)+1))
		send(w, failure(http.StatusTooManyRequests, "rate_limited", "Too many batches"))
		return
	}
	body, err := upload.ReadBody(w, r, maxBytes)
	if errors.Is(err, upload.ErrTooLarge) {
		send(w, tooLarge)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if err != nil || !validKey.MatchString(key) {
		// The app answers 400 by sending the batch once more without compression.
		send(w, failure(http.StatusBadRequest, "malformed", "The body or the Idempotency-Key cannot be read"))
		return
	}
	a, err := upload.Once(r.Context(), h.pool, p, key, body, func(ctx context.Context) (upload.Answer, error) {
		return h.store(ctx, p, body)
	})
	switch {
	case errors.Is(err, upload.ErrKeyReused):
		send(w, failure(http.StatusConflict, "idempotency_key_reused", "The Idempotency-Key was used for another batch"))
	case err != nil:
		unavailable(w, p.DeviceID, err)
	default:
		send(w, a)
	}
}

// store returns an error only for a temporary fault.
func (h *handler) store(ctx context.Context, p identity.Principal, body []byte) (upload.Answer, error) {
	m := ingest.Message{Adapter: Name, Kind: "batch", DeviceID: p.DeviceID, Body: body}
	u, err := read(m)
	if err == nil && (len(u.items) > maxItems || u.samples > maxSamples) {
		return tooLarge, nil
	}
	// A body that cannot be parsed is stored too. The ingester finds the same error.
	res, err := h.in.Receive(ctx, p.TenantID, m)
	if errors.Is(err, ingest.ErrUnparseable) {
		// The app halves the batch after a 422, to find the item that is at fault.
		return failure(http.StatusUnprocessableEntity, "malformed", "The batch cannot be used"), nil
	}
	if err != nil {
		return upload.Answer{}, err
	}
	return data(answer(u.items, res)), nil
}

type answered struct {
	Accepted int    `json:"accepted"`
	Results  []item `json:"results"`
}

// answer adds what became of the items when they were stored. A record counts as rejected
// if any part of it was. The app treats "inserted", "updated" and "unchanged" the same, so
// "inserted" stands for all three.
func answer(items []item, res ingest.Result) answered {
	rejected, outdated := map[string]string{}, map[string]bool{}
	for _, r := range res.Rejected {
		rejected[r.RecordID] = reason(r.Reason)
	}
	for _, id := range res.Outdated {
		outdated[id] = true
	}
	a := answered{Results: items}
	for i := range items {
		it := &items[i]
		if it.Reason != "" {
			continue
		}
		if why, ok := rejected[it.id]; ok {
			it.Status, it.Reason = "rejected", why
		} else if outdated[it.id] && it.Kind != "delete" {
			it.Status, it.Reason = "skipped", "stale"
		} else {
			a.Accepted++
		}
	}
	return a
}

// reason translates into the words the app can explain to its user.
func reason(why string) string {
	switch why {
	case "impossible time":
		return "time_invalid"
	case "impossible value":
		return "out_of_range"
	case "unknown sleep stage":
		return "unknown_stage"
	}
	return "malformed"
}

// device answers the request itself if the token is not good.
func (h *handler) device(w http.ResponseWriter, r *http.Request) (identity.Principal, bool) {
	p, err := upload.Authenticate(r, h.pool, Name)
	switch {
	case errors.Is(err, identity.ErrRejected):
		send(w, failure(http.StatusUnauthorized, "unauthorized", "This device is not paired"))
	case err != nil:
		unavailable(w, "", err)
	}
	return p, err == nil
}

var tooLarge = failure(http.StatusRequestEntityTooLarge, "too_large", "The batch is over the announced limits")

// unavailable sends no Retry-After. The app then waits longer after each attempt.
func unavailable(w http.ResponseWriter, device string, err error) {
	slog.Error("upload failed", "adapter", Name, "device", device, "error", db.Safe(err))
	send(w, failure(http.StatusServiceUnavailable, "unavailable", "Try again later"))
}

// The app takes a 401 seriously only in this envelope. Anything else could be a proxy.
type envelope struct {
	Data  any               `json:"data"`
	Error *string           `json:"error"`
	Meta  map[string]string `json:"meta,omitempty"`
}

func data(v any) upload.Answer { return encode(http.StatusOK, envelope{Data: v}) }

func failure(status int, code, message string) upload.Answer {
	return encode(status, envelope{Error: &message, Meta: map[string]string{"errorCode": code}})
}

func encode(status int, e envelope) upload.Answer {
	b, err := json.Marshal(e)
	if err != nil {
		panic(err) // only strings, numbers and lists get here
	}
	return upload.Answer{Status: status, Body: b}
}

func send(w http.ResponseWriter, a upload.Answer) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(a.Status)
	_, _ = w.Write(a.Body)
}

// limiter counts the batches of each device. Every copy of the service counts for itself.
type limiter struct {
	mu   sync.Mutex
	seen map[string]window
}

type window struct {
	start time.Time
	count int
}

// wait returns how long the device has to wait, or zero.
func (l *limiter) wait(device string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.seen[device]
	if now.Sub(w.start) >= time.Minute {
		w = window{start: now}
	}
	if w.count >= batchesPerMinute {
		return w.start.Add(time.Minute).Sub(now)
	}
	w.count++
	l.seen[device] = w
	return 0
}
