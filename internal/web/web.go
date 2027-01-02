// Package web is the app that people open in the browser. Each page runs as the signed-in
// person, so row-level security limits what it can read and change.
package web

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/imports"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/jobs"
)

//go:embed templates/*.html static/*
var files embed.FS

// Nothing from another host, no inline script or style, and no other site may frame a page.
// The only service worker is static/worker.js. It shows messages and cannot keep a page, because it
// has neither a "fetch" handler nor a cache. A test checks that.
const policy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"connect-src 'self'; font-src 'self'; manifest-src 'self'; worker-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

// Forms are small. Uploads of health data have their own addresses.
const maxForm = 64 << 10

type app struct {
	pool      *pgxpool.Pool
	ingester  *ingest.Ingester
	engine    jobs.Engine
	cfg       config.Config
	pages     map[string]*template.Template
	assets    map[string]string // file name to address with its hash
	scripts   map[string]string // the commands shown to connect something
	mux       *http.ServeMux
	guesses   throttle
	downloads downloads
	pictures  pictures
	uploads   uploads
	inbox     *imports.Inbox // nil if the server takes no files
	zones     zoneList
	hashing   chan struct{} // limits how many passwords are checked at once
	unlikely  string        // the hash compared for names that do not exist
	sso       *sso          // nil without an identity provider
}

// visitor is the signed-in person.
type visitor struct {
	TenantID, Name, TimeZone string
	Admin                    bool
	Nickname                 string // empty for none. Never for finding out who somebody is
	Theme                    string // auto, light or dark

	bar     []string // names of the pages in the bar, empty for the usual ones
	show    region
	session []byte
}

// Routes adds the pages. They leave every other address to the adapters.
func Routes(mux *http.ServeMux, pool *pgxpool.Pool, cfg config.Config, in *ingest.Ingester, engine jobs.Engine) error {
	a := &app{pool: pool, ingester: in, engine: engine, cfg: cfg, mux: mux, hashing: make(chan struct{}, 2), guesses: throttle{names: map[string]attempts{}},
		downloads: downloads{people: map[string]bool{}}}
	var err error
	if a.unlikely, err = hashPassword("nobody"); err != nil {
		return err
	}
	if a.sso, err = newSSO(cfg.SSO); err != nil {
		return err
	}
	if cfg.ImportDir != "" {
		if a.inbox, err = imports.NewInbox(cfg.ImportDir, in); err != nil {
			return err
		}
	}
	if err := a.load(); err != nil {
		return err
	}
	if a.scripts, err = loadCommands(); err != nil {
		return err
	}
	static, err := fs.Sub(files, "static")
	if err != nil {
		return err
	}
	server := http.StripPrefix("/static/", http.FileServerFS(static))
	mux.HandleFunc("GET /static/{file}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		server.ServeHTTP(w, r)
	})
	if err := a.homeRoutes(); err != nil {
		return err
	}
	a.signInRoutes()
	a.healthRoutes()
	a.deviceRoutes()
	a.historyRoutes()
	a.oldRoutes()
	a.reminderRoutes()
	a.compareRoutes()
	a.settingRoutes()
	a.noteRoutes()
	a.goalRoutes()
	a.page("GET "+aboutPath, a.aboutPage)
	if err := a.alertRoutes(); err != nil {
		return err
	}
	a.peopleRoutes()
	return a.shareRoutes()
}

func (a *app) load() error {
	a.assets = map[string]string{}
	names, err := fs.Glob(files, "static/*")
	if err != nil {
		return err
	}
	for _, name := range names {
		b, err := files.ReadFile(name)
		if err != nil {
			return err
		}
		h := sha256.Sum256(b)
		a.assets[strings.TrimPrefix(name, "static/")] = "/" + name + "?v=" + hex.EncodeToString(h[:6])
	}
	funcs := template.FuncMap{
		"asset": func(name string) (string, error) {
			if a.assets[name] == "" {
				return "", errors.New("no asset " + name)
			}
			return a.assets[name], nil
		},
	}
	// Files that start with an underscore are parts for all pages.
	shared, err := template.New("").Funcs(funcs).ParseFS(files, "templates/_*.html")
	if err != nil {
		return err
	}
	names, err = fs.Glob(files, "templates/*.html")
	if err != nil {
		return err
	}
	a.pages = map[string]*template.Template{}
	for _, name := range names {
		short := strings.TrimSuffix(strings.TrimPrefix(name, "templates/"), ".html")
		if strings.HasPrefix(short, "_") {
			continue
		}
		t, err := shared.Clone()
		if err != nil {
			return err
		}
		if a.pages[short], err = t.ParseFS(files, name); err != nil {
			return err
		}
	}
	return nil
}

// view is what every template gets. Data belongs to the page.
type view struct {
	Title, Page   string
	Visitor       *visitor
	Notice, Error string
	Keep          string // the period, for the links to the other chart pages
	Data          any
}

