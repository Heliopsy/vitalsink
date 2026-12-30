package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"rsc.io/qr"

	"github.com/heliopsy/vitalsink/internal/adapters/garmin"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/pairing"
)

const codePage = "/devices/code"

// Checking a Garmin key can mean waiting for the turn. Nobody watches a page load for longer.
const garminPatience = 45 * time.Second

// deviceRoutes adds phones, scripts and Garmin.
func (a *app) deviceRoutes() {
	a.page("GET /devices", func(w http.ResponseWriter, r *http.Request, v visitor) error {
		return a.devicesPage(w, r, v, http.StatusOK, "")
	})
	a.page("POST /devices", a.pair)
	a.page("GET /devices/connect", func(w http.ResponseWriter, _ *http.Request, v visitor) error {
		return a.choosePage(w, v, http.StatusOK, "")
	})
	a.page("GET /devices/connect/{thing}", a.connect)
	a.page("GET /devices/connect/{thing}/{way}", a.connect)
	a.page("GET /devices/check", a.check)
	a.page("GET /devices/check/{device}", a.check)
	a.page("GET "+codePage, a.showCode)
	a.page("POST /devices/revoke", a.revoke)
	a.page("POST /devices/rename", a.renameDevice)
	a.page("POST /devices/sources", a.renameSource)
	if a.cfg.GarminSecret != "" {
		a.page("POST /devices/garmin", a.connectGarmin)
		a.page("POST /devices/garmin/disconnect", a.disconnectGarmin)
	}
}

type device struct {
	ID, Adapter, Kind, Label string
	State                    string // blocked, expired or empty
	LastData, LastContact    string // empty: never
	Since                    string // how long ago the last data came
	Paired                   string
	Size                     string // of its data
	Warning                  string
	Unreadable               bool // the last message could not be used
	created                  time.Time
}

// devices returns all devices of the person, newest first.
func devices(ctx context.Context, tx pgx.Tx, v visitor, now time.Time) ([]device, error) {
	// last_used_at also counts requests without data. A device sends nothing before it is
	// paired, and saying so spares the search through older messages.
	rows, err := tx.Query(ctx, `SELECT c.id::text, c.adapter, c.label, c.created_at,
			CASE WHEN c.revoked_at IS NOT NULL THEN 'blocked' WHEN c.expires_at <= now() THEN 'expired' ELSE '' END,
			m.received_at, coalesce(m.status = 'failed', false), c.last_used_at
		FROM credential c LEFT JOIN LATERAL (SELECT m.received_at, m.status FROM raw_message m
			WHERE m.tenant_id = c.tenant_id AND m.credential_id = c.id AND m.received_at >= c.created_at
			ORDER BY m.received_at DESC LIMIT 1) m ON true
		ORDER BY c.created_at DESC`)
	if err != nil {
		return nil, err
	}
	var all []device
	var d device
	var data, contact *time.Time
	_, err = pgx.ForEachRow(rows, []any{&d.ID, &d.Adapter, &d.Label, &d.created, &d.State, &data, &d.Unreadable, &contact}, func() error {
		d.Kind, d.LastData, d.LastContact, d.Paired = kindTitle(d.Adapter), v.clock(data), v.clock(contact), v.clock(&d.created)
		d.Since, d.Warning = "", ""
		if data != nil {
			d.Since = ago(now.Sub(*data))
		}
		if d.State == "" {
			d.Warning = deviceWarning(clientOf(d.Adapter), now.Sub(d.created), data, d.Unreadable, now)
		}
		all = append(all, d)
		return nil
	})
	return all, err
}

// deviceWarning says what is wrong with a device, if something is.
func deviceWarning(c *client, age time.Duration, data *time.Time, unreadable bool, now time.Time) string {
	const day = 24 * time.Hour
	switch {
	case unreadable:
		return "The last message arrived but could not be read."
	case data == nil && age > day:
		return "Nothing has arrived since it was paired."
	case data != nil && c != nil && c.Quiet > 0 && now.Sub(*data) > time.Duration(c.Quiet)*day:
		return "Nothing has arrived for " + dayCount(int(now.Sub(*data)/day)) + "."
	}
	return ""
}

// ago is a rough time, because the exact one stands next to it.
func ago(d time.Duration) string {
	count := func(n int, unit string) string {
		if n == 1 {
			return "1 " + unit + " ago"
		}
		return fmt.Sprintf("%d %ss ago", n, unit)
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return count(int(d.Minutes()), "minute")
	case d < 48*time.Hour:
		return count(int(d.Hours()), "hour")
	default:
		return count(int(d.Hours()/24), "day")
	}
}

