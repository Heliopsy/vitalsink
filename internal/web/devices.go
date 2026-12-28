package web

import (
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

	"github.com/thereisnotime/vitalsink/internal/adapters/garmin"
	"github.com/thereisnotime/vitalsink/internal/adapters/healthbridge"
	"github.com/thereisnotime/vitalsink/internal/adapters/healthlog"
	"github.com/thereisnotime/vitalsink/internal/identity"
	"github.com/thereisnotime/vitalsink/internal/pairing"
)

const codePage = "/devices/code"

// Checking a Garmin key can mean waiting for the turn. Nobody watches a page load for longer.
const garminPatience = 45 * time.Second

// deviceRoutes adds phones and Garmin.
func (a *app) deviceRoutes() {
	a.page("GET /devices", func(w http.ResponseWriter, r *http.Request, v visitor) error {
		return a.devicesPage(w, r, v, http.StatusOK, devicesPage{})
	})
	a.page("POST /devices", a.pair)
	a.page("GET "+codePage, a.showCode)
	a.page("POST /devices/revoke", a.revoke)
	if a.cfg.GarminSecret != "" {
		a.page("POST /devices/garmin", a.connectGarmin)
		a.page("POST /devices/garmin/disconnect", a.disconnectGarmin)
	}
}

// kind is a way to connect something that sends data by itself.
type kind struct {
	Adapter, Title, Text string
	Enabled, Chosen      bool
}

var kinds = []kind{
	{Adapter: healthlog.Name, Title: "Android phone", Text: "With the app HealthLog Sync, which reads Health Connect."},
	{Adapter: healthbridge.Name, Title: "iPhone", Text: "With the app Health Bridge, which reads Apple Health."},
	{Adapter: "generic", Title: "Script or tool", Text: "Anything that sends the generic upload format."},
}

func kindTitle(adapter string) string {
	for _, k := range kinds {
		if k.Adapter == adapter {
			return k.Title
		}
	}
	return adapter
}

type device struct {
	ID, Kind, Label, State string
	LastData, LastContact  string // empty: never
}

type devicesPage struct {
	Problem, Adapter, Label string // after a mistake in the form
	KeyEnds                 string

	Kinds        []kind
	AnyKind      bool
	NeedsHTTPS   bool
	Active, Past []device
	Garmin       *garminState // nil when the server has no secret for the keys
}

var deviceNotices = map[string]string{
	"revoked":      "The device is blocked. Its data stays.",
	"garmin":       "Garmin accepted the key. The last days arrive within 5 minutes, the history follows.",
	"garmin-again": "Garmin accepted the new key. It replaces the old one, and fetching continues within 5 minutes.",
	"garmin-gone":  "The Garmin key is forgotten. The data stays. Delete the key in Garmin Connect too.",
}

func (a *app) devicesPage(w http.ResponseWriter, r *http.Request, v visitor, status int, p devicesPage) error {
	for _, k := range kinds {
		k.Enabled = slices.Contains(a.cfg.Adapters, k.Adapter)
		k.Chosen = k.Enabled && (p.Adapter == k.Adapter || p.Adapter == "" && !p.AnyKind)
		p.AnyKind = p.AnyKind || k.Enabled
		p.NeedsHTTPS = p.NeedsHTTPS || k.Enabled && k.Adapter != "generic" && !secure(r)
		p.Kinds = append(p.Kinds, k)
	}
	err := a.in(r.Context(), v, func(tx pgx.Tx) error {
		// last_used_at also counts requests without data.
		rows, err := tx.Query(r.Context(), `SELECT c.id::text, c.adapter, c.label,
				CASE WHEN c.revoked_at IS NOT NULL THEN 'blocked' WHEN c.expires_at <= now() THEN 'expired' ELSE '' END,
				(SELECT m.received_at FROM raw_message m WHERE m.tenant_id = c.tenant_id AND m.credential_id = c.id
					ORDER BY m.received_at DESC LIMIT 1), c.last_used_at
			FROM credential c ORDER BY c.created_at DESC`)
		if err != nil {
			return err
		}
		var d device
		var data, contact *time.Time
		_, err = pgx.ForEachRow(rows, []any{&d.ID, &d.Kind, &d.Label, &d.State, &data, &contact}, func() error {
			d.Kind, d.LastData, d.LastContact = kindTitle(d.Kind), v.clock(data), v.clock(contact)
			if d.State == "" {
				p.Active = append(p.Active, d)
			} else {
				p.Past = append(p.Past, d)
			}
			return nil
		})
		if err != nil || a.cfg.GarminSecret == "" {
			return err
		}
		accounts, err := garmin.Accounts(r.Context(), tx)
		if err != nil {
			return err
		}
		p.Garmin = &garminState{}
		if len(accounts) > 0 {
			p.Garmin = v.garminState(accounts[0], time.Now())
		}
		return nil
	})
	if err != nil {
		return err
	}
	return a.render(w, status, view{Title: "Devices", Page: "devices", Visitor: &v,
		Notice: deviceNotices[r.URL.Query().Get("done")], Error: p.Problem, Data: p})
}

// newCode is what the page after pairing shows, once.
type newCode struct{ Adapter, Label, Code string }

func (a *app) pair(w http.ResponseWriter, r *http.Request, v visitor) error {
	n := newCode{Adapter: r.PostFormValue("adapter"), Label: strings.TrimSpace(r.PostFormValue("label"))}
	if !slices.Contains(a.cfg.Adapters, n.Adapter) {
		return a.devicesPage(w, r, v, http.StatusUnprocessableEntity, devicesPage{Label: n.Label,
			Problem: "Choose what you want to connect."})
	}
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
		return a.devicesPage(w, r, v, http.StatusUnprocessableEntity, devicesPage{Adapter: n.Adapter, Label: n.Label, Problem: text})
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
	data := struct {
		newCode
		Shown, Secure    bool
		Address, Minutes string
		Link             template.URL
		QR               *drawnQR
	}{newCode: n, Shown: ok, Secure: secure(r), Address: address(r), Minutes: fmt.Sprint(int(identity.CodeLifetime.Minutes()))}
	if ok && data.Secure && n.Adapter != "generic" {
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
		return a.devicesPage(w, r, v, http.StatusNotFound, devicesPage{Problem: "This device does not exist."})
	}
	http.Redirect(w, r, "/devices?done=revoked", http.StatusSeeOther)
	return nil
}

func (a *app) connectGarmin(w http.ResponseWriter, r *http.Request, v visitor) error {
	ends := r.PostFormValue("ends")
	refuse := func(text string) error {
		return a.devicesPage(w, r, v, http.StatusUnprocessableEntity, devicesPage{KeyEnds: ends, Problem: text})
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
	Warnings                   []string
}

func (v visitor) garminState(a garmin.Account, now time.Time) *garminState {
	s := &garminState{Connected: true, LastData: v.clock(a.LastSuccessAt),
		KeyEnds: a.KeyExpiresAt.UTC().Format(dayFormat), History: "complete"}
	if !a.ImportDone {
		s.History = "going on, back to " + a.ImportedFrom.Format(dayFormat) + " so far"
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

const (
	dayFormat   = "2 Jan 2006"
	clockFormat = "2 Jan 2006, 15:04"
)

// clock is a time where the person lives, empty for never.
func (v visitor) clock(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.In(v.location()).Format(clockFormat)
}

func dayCount(n int) string {
	if n == 1 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", n)
}
