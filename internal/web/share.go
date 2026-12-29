package web

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/picture"
)

const (
	sharePath   = "/share"
	picturePath = "/share/picture"
)

// Each picture keeps one processor busy for a part of a second.
const (
	maxPictures         = 2
	maxPicturesOfPerson = 4 // that run or wait
)

// pictures limits how many are made at once.
type pictures struct {
	slots chan struct{}
	icons map[string]picture.Icon

	mu     sync.Mutex
	people map[string]int
}

// offer is a link that shares something.
type offer struct{ Address, Label string }

// shareable is something that can be shared, before the person has ticked anything.
type shareable struct {
	picture.Card
	When  string            // the date that belongs to it
	Times []picture.Mark    // labels of the chart that name dates or times
	Route [][]picture.Point // hides the one of the card, which is set only when ticked
}

func (a *app) shareRoutes() error {
	a.pictures.slots, a.pictures.people = make(chan struct{}, maxPictures), map[string]int{}
	a.pictures.icons = map[string]picture.Icon{}
	for _, name := range []string{"heart", "sleep", "activity", "body", "wave", "drop", "run", "bike", "weights"} {
		var b strings.Builder
		if err := a.pages["share"].ExecuteTemplate(&b, "icon", name); err != nil {
			return err
		}
		icon, err := picture.ParseIcon(b.String())
		if err != nil {
			return err
		}
		a.pictures.icons[name] = icon
	}
	a.page("GET "+sharePath, a.sharePage)
	a.page("GET "+picturePath, a.sendPicture)
	return nil
}

var errTooMany = errors.New("too many pictures")

// start waits until a picture may be made, and returns what to call after it.
func (p *pictures) start(ctx context.Context, tenant string) (end func(), err error) {
	p.mu.Lock()
	if p.people[tenant] >= maxPicturesOfPerson {
		p.mu.Unlock()
		return nil, errTooMany
	}
	p.people[tenant]++
	p.mu.Unlock()
	leave := func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.people[tenant]--; p.people[tenant] == 0 {
			delete(p.people, tenant)
		}
	}
	select {
	case p.slots <- struct{}{}:
		return func() { <-p.slots; leave() }, nil
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
}

// The addresses

// shareWhat are the values of an address that say what is shared. The rest are the options.
var shareWhat = []string{"of", "what", "id", "day", "days", "from", "to", "by"}

func shareAddress(of, what string, form url.Values) string {
	q := url.Values{"of": {of}}
	if what != "" {
		q.Set("what", what)
	}
	for _, name := range shareWhat[2:] {
		if v := form.Get(name); v != "" {
			q.Set(name, v)
		}
	}
	return sharePath + "?" + q.Encode()
}

// slug turns the title of a card into a part of an address and of a file name.
func slug(title string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), "-")
}

// offerShare adds the links to everything on a page that can be shared.
func offerShare(page string, form url.Values, data any) {
	link := func(title string) *offer { return &offer{shareAddress(page, slug(title), form), "Share " + title} }
	charts := func(list ...*chart) {
		for _, c := range list {
			if c != nil {
				c.Share = link(c.Title)
			}
		}
	}
	switch d := data.(type) {
	case todayView:
		if d.Sleep != nil {
			d.Sleep.Share = link(d.Sleep.Name)
		}
		for i := range d.Cards {
			d.Cards[i].Share = link(d.Cards[i].Name)
		}
	case *details:
		charts(d.Main)
		charts(d.Charts...)
		for i := range d.Cards {
			d.Cards[i].Share = link(d.Cards[i].Name)
		}
		if d.Night != nil {
			d.Night.Share = &offer{shareAddress(page, "night", form), "Share this night"}
		}
	case *workoutView:
		charts(d.Main)
		charts(d.Charts...)
		d.Share = &offer{shareAddress(page, "", form), "Share this workout"}
	}
}

// What is shared

var shareLoaders = map[string]func(query, url.Values) (any, error){
	"today": todayPage, "heart": heartPage, "sleep": sleepPage, "activity": activityPage, "body": bodyPage,
}

