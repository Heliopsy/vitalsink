package readapi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/db"
)

// Base is where every address of the API starts.
const Base = "/api/v1/read/"

// Limits of one request. Readings come in pages, everything else in one answer.
const (
	DefaultLimit   = 1000
	MaxLimit       = 5000
	maxDays        = 3700 // about ten years of daily figures, readings or insights
	maxSessionDays = 366
	maxCurveDays   = 31
)

type api struct {
	pool  *pgxpool.Pool
	limit *limiter
	now   func() time.Time
}

// Routes adds the addresses of the API.
func Routes(mux *http.ServeMux, pool *pgxpool.Pool) {
	a := &api{pool: pool, limit: newLimiter(), now: time.Now}
	a.route(mux, "metrics", nil, a.metrics)
	a.route(mux, "days", []string{"from", "to", "metrics"}, a.days)
	a.route(mux, "readings", []string{"from", "to", "metrics", "cursor", "limit", "changed_since"}, a.readings)
	a.route(mux, "sessions", []string{"from", "to", "kind", "include"}, a.sessions)
	a.route(mux, "insights", []string{"from", "to", "names"}, a.insights)
	mux.HandleFunc(Base, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			fail(w, &problem{http.StatusMethodNotAllowed, "method_not_allowed", "this API only reads, use GET"})
			return
		}
		fail(w, &problem{http.StatusNotFound, "not_found", "no such address, see docs/read-api.md"})
	})
}

// problem is an answer other than 200. Its message never contains a value or a token.
type problem struct {
	status        int
	code, message string
}

func (p *problem) Error() string { return p.message }

func badRequest(format string, args ...any) *problem {
	return &problem{http.StatusBadRequest, "bad_request", fmt.Sprintf(format, args...)}
}

// request is what every handler gets: the query and a transaction that sees the token's
// person only, at one moment, and cannot write.
type request struct {
	ctx   context.Context
	tx    pgx.Tx
	query url.Values
	app   Principal
}

func (a *api) route(mux *http.ServeMux, name string, params []string, fn func(request) (any, error)) {
	mux.HandleFunc("GET "+Base+name, func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "application/json")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		token = strings.TrimSpace(token)
		if wait := a.limit.take(sha256.Sum256([]byte(token)), a.now()); wait > 0 {
			h.Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			fail(w, &problem{http.StatusTooManyRequests, "rate_limited", "too many requests, wait and try again"})
			return
		}
		var app Principal
		err := ErrRejected
		if strings.EqualFold(scheme, "Bearer") && token != "" {
			app, err = Authenticate(r.Context(), a.pool, token)
		}
		if errors.Is(err, ErrRejected) {
			h.Set("WWW-Authenticate", "Bearer")
			fail(w, &problem{http.StatusUnauthorized, "unauthorized", "the token is missing, wrong, ended or revoked"})
			return
		}
		if err != nil {
			a.unavailable(w, r, err)
			return
		}
		q := r.URL.Query()
		for k := range q {
			if !slices.Contains(params, k) {
				fail(w, badRequest("unknown parameter %q", k))
				return
			}
		}
		var out any
		err = db.Snapshot(r.Context(), a.pool, app.TenantID, func(tx pgx.Tx) error {
			out, err = fn(request{ctx: r.Context(), tx: tx, query: q, app: app})
			return err
		})
		if p, ok := errors.AsType[*problem](err); ok {
			fail(w, p)
			return
		}
		if err != nil {
			a.unavailable(w, r, err)
			return
		}
		b, err := json.Marshal(out)
		if err != nil {
			a.unavailable(w, r, err)
			return
		}
		_, _ = w.Write(append(b, '\n'))
	})
}

func (a *api) unavailable(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		return // the client has gone
	}
	slog.Error("read api failed", "address", r.Pattern, "error", db.Safe(err))
	w.Header().Set("Retry-After", "60")
	fail(w, &problem{http.StatusServiceUnavailable, "unavailable", "temporary fault, try again later"})
}

func fail(w http.ResponseWriter, p *problem) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(p.status)
	b, _ := json.Marshal(struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}{p.code, p.message})
	_, _ = w.Write(append(b, '\n'))
}

// period reads from and to, local days that both count. Both are needed, so that nobody
// asks for ten years by mistake.
func (r request) period(most int) (from, to time.Time, err error) {
	parse := func(name string) (time.Time, error) {
		v := r.query.Get(name)
		if v == "" {
			return time.Time{}, badRequest("%s is missing, use a day like 2026-12-01", name)
		}
		d, err := time.Parse(time.DateOnly, v)
		if err != nil || d.Year() < 1970 || d.Year() > 9999 {
			return time.Time{}, badRequest("%s must be a day like 2026-12-01", name)
		}
		return d, nil
	}
	if from, err = parse("from"); err != nil {
		return
	}
	if to, err = parse("to"); err != nil {
		return
	}
	switch days := int(to.Sub(from).Hours()/24) + 1; {
	case days < 1:
		err = badRequest("from must not be after to")
	case days > most:
		err = badRequest("ask for at most %d days at once", most)
	}
	return
}

// list reads a parameter of names separated by commas. Empty means all.
func (r request) list(name string) ([]string, error) {
	v := r.query.Get(name)
	if v == "" {
		return nil, nil
	}
	out := strings.Split(v, ",")
	for _, n := range out {
		if !namePattern.MatchString(n) {
			return nil, badRequest("%s must be names separated by commas", name)
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(out))), nil
}

var namePattern = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

// metricIDs turns the names of the parameter metrics into ids. No names means all metrics.
func (r request) metricIDs() (ids []int16, names []string, err error) {
	want, err := r.list("metrics")
	if err != nil {
		return nil, nil, err
	}
	rows, _ := r.tx.Query(r.ctx, "SELECT id, name FROM metric WHERE $1::text[] IS NULL OR name = ANY($1) ORDER BY id", want)
	var id int16
	var name string
	if _, err := pgx.ForEachRow(rows, []any{&id, &name}, func() error {
		ids, names = append(ids, id), append(names, name)
		return nil
	}); err != nil {
		return nil, nil, err
	}
	for _, n := range want {
		if !slices.Contains(names, n) {
			return nil, nil, badRequest("unknown metric %q, see %smetrics", n, Base)
		}
	}
	return ids, names, nil
}

// Source is where a value came from. Its id stays the same for the person.
type Source struct {
	ID       int64  `json:"id"`
	Provider string `json:"provider"`
	Device   string `json:"device"`
	App      string `json:"app"`
}

func day(t time.Time) string { return t.Format(time.DateOnly) }

// utc writes a time as RFC 3339 in UTC, the form of every time in the API.
func utc(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
