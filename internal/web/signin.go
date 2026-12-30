package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Sessions end after this time, also when they are in use.
const sessionLifetime = 30 * 24 * time.Hour

func (a *app) signInRoutes() {
	a.open("GET /login", func(w http.ResponseWriter, r *http.Request) error {
		_, ok, err := a.visitor(r)
		if err != nil {
			return err
		}
		if ok {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return nil
		}
		return a.signInPage(w, http.StatusOK, "", "")
	})
	a.open("POST /login", a.signIn)
	a.ssoRoutes()
	a.page("POST /logout", func(w http.ResponseWriter, r *http.Request, v visitor) error {
		err := a.in(r.Context(), v, func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), "DELETE FROM web_session WHERE token_hash = $1", v.session)
			return err
		})
		if err != nil {
			return err
		}
		http.SetCookie(w, cookie(r, "", -1))
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return nil
	})
}

func (a *app) signInPage(w http.ResponseWriter, status int, name, problem string) error {
	data := struct{ Name, Provider string }{Name: name}
	if a.sso != nil {
		data.Provider = a.sso.cfg.Name
	}
	return a.render(w, status, view{Title: "Sign in", Page: "login", Error: problem, Data: data})
}

func (a *app) signIn(w http.ResponseWriter, r *http.Request) error {
	name, password := r.PostFormValue("name"), r.PostFormValue("password")
	const wrong = "The name or the password is wrong."
	// No tenant name is longer, and PostgreSQL would refuse a zero byte with an error.
	if len(name) > 63 || len(password) > 4*maxPassword || strings.ContainsRune(name, 0) {
		return a.signInPage(w, http.StatusUnauthorized, "", wrong)
	}
	if wait := a.guesses.start(name, time.Now()); wait > 0 {
		s := int(math.Ceil(wait.Seconds()))
		w.Header().Set("Retry-After", fmt.Sprint(s))
		return a.signInPage(w, http.StatusTooManyRequests, name, fmt.Sprintf("Too many attempts. Try again in %d seconds.", s))
	}
	var tenant, stored string
	err := a.pool.QueryRow(r.Context(), "SELECT person_id::text, person_password FROM web_password($1)", name).Scan(&tenant, &stored)
	if errors.Is(err, pgx.ErrNoRows) {
		// The same work as for a real name, so that the time does not tell them apart.
		stored, err = a.unlikely, nil
	}
	if err != nil {
		return err
	}
	fits, err := a.fits(r.Context(), password, stored)
	if err != nil {
		return err
	}
	if !fits || tenant == "" {
		return a.signInPage(w, http.StatusUnauthorized, name, wrong)
	}
	a.guesses.succeeded(name)
	return a.enter(w, r, tenant, sessionLifetime)
}

func (a *app) fits(ctx context.Context, password, stored string) (ok bool, err error) {
	err = a.limited(ctx, func() error {
		ok, err = passwordFits(password, stored)
		return err
	})
	return ok, err
}

// enter starts a session for a person who has proven who they are.
func (a *app) enter(w http.ResponseWriter, r *http.Request, tenant string, lifetime time.Duration) error {
	token := rand.Text()
	h := sha256.Sum256([]byte(token))
	err := a.in(r.Context(), visitor{TenantID: tenant}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), "DELETE FROM web_session WHERE expires_at <= now()"); err != nil {
			return err
		}
		_, err := tx.Exec(r.Context(), `INSERT INTO web_session (tenant_id, token_hash, expires_at)
			VALUES ($1, $2, now() + $3::interval)`, tenant, h[:], lifetime)
		return err
	})
	if err != nil {
		return err
	}
	http.SetCookie(w, cookie(r, token, int(lifetime.Seconds())))
	http.Redirect(w, r, "/", http.StatusSeeOther)
	return nil
}

// visitor finds the person of the session cookie.
func (a *app) visitor(r *http.Request) (visitor, bool, error) {
	var v visitor
	c, err := r.Cookie(cookieName(r))
	if err != nil {
		return v, false, nil //nolint:nilerr // no cookie, nobody signed in
	}
	h := sha256.Sum256([]byte(c.Value))
	v.session = h[:]
	err = a.pool.QueryRow(r.Context(), `SELECT person_id::text, person_name, person_time_zone, person_admin,
			person_date_style, person_clock = 12, person_week_start = 0, person_units = 'us', person_nickname, person_theme, person_bar FROM web_visitor($1)`, v.session).
		Scan(&v.TenantID, &v.Name, &v.TimeZone, &v.Admin, &v.show.Dates, &v.show.Twelve, &v.show.Sunday, &v.show.US, &v.Nickname, &v.Theme, &v.bar)
	if errors.Is(err, pgx.ErrNoRows) {
		return visitor{}, false, nil
	}
	return v, err == nil, err
}

// The prefix makes the browser insist on HTTPS and on this exact host.
func cookieName(r *http.Request) string {
	if secure(r) {
		return "__Host-vitalsink"
	}
	return "vitalsink"
}

func cookie(r *http.Request, value string, maxAge int) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // Secure follows the connection, plain HTTP only works on this machine
		Name: cookieName(r), Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode,
	}
}
