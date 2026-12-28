package web

import (
	"embed"
	"html/template"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/adapters/garmin"
)

// The commands that the pages show. They are files, so that the tests can run them.
//
//go:embed commands/*
var commandFiles embed.FS

// exampleAddress stands in commands/ for the address of this server.
const exampleAddress = "https://vitalsink.example"

// Nothing else may get into a command that somebody runs: the name comes from a header.
var plainAddress = regexp.MustCompile(`^https?://([A-Za-z0-9.-]+|\[[0-9A-Fa-f:]+\])(:[0-9]+)?$`)

// target is a thing and the way it is connected.
type target struct {
	Thing thing
	Way   way
}

// Path is the address below /devices/connect/.
func (c target) Path() string {
	if len(c.Thing.Ways) < 2 || c.Way.Slug == "" {
		return c.Thing.Slug
	}
	return c.Thing.Slug + "/" + c.Way.Slug
}

// findWay reports whether path names a thing with a way to connect it. The way may be left
// out if there is only one.
func findWay(path string) (target, bool) {
	name, slug, _ := strings.Cut(path, "/")
	i := slices.IndexFunc(things, func(t thing) bool { return t.Slug == name })
	if i < 0 {
		return target{}, false
	}
	c := target{Thing: things[i]}
	if slug == "" && len(c.Thing.Ways) == 1 {
		c.Way = c.Thing.Ways[0]
		return c, true
	}
	for _, w := range c.Thing.Ways {
		if w.Slug == slug {
			c.Way = w
			return c, true
		}
	}
	return c, false
}

// usualWay is for a form that names only the adapter.
func usualWay(adapter string) (target, bool) {
	for _, t := range things {
		for _, w := range t.Ways {
			if w.Client.Adapter == adapter && !w.Client.Guest {
				return target{t, w}, true
			}
		}
	}
	return target{}, false
}

type shownStep struct {
	Title    string
	Text     []template.HTML
	Choices  []alternative
	Commands []shownCommand
}

type shownCommand struct {
	Before template.HTML
	Where  string // the program to paste it into
	Text   string
}

func (a *app) commands(list []command, address string) []shownCommand {
	var shown []shownCommand
	for _, c := range list {
		text := a.scripts[c.File]
		if plainAddress.MatchString(address) {
			text = strings.ReplaceAll(text, exampleAddress, address)
		}
		where := "Terminal"
		if strings.HasSuffix(c.File, ".ps1") {
			where = "PowerShell"
		}
		shown = append(shown, shownCommand{c.Before, where, text})
	}
	return shown
}

func (a *app) steps(list []step, address string) []shownStep {
	var shown []shownStep
	for _, s := range list {
		shown = append(shown, shownStep{s.Title, s.Text, s.Choices, a.commands(s.Commands, address)})
	}
	return shown
}

// loadCommands also makes sure that every command named in clients.go exists.
func loadCommands() (map[string]string, error) {
	scripts := map[string]string{}
	read := func(list []command) error {
		for _, c := range list {
			b, err := commandFiles.ReadFile("commands/" + c.File)
			if err != nil {
				return err
			}
			scripts[c.File] = strings.TrimSpace(string(b))
		}
		return nil
	}
	for _, t := range things {
		for _, w := range t.Ways {
			lists := [][]command{w.Pair}
			for _, s := range slices.Concat(w.Source, w.Client.Install, w.Client.After, w.After) {
				lists = append(lists, s.Commands)
			}
			for _, l := range lists {
				if err := read(l); err != nil {
					return nil, err
				}
			}
		}
	}
	return scripts, nil
}

// choosePage asks what the person owns.
func (a *app) choosePage(w http.ResponseWriter, v visitor, status int, problem string) error {
	type group struct {
		Title  string
		Things []thing
	}
	var groups []group
	for _, t := range things {
		if len(groups) == 0 || groups[len(groups)-1].Title != t.Group {
			groups = append(groups, group{Title: t.Group})
		}
		g := &groups[len(groups)-1]
		g.Things = append(g.Things, t)
	}
	return a.render(w, status, view{Title: "Connect something", Page: "connect", Visitor: &v, Error: problem,
		Data: struct {
			Groups []group
			Thing  *thing
		}{Groups: groups}})
}

