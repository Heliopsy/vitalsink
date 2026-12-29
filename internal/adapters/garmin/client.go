// Package garmin fetches a person's data with their personal API key.
//
// The paths come from Garmin's own OpenAPI description, see docs/garmin.md.
package garmin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/db"
)

// Fixed on purpose: a setting could send keys and health data to another host.
const (
	baseURL   = "https://personal.connectapi.garmin.com"
	tokenPath = "/personalapitoken-service/personal-api/personal-api-key/token" //nolint:gosec // a path
)

const (
	// A longer wait ends the run. The next run continues.
	maxWait = 2 * time.Minute
	// Larger than any answer or activity file seen so far.
	maxBody = 64 << 20
	// How often one request is sent again after a rate limit.
	maxTries = 3
)

// A little more than a second, so that network delays cannot push two requests into one.
var gap = 1100 * time.Millisecond

// failure is a request without a usable answer. Its code is stored and logged, so it never
// holds anything from the answer.
type failure struct {
	code   string
	status int       // 0 without an answer
	stop   bool      // the next request would fail as well
	until  time.Time // set after a rate limit
}

func (f *failure) Error() string { return f.code }

// temporary failures are worth another try. The others mean that this account does not get
// this kind of data.
func (f *failure) temporary() bool { return f.stop || f.status < 400 || f.status >= 500 }

type token struct {
	key, bearer string
	expires     time.Time
}

type client struct {
	pool *pgxpool.Pool
	http http.Client

	mu     sync.Mutex
	tokens map[string]token // by tenant, only in memory
}

func newClient(pool *pgxpool.Pool) *client {
	return &client{pool: pool, tokens: map[string]token{}, http: http.Client{
		Timeout: time.Minute,
		// A redirect could lead to another host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// get returns nil if Garmin has nothing for this request.
func (c *client) get(ctx context.Context, tenantID, key, path string, query url.Values) ([]byte, error) {
	body, _, err := c.find(ctx, tenantID, key, path, query)
	return body, err
}

// find also tells whether Garmin said "not found" instead of giving an empty answer.
func (c *client) find(ctx context.Context, tenantID, key, path string, query url.Values) (body []byte, missing bool, err error) {
	return c.request(ctx, http.MethodGet, tenantID, key, path, query)
}

func (c *client) request(ctx context.Context, method, tenantID, key, path string, query url.Values) (body []byte, missing bool, err error) {
	for renewed := false; ; renewed = true {
		bearer, err := c.bearer(ctx, tenantID, key)
		if err != nil {
			return nil, false, err
		}
		target := baseURL + path
		if len(query) > 0 {
			target += "?" + query.Encode()
		}
		body, err := c.send(ctx, method, target, "Bearer "+bearer)
		f, ok := errors.AsType[*failure](err)
		switch {
		case ok && f.status == http.StatusNotFound:
			return nil, true, nil
		case ok && f.status == http.StatusUnauthorized && !renewed:
			// Tokens can be revoked before they expire.
			c.mu.Lock()
			delete(c.tokens, tenantID)
			c.mu.Unlock()
			continue
		}
		return body, false, err
	}
}

// bearer returns a token that is valid for at least another hour, as Garmin's own client does.
func (c *client) bearer(ctx context.Context, tenantID, key string) (string, error) {
	c.mu.Lock()
	t, ok := c.tokens[tenantID]
	c.mu.Unlock()
	if ok && t.key == key && time.Until(t.expires) > time.Hour {
		return t.bearer, nil
	}
	t, err := c.exchange(ctx, key)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	c.tokens[tenantID] = t
	c.mu.Unlock()
	return t.bearer, nil
}

// exchange trades a key for a token. There are no refresh tokens.
func (c *client) exchange(ctx context.Context, key string) (token, error) {
	body, err := c.send(ctx, http.MethodPost, baseURL+tokenPath, "ApiKey "+key)
	if err != nil {
		if f, ok := errors.AsType[*failure](err); ok {
			// Without a token, every other request fails too.
			return token{}, &failure{code: "token_" + f.code, status: f.status, stop: true, until: f.until}
		}
		return token{}, err
	}
	t := token{key: key, bearer: strings.TrimSpace(string(body))}
	parts := strings.Split(t.bearer, ".")
	if len(parts) == 3 {
		var claims struct {
			Exp float64 `json:"exp"`
		}
		if b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "=")); err == nil &&
			json.Unmarshal(b, &claims) == nil && claims.Exp > 0 {
			t.expires = time.Unix(int64(claims.Exp), 0)
			return t, nil
		}
	}
	return token{}, &failure{code: "token_unreadable", stop: true}
}

// send makes one request, and repeats it after a short rate limit.
func (c *client) send(ctx context.Context, method, target, authorization string) ([]byte, error) {
	for try := 1; ; try++ {
		if err := c.turn(ctx); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, method, target, nil)
		if err != nil {
			return nil, errors.New("cannot build the request")
		}
		req.Header.Set("Authorization", authorization)
		req.Header.Set("Accept", "*/*")
		req.Header.Set("User-Agent", "vitalsink")
		res, err := c.http.Do(req) //nolint:gosec // fixed host
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// The message of err holds the address with an activity id or day.
			return nil, &failure{code: "unreachable", stop: true}
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
		_ = res.Body.Close()
		switch {
		case res.StatusCode == http.StatusTooManyRequests:
			until, err := c.slowDown(ctx, res.Header.Get("Retry-After"))
			if err != nil {
				return nil, err
			}
			if try == maxTries || time.Until(until) > maxWait {
				return nil, &failure{code: "rate_limited", status: res.StatusCode, stop: true, until: until}
			}
			continue
		case res.StatusCode < 200 || res.StatusCode > 299:
			return nil, &failure{code: "http_" + strconv.Itoa(res.StatusCode), status: res.StatusCode}
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case err != nil:
			return nil, &failure{code: "unreachable", stop: true}
		case len(body) > maxBody:
			return nil, &failure{code: "too_large", status: http.StatusRequestEntityTooLarge}
		}
		if _, err := c.pool.Exec(ctx, "UPDATE garmin_pace SET refusals = 0 WHERE refusals > 0"); err != nil {
			return nil, db.Safe(err)
		}
		if len(body) == 0 {
			return nil, nil
		}
		return body, nil
	}
}

