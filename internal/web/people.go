package web

import (
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/identity"
)

const passwordPage = "/people/password"

// peopleRoutes adds what only administrators may do. The database checks that, not the pages.
func (a *app) peopleRoutes() {
	a.page("GET /people", func(w http.ResponseWriter, r *http.Request, v visitor) error {
		return a.peoplePage(w, r, v, http.StatusOK, peoplePage{NewZone: v.TimeZone, Suggest: true}, "")
	})
	a.page("POST /people", a.addPerson)
	a.page("POST "+passwordPage, a.setPassword)
	a.page("GET "+passwordPage, a.showPassword)
}

type person struct {
	Name, TimeZone, Since string
	Admin, Password, Self bool
}

type peoplePage struct {
	NewName, NewZone string // what the form holds
	Zones            []zoneGroup
	Suggest          bool // the zone of the browser is better than ours
	People           []person
}

func (a *app) peoplePage(w http.ResponseWriter, r *http.Request, v visitor, status int, p peoplePage, problem string) error {
	rows, err := a.pool.Query(r.Context(), "SELECT person_name, person_time_zone, person_admin, person_password, person_since FROM web_people($1)", v.session)
	if err != nil {
		return err
	}
	if p.Zones, err = a.zones.choices(r.Context(), a.pool, p.NewZone); err != nil {
		rows.Close()
		return err
	}
	var o person
	var since time.Time
	_, err = pgx.ForEachRow(rows, []any{&o.Name, &o.TimeZone, &o.Admin, &o.Password, &since}, func() error {
		o.Self, o.Since = o.Name == v.Name, v.show.date(since.In(v.location()))
		p.People = append(p.People, o)
		return nil
	})
	if err != nil {
		return err
	}
	return a.render(w, status, view{Title: "People", Page: "people", Visitor: &v, Error: problem, Data: p})
}

// newPassword is shown once to the administrator.
type newPassword struct {
	Name, Password string
	Added          bool
}

func (a *app) addPerson(w http.ResponseWriter, r *http.Request, v visitor) error {
	ctx := r.Context()
	n := newPassword{Name: strings.TrimSpace(r.PostFormValue("name")), Password: rand.Text(), Added: true}
	zone := strings.TrimSpace(r.PostFormValue("zone"))
	refuse := func(text string) error {
		return a.peoplePage(w, r, v, http.StatusUnprocessableEntity, peoplePage{NewName: n.Name, NewZone: zone}, text)
	}
	err := identity.CheckTimeZone(ctx, a.pool, zone)
	if text, ok := problem(err); ok {
		return refuse(text)
	}
	if err != nil {
		return err
	}
	hash, err := a.newHash(ctx, n.Password)
	if err != nil {
		return err
	}
	_, err = a.pool.Exec(ctx, "SELECT web_add_person($1, $2, $3, $4)", v.session, n.Name, zone, hash)
	switch err = identity.NameError(err, n.Name); {
	case errors.Is(err, identity.ErrNameTaken):
		return refuse("There is already a person with this name.")
	case errors.Is(err, identity.ErrNameInvalid):
		return refuse("This name does not work. Use up to 63 of a-z, 0-9, - and _, starting with a letter or digit.")
	case err != nil:
		return err
	}
	return showOnce(w, r, v, passwordPage, n)
}

func (a *app) setPassword(w http.ResponseWriter, r *http.Request, v visitor) error {
	n := newPassword{Name: r.PostFormValue("name"), Password: rand.Text()}
	if n.Name == v.Name {
		// It would end this session before the password is shown.
		return a.peoplePage(w, r, v, http.StatusUnprocessableEntity, peoplePage{NewZone: v.TimeZone}, "Change your own password under Settings.")
	}
	hash, err := a.newHash(r.Context(), n.Password)
	if err != nil {
		return err
	}
	var found bool
	if err := a.pool.QueryRow(r.Context(), "SELECT web_set_password($1, $2, $3)", v.session, n.Name, hash).Scan(&found); err != nil {
		return err
	}
	if !found {
		return a.peoplePage(w, r, v, http.StatusNotFound, peoplePage{NewZone: v.TimeZone}, "There is no person with this name.")
	}
	return showOnce(w, r, v, passwordPage, n)
}

func (a *app) showPassword(w http.ResponseWriter, r *http.Request, v visitor) error {
	var n newPassword
	shown, err := takeOnce(w, r, v, passwordPage, &n)
	if err != nil {
		return err
	}
	data := struct {
		newPassword
		Shown   bool
		Address string
	}{n, shown, address(r)}
	return a.render(w, http.StatusOK, view{Title: "New password", Page: "password", Visitor: &v, Data: data})
}