// findShared returns nil if there is nothing at this address, or nothing of this person.
func (a *app) findShared(q query, form url.Values) (*shareable, error) {
	of, what := form.Get("of"), form.Get("what")
	if f := flexes[of]; f != nil {
		if of == "week" {
			q = q.on(form.Get("day")) // the day after the week, for an earlier one
		}
		return f(a, q)
	}
	if of == "workout" {
		return a.findWorkout(q, form.Get("id"), what)
	}
	load := shareLoaders[of]
	if load == nil {
		return nil, nil
	}
	data, err := load(q, form)
	if err != nil {
		return nil, err
	}
	switch d := data.(type) {
	case todayView:
		if d.Sleep != nil && slug(d.Sleep.Name) == what {
			if n := d.Sleep.Night; n != nil && len(n.Lanes) > 0 {
				return a.shareNight(n, d.Sleep.Value), nil
			}
			return a.shareCard(*d.Sleep, todayDays), nil
		}
		return a.pickCard(d.Cards, what, todayDays), nil
	case *details:
		if d.Night != nil && what == "night" {
			return a.shareNight(d.Night, d.Night.Asleep), nil
		}
		for _, c := range append(slices.Clone(d.Charts), d.Main) {
			if c == nil || slug(c.Title) != what {
				continue
			}
			s := a.shareChart(c)
			if strings.HasSuffix(s.Text, "on average") {
				s.Text += " over " + dayCount(d.Period.Days)
			}
			// The table of the last hours says exactly which ones they are.
			if of != "heart" || c != d.Main {
				s.When = q.show.between(d.Period.From, d.Period.To)
			}
			return s, nil
		}
		return a.pickCard(d.Cards, what, d.Period.Days), nil
	}
	return nil, nil
}

// between writes a period from two dates as they are in an address.
func (r region) between(from, to string) string {
	a, errA := time.Parse(time.DateOnly, from)
	b, errB := time.Parse(time.DateOnly, to)
	switch {
	case errA != nil || errB != nil:
		return ""
	case a.Year() == b.Year():
		return r.longDay(a) + " to " + r.longDate(b)
	}
	return r.longDate(a) + " to " + r.longDate(b)
}

func (a *app) findWorkout(q query, number, what string) (*shareable, error) {
	id, err := strconv.ParseInt(number, 10, 64)
	if err != nil {
		return nil, nil //nolint:nilerr // no number, no workout
	}
	w, ok, err := q.workout(id)
	if err != nil || !ok {
		return nil, err
	}
	if what == "" {
		return a.shareWorkout(q, w)
	}
	v := w.view(q.show)
	for _, c := range append(slices.Clone(v.Charts), v.Main) {
		if c != nil && slug(c.Title) == what {
			s := a.shareChart(c)
			// Its scale counts minutes from the start, so it tells no time of the day.
			s.When, s.Times, s.Chart.Labels = q.show.longDate(w.From), nil, marks(c.Labels)
			s.Chart.Caption, s.Title = c.Title, v.Name
			return s, nil
		}
	}
	return nil, nil
}

func (a *app) pickCard(list []card, what string, days int) *shareable {
	for _, c := range list {
		if slug(c.Name) == what {
			return a.shareCard(c, days)
		}
	}
	return nil
}

// shareCard keeps the figure and the small chart. Whether it is above or below the usual is
// nobody else's business.
func (a *app) shareCard(c card, days int) *shareable {
	s := &shareable{When: c.Date, Card: picture.Card{Icon: a.pictures.icons[c.Icon], Area: c.Hue, Title: c.Name, Value: c.Value, Unit: c.Unit}}
	if c.When == soFar {
		s.Text = "so far today"
	}
	if c.Spark == nil {
		return s
	}
	s.Chart = pictureChart(c.Spark)
	s.Chart.Labels, s.Chart.Grid, s.Chart.Legend = nil, nil, nil
	// The figure is the last value, so that one stands out, as on the page.
	if c.Spark.Kind == "bars" {
		for i := range s.Chart.Bars {
			s.Chart.Bars[i].Class = "pale"
		}
		if n := len(s.Chart.Bars); n > 0 {
			s.Chart.Bars[n-1].Class = "s1"
		}
	}
	if n := len(s.Chart.Dots); c.Spark.Kind == "line" && n > 0 {
		s.Chart.Dots = s.Chart.Dots[n-1:]
	}
	s.Chart.Caption = dayCount(days)
	return s
}

func (a *app) shareNight(n *nightView, asleep string) *shareable {
	s := &shareable{When: n.Date + ", " + n.From + " to " + n.To,
		Card: picture.Card{Icon: a.pictures.icons["sleep"], Area: "sleep", Title: "Sleep", Value: asleep, Text: "asleep"}}
	for _, l := range n.Lanes {
		o := picture.Lane{Class: l.Class, Name: l.Name, Time: l.Time}
		for _, p := range l.Parts {
			o.Parts = append(o.Parts, picture.Span{From: part(p.X), Width: part(p.Width)})
		}
		s.Lanes = append(s.Lanes, o)
	}
	return s
}

