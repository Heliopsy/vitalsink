package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"

	"github.com/thereisnotime/vitalsink/internal/config"
)

const (
	// Groups are read at sign-in only, so this is the longest that an old membership counts.
	ssoLifetime = 24 * time.Hour
	// How long somebody may take at the provider, for example to find their second factor.
	ssoPatience = 10 * time.Minute
	ssoCallback = "/login/sso/callback"
)

const (
	ssoOffline = "The sign-in service cannot be reached. Use your password, or try again later."
	ssoFailed  = "This sign-in did not work. Please start again, or use your password."
	ssoNobody  = "The account you signed in with is not linked to a person here. Ask the person who runs this server."
	ssoSeveral = "The account you signed in with has more than one group that is linked to a person here. It must be exactly one. Ask the person who runs this server."
)

// sso is sign-in with an OpenID Connect provider. Nil means off.
type sso struct {
	cfg    config.SSO
	people map[string]string // provider group to person
	http   *http.Client
	// Known after the first contact. The service starts without the provider.
	provider atomic.Pointer[oidc.Provider]
	busy     chan struct{} // limits how many requests strangers can cause at once
}

func newSSO(cfg config.SSO) (*sso, error) {
	if cfg.Issuer == "" {
		return nil, nil //nolint:nilnil // nil means off
	}
	u, err := url.Parse(cfg.Issuer)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("VITALSINK_SSO_ISSUER is not an address like https://idm.example.com")
	}
	// Whoever can change the answers of the provider can sign in as anybody.
	if local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"; u.Scheme != "https" && (u.Scheme != "http" || !local) {
		return nil, errors.New("VITALSINK_SSO_ISSUER must start with https://")
	}
	if cfg.ClientID == "" || cfg.ClientSecret == "" {
		return nil, errors.New("single sign-on needs VITALSINK_SSO_CLIENT_ID and VITALSINK_SSO_CLIENT_SECRET")
	}
	people, err := groupsToPeople(cfg.Groups)
	if err != nil {
		return nil, err
	}
	return &sso{cfg: cfg, people: people, busy: make(chan struct{}, 4), http: &http.Client{
		Timeout: 10 * time.Second,
		// The client secret goes to the address in the provider's description and nowhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("the provider redirects") },
	}}, nil
}

// groupsToPeople reads the setting that is made for Grafana, so that the operator writes it
// once: "group:vitalsink-<person>:Viewer", with spaces between entries.
func groupsToPeople(s string) (map[string]string, error) {
	people := map[string]string{}
	for i, entry := range strings.Fields(s) {
		part := strings.Split(entry, ":")
		if len(part) != 3 || part[0] == "" || part[0] == "*" || part[2] != "Viewer" {
			return nil, fmt.Errorf("VITALSINK_SSO_GROUPS, entry %d: want group:vitalsink-person:Viewer", i+1)
		}
		person, ok := strings.CutPrefix(part[1], "vitalsink-")
		if !ok || person == "" {
			return nil, fmt.Errorf("VITALSINK_SSO_GROUPS, entry %d: the name after the group must be vitalsink- and the person", i+1)
		}
		if other, twice := people[part[0]]; twice && other != person {
			return nil, fmt.Errorf("VITALSINK_SSO_GROUPS, entry %d: the group is already linked to another person", i+1)
		}
		people[part[0]] = person
	}
	if len(people) == 0 {
		return nil, errors.New("single sign-on needs VITALSINK_SSO_GROUPS, or nobody could sign in with it")
	}
	return people, nil
}

func (a *app) ssoRoutes() {
	if a.sso == nil {
		return
	}
	a.open("GET /login/sso", a.ssoStart)
	a.open("GET "+ssoCallback, a.ssoFinish)
}

