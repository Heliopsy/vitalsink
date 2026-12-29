package web

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/readapi"
)

const newAppPage = "/settings/apps/new"

// appRoutes adds tokens for programs that read the person's data.
func (a *app) appRoutes() {
	a.page("POST /settings/apps", a.addApp)
	a.page("GET "+newAppPage, a.showApp)
	a.page("POST /settings/apps/revoke", a.revokeApp)
}

// appChoice is one token in the list on the settings page.
type appChoice struct {
	ID, Name, State         string
	Created, LastUsed, Ends string
	Active                  bool
}

type lifetime struct {
	Days  int
	Title string
}

func lifetimes() []lifetime {
	var out []lifetime
	for _, d := range readapi.Lifetimes {
		t := "No end"
		if d > 0 {
			t = dayCount(d)
		}
		out = append(out, lifetime{d, t})
	}
	return out
}

func (p *settingsPage) apps(tx pgx.Tx, r *http.Request, v visitor) error {
	all, err := readapi.List(r.Context(), tx)
	for _, t := range all {
		c := appChoice{ID: t.ID, Name: t.Name, Created: v.clock(&t.CreatedAt), LastUsed: v.clock(t.LastUsedAt), Ends: v.clock(t.ExpiresAt), Active: t.State == "active"}
		switch t.State {
		case "revoked":
			c.State = "revoked on " + v.clock(t.RevokedAt)
		case "expired":
			c.State = "ended on " + c.Ends
		}
		p.Apps = append(p.Apps, c)
	}
	p.Lifetimes, p.MaxApps = lifetimes(), readapi.MaxTokens
	return err
}

// newApp is what the page after creating a token shows, once.
type newApp struct{ Name, Token string }

func (a *app) addApp(w http.ResponseWriter, r *http.Request, v visitor) error {
	n := newApp{Name: r.PostFormValue("name")}
	days, err := strconv.Atoi(r.PostFormValue("days"))
	if err != nil || !slices.Contains(readapi.Lifetimes, days) {
		return a.settingsPage(w, r, v, http.StatusUnprocessableEntity, "Choose how long the token works.")
	}
	err = a.in(r.Context(), v, func(tx pgx.Tx) error {
		n.Token, err = readapi.Create(r.Context(), tx, v.TenantID, n.Name, days)
		return err
	})
	switch {
	case errors.Is(err, readapi.ErrName):
		return a.settingsPage(w, r, v, http.StatusUnprocessableEntity, "Give the app a name of up to 100 characters.")
	case errors.Is(err, readapi.ErrTooMany):
		return a.settingsPage(w, r, v, http.StatusUnprocessableEntity,
			fmt.Sprintf("You have %d tokens that work. Revoke one you no longer use first.", readapi.MaxTokens))
	case err != nil:
		return err
	}
	return showOnce(w, r, v, newAppPage, n)
}

func (a *app) showApp(w http.ResponseWriter, r *http.Request, v visitor) error {
	var n newApp
	ok, err := takeOnce(w, r, v, newAppPage, &n)
	if err != nil {
		return err
	}
	data := struct {
		newApp
		Shown          bool
		Address, Limit string
	}{newApp: n, Shown: ok, Address: address(r) + readapi.Base, Limit: strconv.Itoa(readapi.Burst)}
	return a.render(w, http.StatusOK, view{Title: "New app token", Page: "app", Visitor: &v, Data: data})
}

func (a *app) revokeApp(w http.ResponseWriter, r *http.Request, v visitor) error {
	var found bool
	err := a.pool.QueryRow(r.Context(), "SELECT web_revoke_app($1, $2)", v.session, r.PostFormValue("app")).Scan(&found)
	if err != nil {
		return err
	}
	if !found {
		return a.settingsPage(w, r, v, http.StatusNotFound, "This token does not exist.")
	}
	http.Redirect(w, r, "/settings?done=app-revoked#apps", http.StatusSeeOther)
	return nil
}
