package web

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/heliopsy/vitalsink/internal/adapters/garmin"
	"github.com/heliopsy/vitalsink/internal/adapters/healthbridge"
	"github.com/heliopsy/vitalsink/internal/adapters/healthlog"
	"github.com/heliopsy/vitalsink/internal/summary"
)

// What phones, watches and apps are called. The dashboards have the same names, from the view
// chart_source.

const maxName = 40

// androidApps are the apps that often write into Health Connect. It names them by package.
var androidApps = map[string]string{
	"com.sec.android.app.shealth":           "Samsung Health",
	"com.google.android.apps.fitness":       "Google Fit",
	"com.fitbit.FitbitMobile":               "Fitbit",
	"com.garmin.android.apps.connectmobile": "Garmin Connect",
	"com.xiaomi.wearable":                   "Mi Fitness",
	"com.xiaomi.hm.health":                  "Zepp Life",
	"com.strava":                            "Strava",
	"com.withings.wiscale2":                 "Withings",
}

// sourceNames are the names that people gave: own by the number of the source, and phones by
// adapter. A person has one phone per adapter. After a new one, the name is of the one that
// sent last.
type sourceNames struct {
	own    map[int64]string
	phones map[string]string
}

func namesOf(ctx context.Context, tx pgx.Tx) (sourceNames, error) {
	n := sourceNames{own: map[int64]string{}, phones: map[string]string{}}
	rows, _ := tx.Query(ctx, `SELECT DISTINCT ON (c.adapter) c.adapter, c.label
		FROM credential c CROSS JOIN LATERAL (SELECT m.received_at FROM raw_message m
			WHERE m.tenant_id = c.tenant_id AND m.credential_id = c.id ORDER BY m.received_at DESC LIMIT 1) m
		WHERE c.adapter = ANY($1) ORDER BY c.adapter, m.received_at DESC`, []string{healthlog.Name, healthbridge.Name})
	var adapter, name string
	if _, err := pgx.ForEachRow(rows, []any{&adapter, &name}, func() error {
		n.phones[adapter] = name
		return nil
	}); err != nil {
		return n, err
	}
	rows, _ = tx.Query(ctx, "SELECT id, own_name FROM source WHERE own_name IS NOT NULL")
	var id int64
	_, err := pgx.ForEachRow(rows, []any{&id, &name}, func() error {
		n.own[id] = name
		return nil
	})
	return n, err
}

// title names a source with all that is known of it, unless it has an own name.
func (n sourceNames) title(s summary.Source) string {
	return cmp.Or(n.own[s.ID], n.given(s))
}

// given is the name without an own one. The parts come from uploads.
func (n sourceNames) given(s summary.Source) string {
	adapter := adapterOf(s.Provider)
	from := cmp.Or(n.phones[adapter], kindTitle(adapter))
	switch {
	case s.Provider == garmin.Name:
		from = "Garmin"
	case s.Provider == generic && s.Device != "":
		from = ""
	}
	parts := slices.DeleteFunc([]string{s.Device, cmp.Or(androidApps[s.App], s.App), from}, func(p string) bool { return p == "" })
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, strings.Join(slices.Compact(parts), ", "))
}

// short is the name for a sentence.
func (n sourceNames) short(s summary.Source) string {
	if own := n.own[s.ID]; own != "" {
		return own
	}
	if name := cmp.Or(s.Device, androidApps[s.App]); name != "" {
		return n.title(summary.Source{Provider: generic, Device: name})
	}
	return n.title(s)
}

// knownSource is a line of the list on the page Devices.
type knownSource struct {
	ID          int64
	Name, Given string // Given is empty without an own name
	Own         string // for the field
	Period      string // of its data
	last        time.Time
}

func (v visitor) knownSources(ctx context.Context, tx pgx.Tx) ([]knownSource, error) {
	names, err := namesOf(ctx, tx)
	if err != nil {
		return nil, err
	}
	// Going through the metrics lets the index find each first and last day at once.
	rows, _ := tx.Query(ctx, `SELECT o.id, o.provider, o.device, o.app, x.first, x.last
		FROM source o CROSS JOIN LATERAL (SELECT min(y.first) AS first, max(y.last) AS last FROM metric m CROSS JOIN LATERAL (
			SELECT min(s.day) AS first, max(s.day) AS last FROM summary s
			WHERE s.tenant_id = o.tenant_id AND s.source_id = o.id AND s.metric_id = m.id AND s.hour_at IS NULL) y) x`)
	var list []knownSource
	var s summary.Source
	var first, last *time.Time
	_, err = pgx.ForEachRow(rows, []any{&s.ID, &s.Provider, &s.Device, &s.App, &first, &last}, func() error {
		k := knownSource{ID: s.ID, Name: names.title(s), Own: names.own[s.ID], Period: "no figures"}
		if k.Own != "" {
			k.Given = names.given(s)
		}
		if first != nil && last != nil {
			k.last, k.Period = *last, "data from "+v.show.date(*first)+" to "+v.show.date(*last)
		}
		list = append(list, k)
		return nil
	})
	slices.SortFunc(list, func(a, b knownSource) int { return cmp.Or(b.last.Compare(a.last), cmp.Compare(a.ID, b.ID)) })
	return list, err
}

var errNameTaken = errors.New("something else has this name already. Choose another one")

func (a *app) renameDevice(w http.ResponseWriter, r *http.Request, v visitor) error {
	id := strings.ToLower(r.PostFormValue("device"))
	name, err := cleanLine(r.PostFormValue("name"), "name", maxName)
	if err == nil && name == "" {
		err = errors.New("enter a name")
	}
	found := true
	if err == nil {
		err = a.in(r.Context(), v, func(tx pgx.Tx) error {
			// The name tells whether a phone was paired again, so two that send need two names.
			var taken bool
			if err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT FROM credential c JOIN credential o USING (tenant_id, adapter)
				WHERE c.id::text = $1 AND o.id <> c.id AND o.revoked_at IS NULL AND lower(o.label) = lower($2))`, id, name).Scan(&taken); err != nil {
				return err
			}
			if taken {
				return errNameTaken
			}
			tag, err := tx.Exec(r.Context(), "UPDATE credential SET label = $2 WHERE id::text = $1", id, name)
			found = tag.RowsAffected() > 0
			return err
		})
	}
	return a.renamed(w, r, v, err, found, "")
}

// renameSource changes only what the person reads. An empty name brings the given one back.
func (a *app) renameSource(w http.ResponseWriter, r *http.Request, v visitor) error {
	found := false
	name, err := cleanLine(r.PostFormValue("name"), "name", maxName)
	if id, wrong := strconv.ParseInt(r.PostFormValue("source"), 10, 64); err == nil && wrong == nil {
		err = a.in(r.Context(), v, func(tx pgx.Tx) error {
			tag, err := tx.Exec(r.Context(), "UPDATE source SET own_name = nullif($2, '') WHERE id = $1", id, name)
			found = tag.RowsAffected() > 0
			return err
		})
	}
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok && pg.Code == "23505" {
		err = errNameTaken
	}
	return a.renamed(w, r, v, err, found, "&names=1#names")
}

func (a *app) renamed(w http.ResponseWriter, r *http.Request, v visitor, err error, found bool, part string) error {
	if text, ok := problem(err); ok {
		return a.devicesPage(w, r, v, http.StatusUnprocessableEntity, text+" Nothing was changed.")
	}
	if err != nil {
		return err
	}
	if !found {
		return a.devicesPage(w, r, v, http.StatusNotFound, "This device does not exist.")
	}
	http.Redirect(w, r, "/devices?done=renamed"+part, http.StatusSeeOther)
	return nil
}