func (a *app) shareChart(c *chart) *shareable {
	s := &shareable{Card: picture.Card{Icon: a.pictures.icons[c.Hue], Area: c.Hue, Title: c.Title, Chart: pictureChart(c)}}
	if h := c.Headline; h != nil {
		s.Value, s.Unit = h.Value, h.Unit
		// What follows compares with the time before, which the picture does not show.
		s.Text, _, _ = strings.Cut(h.Text, ",")
	}
	if n := len(c.Rows); n > 0 { // the newest is first
		s.When = c.Rows[n-1].Label + " to " + c.Rows[0].Label
	}
	// Weekdays are no dates. Everything else could be one.
	names := region{}.weekdays()
	if slices.ContainsFunc(c.Labels, func(l axisLabel) bool { return !slices.Contains(names, l.Text) }) {
		s.Times, s.Chart.Labels = s.Chart.Labels, nil
	}
	return s
}

func (a *app) shareWorkout(q query, w workout) (*shareable, error) {
	v := w.view(q.show)
	s := &shareable{When: q.show.longDate(w.From) + ", " + q.show.time(w.From),
		Card: picture.Card{Icon: a.pictures.icons[v.Icon], Area: "activity", Title: v.Name}}
	main := slices.IndexFunc(v.Figures, func(f headline) bool { return f.Text == "Distance" })
	if main < 0 {
		main = 0
	}
	s.Value, s.Unit = v.Figures[main].Value, v.Figures[main].Unit
	for _, name := range []string{"Time", "Average pace", "Average speed", "Average pulse", "Climbed", "Energy", "Highest pulse"} {
		for i, f := range v.Figures {
			if f.Text == name && i != main {
				s.Facts = append(s.Facts, picture.Fact{Name: f.Text, Value: f.Value, Unit: f.Unit})
			}
		}
	}
	if v.Main != nil {
		s.Chart = pictureChart(v.Main)
		s.Chart.Caption, s.Chart.Values = v.Main.Title, nil
	}
	places, err := q.places(w.ID)
	s.Route = hideEnds(places)
	return s, err
}

// Charts, from the drawing on the page

// part reads "12.5%" as 0.125.
func part(s string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
	if err != nil {
		return 0
	}
	return v / 100
}

func pixels(s string) float64 { return 100 * part(s) }

func align(anchor string) float64 { return map[string]float64{"middle": .5, "end": 1}[anchor] }

func marks(labels []axisLabel) (out []picture.Mark) {
	for _, l := range labels {
		out = append(out, picture.Mark{X: part(l.X), Align: align(l.Anchor), Text: l.Text})
	}
	return out
}

func pictureChart(c *chart) *picture.Chart {
	p := &picture.Chart{Kind: c.Kind, Height: c.Height, Labels: marks(c.Labels)}
	for _, g := range c.Grid {
		p.Grid = append(p.Grid, picture.Mark{Y: pixels(g.Y), Text: g.Text})
	}
	for _, b := range c.Bars {
		p.Bars = append(p.Bars, picture.Bar{X: part(b.X), Width: part(b.Width), Y: pixels(b.Y), Height: pixels(b.Height), Class: b.Class})
	}
	for _, l := range c.Bands {
		p.Bands = append(p.Bands, picture.Path{Class: l.Class, D: l.D})
	}
	for _, l := range c.Lines {
		p.Lines = append(p.Lines, picture.Path{Class: l.Class, D: l.D})
	}
	for _, d := range c.Dots {
		p.Dots = append(p.Dots, picture.Mark{X: part(d.X), Y: pixels(d.Y), Class: d.Class})
	}
	for _, m := range c.Marks {
		if m.Class == "direct" {
			p.Values = append(p.Values, picture.Mark{X: part(m.X), Y: pixels(m.Y), Align: align(m.Anchor), Text: m.Text})
		}
	}
	for _, l := range c.Legend {
		p.Legend = append(p.Legend, picture.Key{Class: l.Class, Text: l.Text})
	}
	if t := c.Target; t != nil {
		p.Target = &picture.Mark{Y: pixels(t.Y)}
		p.Legend = append(p.Legend, picture.Key{Class: "dash", Text: t.Text})
	}
	return p
}

// The choices

type shareChoices struct{ Name, Date, Route, Dark, Tall bool }

// shareTicks are the options that differ from the default, as in the address.
var shareTicks = map[string]string{"name": "1", "date": "1", "route": "1", "look": "dark", "shape": "tall"}

func choices(form url.Values) shareChoices {
	on := func(name string) bool { return form.Get(name) == shareTicks[name] }
	return shareChoices{on("name"), on("date"), on("route"), on("look"), on("shape")}
}

// card is what the picture shows. Nothing that was not ticked gets into it.
func (s *shareable) card(c shareChoices, nickname string) picture.Card {
	out := s.Card
	if c.Name {
		out.Name, _ = picture.Writable(nickname) // empty if it cannot be written
	}
	if c.Date {
		out.Date = s.When
		if out.Chart != nil && s.Times != nil {
			chart := *out.Chart
			chart.Labels = s.Times
			out.Chart = &chart
		}
	}
	if c.Route && len(s.Route) > 0 {
		out.Route, out.Chart = s.Route, nil
	}
	return out
}

