package web

import "net/http"

// healthRoutes adds today, heart, sleep, activity and body.
func (a *app) healthRoutes() {
	a.page("GET /{$}", func(w http.ResponseWriter, _ *http.Request, v visitor) error {
		return a.render(w, http.StatusOK, view{Title: "Today", Page: "today", Visitor: &v})
	})
}