type devicesPage struct {
	Lead         string
	Active, Past []device
	Garmin       *garminState // nil if it is not connected
	Sources      []knownSource
	ShowSources  bool
	Messages     string // size of all originals, empty if nothing is stored
	Total        string // about everything, empty if it cannot be estimated
}

var deviceNotices = map[string]string{
	"renamed":      "The new name is saved.",
	"revoked":      "The device is blocked. Its data stays.",
	"garmin":       "Garmin accepted the key. The last days arrive within 5 minutes, the history follows.",
	"garmin-again": "Garmin accepted the new key. It replaces the old one, and fetching continues within 5 minutes.",
	"garmin-gone":  "The Garmin key is forgotten. The data stays. Delete the key in Garmin Connect too.",
}

func (a *app) devicesPage(w http.ResponseWriter, r *http.Request, v visitor, status int, problem string) error {
	var p devicesPage
	now := time.Now()
	err := a.in(r.Context(), v, func(tx pgx.Tx) error {
		all, err := devices(r.Context(), tx, v, now)
		if err != nil {
			return err
		}
		for _, d := range all {
			if d.State == "" {
				p.Active = append(p.Active, d)
			} else {
				p.Past = append(p.Past, d)
			}
		}
		// What needs attention comes first.
		slices.SortStableFunc(p.Active, func(a, b device) int {
			return cmp.Compare(min(len(b.Warning), 1), min(len(a.Warning), 1))
		})
		g, err := a.garmin(r.Context(), tx, v, now)
		if g != nil && g.Connected {
			p.Garmin = g
		}
		if err != nil {
			return err
		}
		if p.Sources, err = v.knownSources(r.Context(), tx); err != nil {
			return err
		}
		held, err := holdings(r.Context(), tx, v)
		if err != nil {
			return err
		}
		e, err := estimate(r.Context(), tx, v)
		p.addSizes(held, e, v)
		return err
	})
	if err != nil {
		return err
	}
	p.Lead = devicesLead(p)
	p.ShowSources = r.URL.Query().Has("names") || r.URL.Path == "/devices/sources"
	return a.render(w, status, view{Title: "Devices", Page: "devices", Visitor: &v,
		Notice: deviceNotices[r.URL.Query().Get("done")], Error: problem, Data: p})
}

// devicesLead is the one sentence that matters.
func devicesLead(p devicesPage) string {
	all, wrong, waiting := len(p.Active), 0, 0
	for _, d := range p.Active {
		if d.Warning != "" {
			wrong++
		} else if d.LastData == "" {
			waiting++
		}
	}
	if p.Garmin != nil {
		all++
		if len(p.Garmin.Warnings) > 0 {
			wrong++
		} else if p.Garmin.LastData == "" {
			waiting++
		}
	}
	switch {
	case all == 0:
		return "Nothing is connected yet."
	case wrong > 0 && all == 1:
		return "Your connection needs a look."
	case wrong > 0:
		return fmt.Sprintf("%d of %d connections %s a look.", wrong, all, map[bool]string{true: "needs", false: "need"}[wrong == 1])
	case waiting > 0:
		return "Waiting for the first data."
	default:
		return "Everything is connected and sending."
	}
}

// garmin returns nil if the server has no secret for the keys.
func (a *app) garmin(ctx context.Context, tx pgx.Tx, v visitor, now time.Time) (*garminState, error) {
	if a.cfg.GarminSecret == "" {
		return nil, nil
	}
	accounts, err := garmin.Accounts(ctx, tx)
	if err != nil || len(accounts) == 0 {
		return &garminState{}, err
	}
	return v.garminState(accounts[0], now), nil
}

// newCode is what the page after pairing shows, once.
type newCode struct{ Adapter, Label, Code, Way string }