type hiddenField struct{ Name, Value string }

type shareView struct {
	Offers []flexOffer // to choose from, if nothing is chosen yet

	What               []hiddenField
	Picture, Alt, File string
	Width, Height      int
	Chosen             shareChoices
	HasDate, HasRoute  bool
	Nickname           string // as the picture writes it
	Unwritable         bool
	Shortened          bool // without its emoji
}

func (a *app) sharePage(w http.ResponseWriter, r *http.Request, v visitor) error {
	form := r.URL.Query()
	if form.Get("of") == "" {
		var d shareView
		err := a.in(r.Context(), v, func(tx pgx.Tx) (err error) {
			d.Offers, err = a.flexOffers(newQuery(r.Context(), tx, v))
			return err
		})
		if err != nil {
			return err
		}
		return a.render(w, http.StatusOK, view{Title: "Share", Page: "share", Visitor: &v, Data: d})
	}
	s, err := a.shared(r.Context(), v, form)
	if err != nil {
		return err
	}
	if s == nil {
		return a.nothingToShare(w, v)
	}
	c := choices(form)
	name, writable := picture.Writable(v.Nickname)
	c.Name = c.Name && writable
	d := shareView{Chosen: c, HasDate: s.When != "", HasRoute: len(s.Route) > 0, File: slug(s.Title) + ".png",
		Nickname: name, Unwritable: v.Nickname != "" && !writable, Shortened: writable && name != v.Nickname}
	d.Width, d.Height = picture.Options{Tall: c.Tall}.Size()
	address := url.Values{}
	for _, n := range shareWhat {
		if x := form.Get(n); x != "" {
			d.What = append(d.What, hiddenField{n, x})
			address.Set(n, x)
		}
	}
	for n, value := range shareTicks {
		if form.Get(n) == value {
			address.Set(n, value)
		}
	}
	d.Picture, d.Alt = picturePath+"?"+address.Encode(), describe(s.card(c, v.Nickname))
	return a.render(w, http.StatusOK, view{Title: "Share " + s.Title, Page: "share", Visitor: &v, Data: d})
}

// describe says what is in the picture, for people who cannot see it.
func describe(c picture.Card) string {
	parts := []string{"Picture: " + c.Title}
	add := func(s ...string) {
		if t := strings.Join(strings.Fields(strings.Join(s, " ")), " "); t != "" {
			parts = append(parts, t)
		}
	}
	add(c.Value, c.Unit, c.Text)
	for _, r := range c.Rows {
		add(r.Name, r.Value)
	}
	for _, f := range c.Facts {
		add(f.Name, f.Value, f.Unit)
	}
	for _, l := range c.Lanes {
		add(l.Name, l.Time)
	}
	if len(c.Route) > 0 {
		add("the shape of the route")
	} else if c.Chart != nil {
		add("with a chart")
	}
	add(c.Date)
	add(c.Name)
	return strings.Join(parts, ", ")
}

func (a *app) nothingToShare(w http.ResponseWriter, v visitor) error {
	return a.render(w, http.StatusNotFound, view{Title: "Not found", Page: "error", Visitor: &v, Error: "There is nothing to share here."})
}

func (a *app) shared(ctx context.Context, v visitor, form url.Values) (s *shareable, err error) {
	err = a.in(ctx, v, func(tx pgx.Tx) (err error) {
		s, err = a.findShared(newQuery(ctx, tx, v), form)
		return err
	})
	return s, err
}

func (a *app) sendPicture(w http.ResponseWriter, r *http.Request, v visitor) error {
	end, err := a.pictures.start(r.Context(), v.TenantID)
	if errors.Is(err, errTooMany) {
		w.Header().Set("Retry-After", "2")
		http.Error(w, "Too many pictures at once. Try again in a moment.", http.StatusTooManyRequests)
		return nil
	}
	if err != nil {
		return err
	}
	defer end()
	form := r.URL.Query()
	s, err := a.shared(r.Context(), v, form)
	if err != nil {
		return err
	}
	if s == nil {
		return a.nothingToShare(w, v)
	}
	c := choices(form)
	var b bytes.Buffer
	if picture.PNG(&b, s.card(c, v.Nickname), picture.Options{Dark: c.Dark, Tall: c.Tall}) != nil {
		return errors.New("the picture could not be drawn") // the reason could quote a value
	}
	h := w.Header()
	h.Set("Content-Type", "image/png")
	h.Set("Content-Length", strconv.Itoa(b.Len()))
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	if form.Get("download") != "" {
		h.Set("Content-Disposition", `attachment; filename="`+slug(s.Title)+`.png"`)
	}
	_, _ = w.Write(b.Bytes())
	return nil
}