// turn waits until the next request may start. The time lies in the database, so that the
// limit holds for all jobs, the command line and every copy of the service together.
func (c *client) turn(ctx context.Context) error {
	var wait time.Duration
	err := c.pool.QueryRow(ctx, `UPDATE garmin_pace SET next_at = greatest(next_at, clock_timestamp()) + $1::interval
		WHERE next_at < clock_timestamp() + $2::interval
		RETURNING greatest(old.next_at - clock_timestamp(), interval '0')`, gap, maxWait).Scan(&wait)
	if errors.Is(err, pgx.ErrNoRows) {
		var until time.Time
		if err := c.pool.QueryRow(ctx, "SELECT next_at FROM garmin_pace").Scan(&until); err != nil {
			return db.Safe(err)
		}
		return &failure{code: "rate_limited", status: http.StatusTooManyRequests, stop: true, until: until}
	}
	if err != nil {
		return db.Safe(err)
	}
	select {
	case <-time.After(wait):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// slowDown holds back all requests as long as Garmin asks for. Without a time from Garmin it
// starts with a minute and doubles up to an hour.
func (c *client) slowDown(ctx context.Context, retryAfter string) (time.Time, error) {
	var wait time.Duration
	if s, err := strconv.Atoi(retryAfter); err == nil {
		wait = time.Duration(min(max(s, 1), 86400)) * time.Second
	} else if at, err := http.ParseTime(retryAfter); err == nil {
		wait = min(max(time.Until(at), time.Second), 24*time.Hour)
	}
	var until time.Time
	err := c.pool.QueryRow(ctx, `UPDATE garmin_pace SET refusals = refusals + 1,
			next_at = greatest(next_at, clock_timestamp() + CASE WHEN $1::interval > '0' THEN $1::interval
				ELSE least(interval '1 minute' * 2 ^ least(refusals, 10), interval '1 hour') END)
		RETURNING next_at`, wait).Scan(&until)
	return until, db.Safe(err)
}