// connect shows the steps, or asks for the system first.
func (a *app) connect(w http.ResponseWriter, r *http.Request, v visitor) error {
	path := r.PathValue("thing")
	if s := r.PathValue("way"); s != "" {
		path += "/" + s
	}
	c, ok := findWay(path)
	switch {
	case ok:
		return a.guidePage(w, r, v, http.StatusOK, c, guideForm{})
	case c.Thing.Slug != "" && r.PathValue("way") == "":
		return a.render(w, http.StatusOK, view{Title: "Connect: " + c.Thing.Title, Page: "connect", Visitor: &v,
			Data: struct {
				Groups any
				Thing  *thing
			}{Thing: &c.Thing}})
	default:
		return a.choosePage(w, v, http.StatusNotFound, "There are no steps at this address. Choose what you have.")
	}
}

// guideForm is what the person entered before a mistake.
type guideForm struct{ Label, KeyEnds, Problem string }

type guidePage struct {
	target
	guideForm
	Client               *client
	Address              string
	Off                  bool
	Adapters             string // the setting that turns this way on
	NeedsHTTPS           bool
	OpenHTTP             bool // a script would send over an open network without encryption
	KeyForm              bool
	Garmin               *garminState
	Same                 []device // already connected with the same app
	Needs, Missing, Help []template.HTML
	Before, After        []shownStep
	Old                  *oldSource // nil if its history needs no file
}

func (a *app) guidePage(w http.ResponseWriter, r *http.Request, v visitor, status int, c target, form guideForm) error {
	cl := c.Way.Client
	p := guidePage{target: c, guideForm: form, Client: cl, Address: address(r), KeyForm: cl.Adapter == garmin.Name, Old: oldSourceFor(c.Thing.Slug),
		Needs: slices.Concat(cl.Needs, c.Way.Needs), Missing: slices.Concat(cl.Missing, c.Way.Missing), Help: slices.Concat(cl.Help, c.Way.Help),
		Before: a.steps(slices.Concat(c.Way.Source, cl.Install), address(r)),
		After:  a.steps(slices.Concat(cl.After, c.Way.After), address(r))}
	if p.Label == "" && form.Problem == "" {
		p.Label = c.Way.Label
	}
	p.Off = !slices.Contains(a.cfg.Adapters, cl.Adapter)
	p.Adapters = strings.Join(append(slices.Clone(a.cfg.Adapters), cl.Adapter), ",")
	if p.KeyForm {
		p.Off = a.cfg.GarminSecret == ""
	}
	p.NeedsHTTPS = cl.Phone && !secure(r)
	p.OpenHTTP = !cl.Phone && !p.KeyForm && !secure(r)
	err := a.in(r.Context(), v, func(tx pgx.Tx) error {
		all, err := devices(r.Context(), tx, v, time.Now())
		if err != nil {
			return err
		}
		for _, d := range all {
			if cl.Phone && !p.Off && d.Adapter == cl.Adapter && d.State == "" {
				p.Same = append(p.Same, d)
			}
		}
		if p.KeyForm {
			p.Garmin, err = a.garmin(r.Context(), tx, v, time.Now())
		}
		return err
	})
	if err != nil {
		return err
	}
	return a.render(w, status, view{Title: "Connect: " + c.Thing.Title, Page: "guide", Visitor: &v, Error: form.Problem, Data: p})
}

// arrival is how far a new device has come.
type arrival struct {
	Step   string // none, unpaired, waiting, unreadable, quiet or arrived
	Device device
	Client *client
}

// check shows whether a device has sent something: the one in the address, or the newest that
// was paired after "since".
func (a *app) check(w http.ResponseWriter, r *http.Request, v visitor) error {
	id := r.PathValue("device")
	since, err := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	afterCode := err == nil && id == ""
	p := arrival{Step: "none"}
	if afterCode {
		p.Step = "unpaired"
	}
	err = a.in(r.Context(), v, func(tx pgx.Tx) error {
		all, err := devices(r.Context(), tx, v, time.Now())
		if err != nil {
			return err
		}
		i := slices.IndexFunc(all, func(d device) bool {
			return d.State == "" && (id == "" || d.ID == id) && (!afterCode || d.created.Unix() >= since)
		})
		if i < 0 {
			return nil
		}
		p.Device, p.Client = all[i], clientOf(all[i].Adapter)
		switch {
		case p.Device.LastData == "":
			p.Step = "waiting"
		case p.Device.Unreadable:
			p.Step = "unreadable"
		case p.Device.Warning != "":
			p.Step = "quiet"
		default:
			p.Step = "arrived"
		}
		return nil
	})
	if err != nil {
		return err
	}
	if id != "" && p.Step == "none" {
		return a.devicesPage(w, r, v, http.StatusNotFound, "This device does not exist or is blocked.")
	}
	return a.render(w, http.StatusOK, view{Title: "Does it arrive?", Page: "check", Visitor: &v,
		Data: struct {
			State   arrival
			Address string
		}{p, r.URL.RequestURI()}})
}
