package web

import "net/http"

// version is the release that this code belongs to. release-please changes it, because an image is
// built without the git history and Go cannot tell. Between two releases it is the last one.
const version = "0.19.0" // x-release-please-version

const aboutPath = "/about"

type aboutData struct{ Version, Repo string }

func (a *app) aboutPage(w http.ResponseWriter, _ *http.Request, v visitor) error {
	return a.render(w, http.StatusOK, view{Title: "About", Page: "about", Visitor: &v,
		Data: aboutData{Version: version, Repo: "https://github.com/Heliopsy/vitalsink"}})
}