func (a *app) pair(w http.ResponseWriter, r *http.Request, v visitor) error {
	n := newCode{Adapter: r.PostFormValue("adapter"), Label: strings.TrimSpace(r.PostFormValue("label")), Way: r.PostFormValue("way")}
	c, ok := findWay(n.Way)
	if !ok || c.Way.Client.Adapter != n.Adapter {
		c, ok = usualWay(n.Adapter)
	}
	if !ok || !slices.Contains(a.cfg.Adapters, n.Adapter) {
		return a.choosePage(w, v, http.StatusUnprocessableEntity, "This cannot be connected here. Choose what you have.")
	}
	n.Way = c.Path()
	err := a.in(r.Context(), v, func(tx pgx.Tx) error {
		// One open code per person. So sending the form twice leaves one working code, and
		// old ones do not pile up. Row-level security limits this to the person.
		if _, err := tx.Exec(r.Context(), "DELETE FROM pairing_code"); err != nil {
			return err
		}
		var err error
		n.Code, err = identity.AddCode(r.Context(), tx, v.Name, n.Adapter, n.Label)
		return err
	})
	if text, ok := problem(err); ok {
		return a.guidePage(w, r, v, http.StatusUnprocessableEntity, c, guideForm{Label: n.Label, Problem: text})
	}
	if err != nil {
		return err
	}
	return showOnce(w, r, v, codePage, n)
}

func (a *app) showCode(w http.ResponseWriter, r *http.Request, v visitor) error {
	var n newCode
	ok, err := takeOnce(w, r, v, codePage, &n)
	if err != nil {
		return err
	}
	c, _ := findWay(n.Way)
	data := struct {
		newCode
		Shown, Secure    bool
		Address, Minutes string
		Link             template.URL
		QR               *drawnQR
		Choice           target
		Client           *client
		Pair             []shownCommand
		After            []shownStep
		CheckAddress     string
		State            arrival
	}{newCode: n, Shown: ok, Secure: secure(r), Address: address(r), Minutes: fmt.Sprint(int(identity.CodeLifetime.Minutes())), Choice: c, Client: c.Way.Client}
	if ok {
		data.Pair = a.commands(c.Way.Pair, data.Address)
		data.After = a.steps(slices.Concat(c.Way.Client.After, c.Way.After), data.Address)
		// A few seconds earlier, because the clock of the database may differ a little.
		data.CheckAddress = fmt.Sprintf("/devices/check?since=%d", time.Now().Add(-5*time.Second).Unix())
		data.State = arrival{Step: "unpaired", Client: c.Way.Client}
	}
	if ok && data.Secure && c.Way.Client.Phone {
		// An address that the app would refuse still leaves the code to type.
		if link, err := pairing.Link(data.Address, n.Adapter, n.Code, n.Label); err == nil {
			data.Link = template.URL(link) //nolint:gosec // built by us, and the template only knows web addresses
			if c, err := pairing.QR(link); err == nil {
				data.QR = drawQR(c)
			}
		}
	}
	return a.render(w, http.StatusOK, view{Title: "Pair a device", Page: "code", Visitor: &v, Data: data})
}

// drawnQR is one path in a square of Size units.
type drawnQR struct {
	Size int
	Path string
}

// drawQR leaves four empty units around the code, which scanners need to find it.
func drawQR(c *qr.Code) *drawnQR {
	const quiet = 4
	var b strings.Builder
	for y := range c.Size {
		for x := 0; x < c.Size; x++ {
			from := x
			for c.Black(x, y) { // false outside of the code
				x++
			}
			if n := x - from; n > 0 {
				fmt.Fprintf(&b, "M%d %dh%dv1h-%dz", from+quiet, y+quiet, n, n)
			}
		}
	}
	return &drawnQR{c.Size + 2*quiet, b.String()}
}

func (a *app) revoke(w http.ResponseWriter, r *http.Request, v visitor) error {
	var found bool
	err := a.pool.QueryRow(r.Context(), "SELECT web_revoke_device($1, $2)", v.session, r.PostFormValue("device")).Scan(&found)
	if err != nil {
		return err
	}
	if !found {
		return a.devicesPage(w, r, v, http.StatusNotFound, "This device does not exist.")
	}
	http.Redirect(w, r, "/devices?done=revoked", http.StatusSeeOther)
	return nil
}