func (a *app) ssoStart(w http.ResponseWriter, r *http.Request) error {
	if _, ok, err := a.visitor(r); err != nil {
		return err
	} else if ok {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return nil
	}
	ctx, done, err := a.sso.contact(r.Context())
	if err != nil {
		return err
	}
	defer done()
	p, err := a.sso.discover(ctx)
	if err != nil {
		return a.ssoRefused(w, http.StatusBadGateway, ssoOffline, "provider not usable", err)
	}
	state, nonce, verifier := rand.Text(), rand.Text(), oauth2.GenerateVerifier()
	http.SetCookie(w, ssoCookie(r, state+"."+nonce+"."+verifier, int(ssoPatience.Seconds())))
	to := a.sso.client(r, p).AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
	http.Redirect(w, r, to, http.StatusSeeOther) //nolint:gosec // the provider chose the address, the request adds one escaped value
	return nil
}

func (a *app) ssoFinish(w http.ResponseWriter, r *http.Request) error {
	c, err := r.Cookie(ssoCookie(r, "", 0).Name)
	if err != nil {
		return a.ssoRefused(w, http.StatusBadRequest, ssoFailed, "not started in this browser", nil)
	}
	// One try per start, whatever comes of it.
	http.SetCookie(w, ssoCookie(r, "", -1))
	part := strings.Split(c.Value, ".")
	query := r.URL.Query()
	if len(part) != 3 || part[0] == "" || part[1] == "" || part[2] == "" ||
		subtle.ConstantTimeCompare([]byte(part[0]), []byte(query.Get("state"))) != 1 {
		return a.ssoRefused(w, http.StatusBadRequest, ssoFailed, "answer to another start", nil)
	}
	nonce, verifier := part[1], part[2]
	if query.Get("error") != "" || query.Get("code") == "" {
		return a.ssoRefused(w, http.StatusUnauthorized, ssoFailed, "refused by the provider", &oauth2.RetrieveError{ErrorCode: query.Get("error")})
	}
	groups, reason, err := a.sso.groups(r, query.Get("code"), nonce, verifier)
	if reason != "" {
		if _, offline := errors.AsType[*url.Error](err); offline {
			return a.ssoRefused(w, http.StatusBadGateway, ssoOffline, reason, err)
		}
		return a.ssoRefused(w, http.StatusUnauthorized, ssoFailed, reason, err)
	}
	if err != nil {
		return err
	}
	person, matches := a.sso.person(groups)
	if matches == 0 {
		return a.ssoRefused(w, http.StatusForbidden, ssoNobody, fmt.Sprintf("none of %d groups is linked to a person", len(groups)), nil)
	}
	if matches > 1 {
		return a.ssoRefused(w, http.StatusForbidden, ssoSeveral, fmt.Sprintf("%d groups are linked to a person", matches), nil)
	}
	var tenant string
	err = a.pool.QueryRow(r.Context(), "SELECT person_id::text FROM web_person($1)", person).Scan(&tenant)
	if errors.Is(err, pgx.ErrNoRows) {
		return a.ssoRefused(w, http.StatusForbidden, ssoNobody, "the group is linked to a person who does not exist", nil)
	}
	if err != nil {
		return err
	}
	return a.enter(w, r, tenant, ssoLifetime)
}

// ssoRefused shows the sign-in again. The reason and err go to the log, so err must not
// carry anything about the person: see safeSSO.
func (a *app) ssoRefused(w http.ResponseWriter, status int, text, reason string, err error) error {
	if err != nil {
		slog.Warn("single sign-on refused", "reason", reason, "error", safeSSO(err))
	} else {
		slog.Warn("single sign-on refused", "reason", reason)
	}
	return a.signInPage(w, status, "", text)
}