// render writes a page. The template file has the name of view.Page and defines "content".
func (a *app) render(w http.ResponseWriter, status int, v view) error {
	t := a.pages[v.Page]
	if t == nil {
		return errors.New("no template " + v.Page)
	}
	// A failure halfway must not look like a complete page.
	var b strings.Builder
	if err := t.ExecuteTemplate(&b, "layout", v); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(b.String()))
	return nil
}

// open adds an address that needs no session.
func (a *app) open(pattern string, fn func(http.ResponseWriter, *http.Request) error) {
	a.openUpTo(maxForm, pattern, fn)
}

// openUpTo is open for requests of another size.
func (a *app) openUpTo(limit int64, pattern string, fn func(http.ResponseWriter, *http.Request) error) {
	foreign := http.NewCrossOriginProtection()
	a.mux.Handle(pattern, foreign.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", policy)
		h.Set("X-Content-Type-Options", "nosniff")
		// Not "no-referrer": browsers then send "Origin: null" with our own forms. Over plain
		// HTTP that is all the check for foreign sites has, and it would refuse them.
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		if err := fn(w, r); err != nil {
			a.failed(w, r, err)
		}
	})))
}

// page adds an address for signed-in people. Everybody else is sent to the sign-in.
func (a *app) page(pattern string, fn func(http.ResponseWriter, *http.Request, visitor) error) {
	a.pageUpTo(maxForm, pattern, fn)
}

// pageUpTo is page for requests of another size.
func (a *app) pageUpTo(limit int64, pattern string, fn func(http.ResponseWriter, *http.Request, visitor) error) {
	a.openUpTo(limit, pattern, func(w http.ResponseWriter, r *http.Request) error {
		v, ok, err := a.visitor(r)
		if err != nil {
			return err
		}
		if !ok {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return nil
		}
		return fn(w, r, v)
	})
}

// in runs fn in a transaction that sees only the data of the visitor.
func (a *app) in(ctx context.Context, v visitor, fn func(pgx.Tx) error) error {
	return db.InTenant(ctx, a.pool, v.TenantID, fn)
}

func (a *app) failed(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		return // the browser has gone
	}
	status, text := http.StatusInternalServerError, "Something went wrong. The log of vitalsink says more."
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok && pg.Code == "42501" {
		status, text = http.StatusForbidden, "Only an administrator can do this."
	}
	slog.Warn("page failed", "page", r.Pattern, "error", db.Safe(err))
	if a.render(w, status, view{Title: "Error", Page: "error", Error: text}) != nil {
		http.Error(w, text, status)
	}
}

// problem returns the text for the person if err is about what they entered. Errors of the
// database or network are not: they go to failed.
func problem(err error) (string, bool) {
	_, pg := errors.AsType[*pgconn.PgError](err)
	_, connect := errors.AsType[*pgconn.ConnectError](err)
	_, network := errors.AsType[net.Error](err)
	if err == nil || pg || connect || network || errors.Is(err, pgx.ErrNoRows) || errors.Is(err, context.Canceled) {
		return "", false
	}
	s := err.Error()
	return strings.ToUpper(s[:1]) + s[1:] + ".", true
}

// secure reports whether the browser used HTTPS. The proxy in front of us says so. A client
// that lies about it only changes its own cookie.
func secure(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// address is where the browser reached us, for links that a phone or provider needs.
func address(r *http.Request) string {
	host := r.Host
	if h := r.Header.Get("X-Forwarded-Host"); h != "" {
		host = h
	}
	if secure(r) {
		return "https://" + host
	}
	return "http://" + host
}

// location is the time zone of the visitor.
func (v visitor) location() *time.Location {
	l, err := time.LoadLocation(v.TimeZone)
	if err != nil {
		return time.UTC
	}
	return l
}

// links are all pages of the menu. The chart pages keep the period.
func (v visitor) links(keep string) []Link {
	l := []Link{{"today", "/", "Today"}, {"heart", "/heart", "Heart"}, {"sleep", "/sleep", "Sleep"},
		{"activity", "/activity", "Activity"}, {"body", "/body", "Body"}, {"week", weekPath, "Your week"}, {"ever", everPath, "All time"}, {"map", mapPath, "Map"}, {"goals", goalsPath, "Goals"}, {"notes", notesPath, "Notes"},
		{"compare", comparePath, "Compare"}, {"devices", "/devices", "Devices"},
		{"settings", "/settings", "Settings"}}
	if v.Admin {
		l = append(l, Link{"people", "/people", "People"})
	}
	for i := range l {
		if keep != "" && slices.Contains([]string{"heart", "sleep", "activity", "body", "compare"}, l[i].Page) {
			l[i].Address += "?" + keep
		}
	}
	return l
}

// Link is one entry of the menu.
type Link struct{ Page, Address, Text string }