func (a *app) connectGarmin(w http.ResponseWriter, r *http.Request, v visitor) error {
	ends := r.PostFormValue("ends")
	refuse := func(text string) error {
		c, _ := findWay("garmin/key")
		return a.guidePage(w, r, v, http.StatusUnprocessableEntity, c, guideForm{KeyEnds: ends, Problem: text})
	}
	day, err := time.Parse(time.DateOnly, ends)
	if err != nil {
		return refuse("Enter the last day of the key, as you chose it in Garmin Connect.")
	}
	box, err := garmin.NewBox(a.cfg.GarminSecret)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), garminPatience)
	defer cancel()
	key, err := garmin.Check(ctx, a.pool, r.PostFormValue("key"), day)
	switch {
	case errors.Is(err, garmin.ErrKeyRejected):
		return refuse("Garmin did not accept this key. Nothing was stored. Copy it again, or create a new one.")
	case errors.Is(err, garmin.ErrKeyForm):
		return refuse("This does not look like a Garmin key. Nothing was stored.")
	case errors.Is(err, garmin.ErrKeyEnd):
		return refuse("The last day of the key must be within the next year. Nothing was stored.")
	case errors.Is(err, garmin.ErrNotChecked), errors.Is(err, context.DeadlineExceeded):
		return refuse("Garmin could not check the key just now. Nothing was stored. Try again in a few minutes.")
	case err != nil:
		return err
	}
	var replaced bool
	err = a.in(r.Context(), v, func(tx pgx.Tx) error {
		replaced, err = garmin.Store(r.Context(), tx, box, v.Name, key)
		return err
	})
	if err != nil {
		return err
	}
	done := "garmin"
	if replaced {
		done = "garmin-again"
	}
	http.Redirect(w, r, "/devices?done="+done, http.StatusSeeOther)
	return nil
}

func (a *app) disconnectGarmin(w http.ResponseWriter, r *http.Request, v visitor) error {
	err := a.in(r.Context(), v, func(tx pgx.Tx) error { return garmin.Disconnect(r.Context(), tx, v.Name) })
	// Being disconnected already is what the person wants.
	if _, ok := problem(err); err != nil && !ok {
		return err
	}
	http.Redirect(w, r, "/devices?done=garmin-gone", http.StatusSeeOther)
	return nil
}

// garminState is the connection in words.
type garminState struct {
	Connected                  bool
	KeyEnds, LastData, History string
	Refused                    string // kinds of data that Garmin does not give
	Since, Size                string
	Warnings                   []string
	Due                        bool // a fetch waits or runs
	lastSuccess                *time.Time
}

func (v visitor) garminState(a garmin.Account, now time.Time) *garminState {
	s := &garminState{Connected: true, LastData: v.clock(a.LastSuccessAt), Due: a.Due, lastSuccess: a.LastSuccessAt,
		KeyEnds: v.show.date(a.KeyExpiresAt.UTC()), History: "complete"}
	if !a.ImportDone {
		s.History = "going on, back to " + v.show.date(a.ImportedFrom) + " so far"
	}
	if a.ImportDone && !a.MoreDone {
		s.History = "complete for what the pages show most, the rest is still being fetched"
	}
	s.Refused = strings.Join(a.Refused, ", ")
	if a.LastSuccessAt != nil {
		s.Since = ago(now.Sub(*a.LastSuccessAt))
	}
	left := a.KeyExpiresAt.Sub(now)
	switch {
	case left <= 0:
		s.Warnings = append(s.Warnings, "The key has ended. Create a new one in Garmin Connect and enter it here.")
	case a.Paused:
		s.Warnings = append(s.Warnings, "The key does not work any more. Nothing is fetched until you enter a new one.")
	case left <= garmin.WarnBefore:
		s.Warnings = append(s.Warnings, fmt.Sprintf("The key ends in %s. Create a new one soon.", dayCount(int(left.Hours()/24)+1)))
	}
	if a.LastErrorAt != nil && !a.Paused && (a.LastSuccessAt == nil || a.LastErrorAt.After(*a.LastSuccessAt)) {
		s.Warnings = append(s.Warnings, garminProblem(a.LastError))
	}
	return s
}

// garminProblem explains the codes listed in docs/garmin.md.
func garminProblem(code string) string {
	switch {
	case code == "key_expired", code == "key_rejected":
		return "The key does not work any more. Enter a new one."
	case code == "key_unreadable":
		return "The server cannot read the stored key any more. Enter it again."
	case strings.HasSuffix(code, "rate_limited"):
		return "Garmin asked to wait. It continues by itself."
	case code == "unreachable", strings.HasPrefix(code, "token_"):
		return "Garmin did not answer. The next try is in 15 minutes."
	default:
		return "Garmin did not give a part of the data. The rest still arrives."
	}
}

// clock is a time where the person lives, empty for never.
func (v visitor) clock(t *time.Time) string {
	if t == nil {
		return ""
	}
	l := t.In(v.location())
	return v.show.date(l) + ", " + v.show.time(l)
}

func dayCount(n int) string {
	if n == 1 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", n)
}