// contact waits for a free place and returns the context for requests to the provider.
func (s *sso) contact(ctx context.Context) (context.Context, func(), error) {
	select {
	case s.busy <- struct{}{}:
		return oidc.ClientContext(ctx, s.http), func() { <-s.busy }, nil
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
}

// discover reads the provider's description once. After a failure the next sign-in tries again.
func (s *sso) discover(ctx context.Context) (*oidc.Provider, error) {
	if p := s.provider.Load(); p != nil {
		return p, nil
	}
	p, err := oidc.NewProvider(ctx, s.cfg.Issuer)
	if err != nil {
		return nil, discoveryError{err}
	}
	s.provider.Store(p)
	return p, nil
}

// client uses the address in the browser for the way back. Somebody who fakes the Host
// header changes only their own request, and the provider refuses addresses that the
// operator did not register.
func (s *sso) client(r *http.Request, p *oidc.Provider) *oauth2.Config {
	return &oauth2.Config{
		ClientID: s.cfg.ClientID, ClientSecret: s.cfg.ClientSecret, Endpoint: p.Endpoint(),
		RedirectURL: address(r) + ssoCallback, Scopes: strings.Fields(s.cfg.Scopes),
	}
}

// groups trades the code for the person's groups. A reason means that the sign-in is refused.
func (s *sso) groups(r *http.Request, code, nonce, verifier string) (groups []string, reason string, err error) {
	ctx, done, err := s.contact(r.Context())
	if err != nil {
		return nil, "", err
	}
	defer done()
	p, err := s.discover(ctx)
	if err != nil {
		return nil, "provider not usable", err
	}
	answer, err := s.client(r, p).Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, "the provider did not accept the code", err
	}
	raw, _ := answer.Extra("id_token").(string)
	// Checks the signature, issuer, audience and expiry.
	token, err := p.VerifierContext(ctx, &oidc.Config{ClientID: s.cfg.ClientID}).Verify(ctx, raw)
	if err != nil {
		return nil, "the token is not valid", err
	}
	if subtle.ConstantTimeCompare([]byte(token.Nonce), []byte(nonce)) != 1 {
		return nil, "the token belongs to another sign-in", nil
	}
	var claims struct {
		Groups []string `json:"groups"`
	}
	if err := token.Claims(&claims); err != nil {
		return nil, "the groups in the token are not a list of names", nil
	}
	return claims.Groups, "", nil
}

// person returns who the groups are linked to and how many of the groups are linked.
func (s *sso) person(groups []string) (string, int) {
	found := map[string]string{}
	var person string
	for _, g := range groups {
		if p, ok := s.people[g]; ok {
			found[g], person = p, p
		}
	}
	return person, len(found)
}

// discoveryError comes from a public document that is read before anybody signs in.
type discoveryError struct{ error }

func (d discoveryError) Unwrap() error { return d.error }

// safeSSO keeps what helps the operator. The errors of the libraries quote tokens, claims
// and answers of the provider.
func safeSSO(err error) string {
	if d, ok := errors.AsType[discoveryError](err); ok {
		return fmt.Sprintf("%.300s", d.Error())
	}
	if e, ok := errors.AsType[*oauth2.RetrieveError](err); ok {
		switch e.ErrorCode {
		case "invalid_request", "invalid_client", "invalid_grant", "unauthorized_client", "unsupported_grant_type",
			"invalid_scope", "access_denied", "unsupported_response_type", "server_error", "temporarily_unavailable",
			"login_required", "interaction_required", "consent_required", "account_selection_required":
			return e.ErrorCode
		}
		return "unknown answer"
	}
	if _, ok := errors.AsType[*oidc.TokenExpiredError](err); ok {
		return "expired, or the clock of this machine is wrong"
	}
	if e, ok := errors.AsType[*url.Error](err); ok {
		return fmt.Sprintf("%.300s", e.Err)
	}
	return "wrong signature, issuer or audience, or the keys of the provider cannot be read"
}

// ssoCookie binds a sign-in to the browser that started it. Its rules are those of the session.
func ssoCookie(r *http.Request, value string, maxAge int) *http.Cookie {
	c := cookie(r, value, maxAge) //nolint:gosec // cookie sets them
	c.Name += "-sso"
	return c
}
