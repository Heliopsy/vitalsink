package web

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// themes are how the pages can look. auto follows the device.
var themes = []option{{Value: "auto", Text: "Auto"}, {Value: "light", Text: "Light"}, {Value: "dark", Text: "Dark"}}

// Themes returns the choices for the template.
func (v visitor) Themes() []option {
	list := slices.Clone(themes)
	for i := range list {
		list[i].On = list[i].Value == v.Theme
	}
	return list
}

func (a *app) changeTheme(w http.ResponseWriter, r *http.Request, v visitor) error {
	theme := r.PostFormValue("theme")
	if !slices.ContainsFunc(themes, func(o option) bool { return o.Value == theme }) {
		return a.settingsPage(w, r, v, http.StatusUnprocessableEntity, "Choose Auto, Light or Dark.")
	}
	err := a.in(r.Context(), v, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `INSERT INTO region_setting (tenant_id, theme) VALUES ($1, $2)
			ON CONFLICT (tenant_id) DO UPDATE SET theme = excluded.theme`, v.TenantID, theme)
		return err
	})
	if err != nil {
		return err
	}
	http.Redirect(w, r, a.back(r, "/settings"), http.StatusSeeOther) //nolint:gosec // back allows only our own pages
	return nil
}

// back is the page that a form was on, or other if that is not one of ours that can be
// opened again. The header comes from the browser, so it must not lead to another site.
func (a *app) back(r *http.Request, other string) string {
	from, err := url.Parse(r.Referer())
	if err != nil || from.Scheme+"://"+from.Host != address(r) || strings.HasPrefix(from.Path, "//") || strings.Contains(from.Path, `\`) {
		return other
	}
	// The answer to a form has the address of the form, which cannot be opened.
	if _, pattern := a.mux.Handler(&http.Request{Method: http.MethodGet, Host: r.Host, URL: &url.URL{Path: from.Path}}); !strings.HasPrefix(pattern, "GET ") {
		return other
	}
	return (&url.URL{Path: from.Path, RawQuery: from.RawQuery}).String()
}
