package web

import (
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
)

// The bar at the top, on phones at the bottom, has the pages that a person wants there. All
// others are in the menu behind the name, so that no page is ever out of reach.

// barSize is how many have room on a phone. The table has the same limit.
const barSize = 5

var usualBar = []string{"today", "heart", "sleep", "activity", "body"}

// Bar returns the pages in the bar, for the template.
func (v visitor) Bar(keep string) []Link {
	all := v.links(keep)
	pick := func(names []string) (out []Link) {
		for _, name := range names {
			// Not there: a page of an earlier version, or of administrators.
			if i := slices.IndexFunc(all, func(l Link) bool { return l.Page == name }); i >= 0 {
				out = append(out, all[i])
			}
		}
		return out
	}
	if own := pick(v.bar); len(own) > 0 {
		return own
	}
	return pick(usualBar)
}

// More returns the pages in the menu: those that are not in the bar.
func (v visitor) More(keep string) []Link {
	bar := v.Bar("")
	return slices.DeleteFunc(v.links(keep), func(l Link) bool {
		return slices.ContainsFunc(bar, func(b Link) bool { return b.Page == l.Page })
	})
}

type barPlace struct {
	Number int
	Pages  []option
}

// Places are the fields of the form. The empty option leaves a place out.
func (v visitor) Places() []barPlace {
	bar, places := v.Bar(""), make([]barPlace, barSize)
	for i := range places {
		p := barPlace{Number: i + 1, Pages: []option{{Text: "Nothing", On: i >= len(bar)}}}
		for _, l := range v.links("") {
			p.Pages = append(p.Pages, option{Value: l.Page, Text: l.Text, On: i < len(bar) && bar[i].Page == l.Page})
		}
		places[i] = p
	}
	return places
}

func (a *app) changeBar(w http.ResponseWriter, r *http.Request, v visitor) error {
	bar := []string{}
	if r.PostFormValue("usual") == "" {
		for _, name := range r.PostForm["page"] {
			if name == "" || slices.Contains(bar, name) {
				continue // chosen twice counts once
			}
			if !slices.ContainsFunc(v.links(""), func(l Link) bool { return l.Page == name }) {
				return a.settingsPage(w, r, v, http.StatusUnprocessableEntity, "Choose pages from the list.")
			}
			bar = append(bar, name)
		}
		if len(bar) == 0 || len(bar) > barSize {
			return a.settingsPage(w, r, v, http.StatusUnprocessableEntity, "Choose one to five pages.")
		}
	}
	if slices.Equal(bar, usualBar) {
		bar = []string{}
	}
	err := a.in(r.Context(), v, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `INSERT INTO region_setting (tenant_id, bar) VALUES ($1, $2)
			ON CONFLICT (tenant_id) DO UPDATE SET bar = excluded.bar`, v.TenantID, bar)
		return err
	})
	if err != nil {
		return err
	}
	http.Redirect(w, r, "/settings?done=bar#bar", http.StatusSeeOther)
	return nil
}
