package web

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/push"
)

const (
	// A break counts only when it lasts this much longer. After a restart of the server, phones
	// get this time to send what they kept.
	sureAfter = time.Hour
	weekHour  = 8  // when the week is announced on Monday
	maxPushed = 10 // browsers per person
)

// alerts keeps who gets messages and sends them. Without a secret there is no box.
type alerts struct {
	pool *pgxpool.Pool
	box  push.Box
}

// Alerts returns the job that tells people what needs attention. cfg needs GarminSecret, with
// which the keys are sealed.
func Alerts(pool *pgxpool.Pool, cfg config.Config) (func(context.Context) error, error) {
	box, err := push.NewBox(cfg.GarminSecret)
	return func(ctx context.Context) error { return (alerts{pool, box}).run(ctx, time.Now()) }, err
}

func (a *app) alertRoutes() error {
	if a.cfg.GarminSecret == "" {
		return nil
	}
	box, err := push.NewBox(a.cfg.GarminSecret)
	if err != nil {
		return err
	}
	s := alerts{a.pool, box}
	done := func(w http.ResponseWriter, r *http.Request, what string) error {
		http.Redirect(w, r, "/settings?done="+what+"#alerts", http.StatusSeeOther)
		return nil
	}
	a.page("POST /settings/alerts", func(w http.ResponseWriter, r *http.Request, v visitor) error {
		if err := r.ParseForm(); err != nil {
			return a.settingsPage(w, r, v, http.StatusUnprocessableEntity, "The form did not arrive complete. Nothing was changed.")
		}
		on := func(name string) bool { return slices.Contains(r.PostForm["on"], name) }
		err := a.in(r.Context(), v, func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), `INSERT INTO alert_setting (tenant_id, silent, garmin, week, files) VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (tenant_id) DO UPDATE SET silent = excluded.silent, garmin = excluded.garmin, week = excluded.week, files = excluded.files`,
				v.TenantID, on("silent"), on("garmin"), on("week"), on("files"))
			if err != nil {
				return err
			}
			// What was noticed is forgotten, or turning it on again would start with old news.
			_, err = tx.Exec(r.Context(), `DELETE FROM alert_state WHERE NOT $1 AND (subject LIKE 'device:%' OR subject LIKE 'source:%')
				OR NOT $2 AND subject = 'garmin' OR NOT $3 AND subject LIKE 'file:%'`, on("silent"), on("garmin"), on("files"))
			return err
		})
		if err != nil {
			return err
		}
		return done(w, r, "alerts")
	})
	// The three addresses for alerts.js answer with a text, which it shows if something is wrong.
	a.page("POST /settings/alerts/key", func(w http.ResponseWriter, r *http.Request, v visitor) error {
		k, err := s.newKey(r.Context(), v.TenantID)
		if err != nil {
			return err
		}
		_, _ = w.Write([]byte(k.Public()))
		return nil
	})
	a.page("POST /settings/alerts/devices", func(w http.ResponseWriter, r *http.Request, v visitor) error {
		sub, err := push.NewSubscription(r.PostFormValue("endpoint"), r.PostFormValue("key"), r.PostFormValue("auth"))
		if err == nil {
			err = s.add(r.Context(), v.TenantID, browserName(r.UserAgent()), sub)
		}
		if text, ok := problem(err); ok {
			http.Error(w, text, http.StatusUnprocessableEntity)
			return nil
		}
		if err == nil {
			w.WriteHeader(http.StatusNoContent)
		}
		return err
	})
	a.page("POST /settings/alerts/devices/remove", func(w http.ResponseWriter, r *http.Request, v visitor) error {
		err := a.in(r.Context(), v, func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), "DELETE FROM push_device WHERE id::text = lower($1)", r.PostFormValue("device"))
			return err
		})
		if err != nil {
			return err
		}
		return done(w, r, "alert-gone")
	})
	a.page("POST /settings/alerts/test", func(w http.ResponseWriter, r *http.Request, v visitor) error {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		o, err := s.send(ctx, v.TenantID, push.Message{Title: "It works", Text: "Messages from vitalsink look like this.", Address: "/settings#alerts", Topic: "test"})
		switch {
		case err != nil:
			return err
		case o == (outcome{}):
			return a.settingsPage(w, r, v, http.StatusBadGateway, "This browser no longer takes messages, so it was removed. Turn messages on again there.")
		case o.delivered == 0:
			return a.settingsPage(w, r, v, http.StatusBadGateway, "The test message could not be sent. The list under Messages says why.")
		}
		return done(w, r, "alert-test")
	})
	return nil
}

type alertDevice struct {
	ID, Name, Added, Problem string
	Hash                     string // so that the browser finds itself in the list
}

type alertsForm struct {
	Possible                    bool // the server has a secret for the keys
	Silent, Garmin, Week, Files bool
	Devices                     []alertDevice
}

func (p *settingsPage) alerts(ctx context.Context, tx pgx.Tx, v visitor, cfg config.Config) error {
	p.Alerts.Possible = cfg.GarminSecret != ""
	if !p.Alerts.Possible {
		return nil
	}
	f := &p.Alerts
	err := tx.QueryRow(ctx, "SELECT silent, garmin, week, files FROM alert_setting").Scan(&f.Silent, &f.Garmin, &f.Week, &f.Files)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	rows, _ := tx.Query(ctx, "SELECT id::text, name, created_at, coalesce(problem, ''), encode(endpoint_hash, 'hex') FROM push_device ORDER BY created_at")
	var d alertDevice
	var added time.Time
	var code string
	_, err = pgx.ForEachRow(rows, []any{&d.ID, &d.Name, &added, &code, &d.Hash}, func() error {
		d.Added, d.Problem = v.clock(&added), alertProblem(code)
		f.Devices = append(f.Devices, d)
		return nil
	})
	return err
}

func alertProblem(code string) string {
	switch code {
	case "":
		return ""
	case "unreachable":
		return "The last message could not be sent: the server did not reach the message service of this browser."
	case "not_ready":
		return "The message service does not know this browser yet. Try again in a minute."
	case "unreadable":
		return "The secret of the server has changed. Remove this entry and turn messages on again there."
	}
	return "The message service of this browser refused the last message (" + strings.ReplaceAll(strings.ToUpper(code), "_", " ") + "). If that goes on, remove this entry and turn messages on again there."
}

// trusted reports whether browsers allow messages and installing: over HTTPS, or on the server itself.
func trusted(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return secure(r) || host == "localhost" || ip != nil && ip.IsLoopback()
}

// browserName makes a name for the list from what the browser says of itself.
func browserName(agent string) string {
	find := func(names ...string) string { // pairs of a mark and its name, the first one wins
		for i := 0; i < len(names); i += 2 {
			if strings.Contains(agent, names[i]) {
				return names[i+1]
			}
		}
		return ""
	}
	browser := find("SamsungBrowser", "Samsung Internet", "Edg", "Edge", "OPR/", "Opera", "Firefox", "Firefox", "Chrome", "Chrome", "Safari", "Safari")
	system := find("iPhone", "iPhone", "iPad", "iPad", "Android", "Android", "Windows", "Windows", "Mac OS X", "Mac", "CrOS", "ChromeOS", "Linux", "Linux")
	switch {
	case browser == "" && system == "":
		return "A browser"
	case browser == "":
		return "A browser on " + system
	case system == "":
		return browser
	}
	return browser + " on " + system
}

// newKey returns the key of a person and makes it if there is none. A key that does not open
// any more is replaced. The browsers that knew it have to subscribe again.
func (a alerts) newKey(ctx context.Context, tenant string) (k push.Key, err error) {
	err = db.InTenant(ctx, a.pool, tenant, func(tx pgx.Tx) error {
		if k, err = push.NewKey(); err != nil {
			return err
		}
		sealed, err := a.box.SealKey(tenant, k)
		if err != nil {
			return err
		}
		// Two pages at once get the same key: the second one waits here.
		tag, err := tx.Exec(ctx, "INSERT INTO push_key (tenant_id, sealed) VALUES ($1, $2) ON CONFLICT DO NOTHING", tenant, sealed)
		if err != nil || tag.RowsAffected() == 1 {
			return err
		}
		var stored []byte
		if err := tx.QueryRow(ctx, "SELECT sealed FROM push_key FOR UPDATE").Scan(&stored); err != nil {
			return err
		}
		if old, err := a.box.OpenKey(tenant, stored); err == nil {
			k = old
			return nil
		}
		if _, err := tx.Exec(ctx, "UPDATE push_key SET sealed = $1", sealed); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "DELETE FROM push_device")
		return err
	})
	return k, err
}

func (a alerts) add(ctx context.Context, tenant, name string, s push.Subscription) error {
	sealed, err := a.box.SealSubscription(tenant, s)
	if err != nil {
		return err
	}
	h := sha256.Sum256([]byte(s.Endpoint))
	return db.InTenant(ctx, a.pool, tenant, func(tx pgx.Tx) error {
		var others int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM push_device WHERE endpoint_hash <> $1", h[:]).Scan(&others); err != nil {
			return err
		}
		if others >= maxPushed {
			return fmt.Errorf("up to %d browsers can get messages, remove one first", maxPushed)
		}
		_, err := tx.Exec(ctx, `INSERT INTO push_device (tenant_id, name, endpoint_hash, sealed) VALUES ($1, $2, $3, $4)
			ON CONFLICT (tenant_id, endpoint_hash) DO UPDATE SET name = excluded.name, sealed = excluded.sealed, problem = NULL`, tenant, name, h[:], sealed)
		return err
	})
}

// outcome counts the browsers of one message.
type outcome struct{ delivered, refused, retry int }

// over reports whether another try makes no sense: somebody got it, or nobody will.
func (o outcome) over() bool { return o.delivered > 0 || o.refused > 0 && o.retry == 0 }

// send gives a message to all browsers of a person, and forgets those that have gone. Its
// error is about our database only.
func (a alerts) send(ctx context.Context, tenant string, m push.Message) (o outcome, err error) {
	type target struct {
		ID     string
		Sealed []byte
		New    bool
	}
	var list []target
	var sealed []byte
	err = db.InTenant(ctx, a.pool, tenant, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, "SELECT id::text, sealed, created_at > now() - interval '1 hour' FROM push_device ORDER BY created_at")
		if list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[target]); err != nil || len(list) == 0 {
			return err
		}
		return tx.QueryRow(ctx, "SELECT sealed FROM push_key").Scan(&sealed)
	})
	if err != nil || len(list) == 0 {
		return o, err
	}
	key, unreadable := a.box.OpenKey(tenant, sealed)
	results := map[string]string{} // the problem per browser, "" for none, "gone" to forget it
	for _, t := range list {
		s, err := a.box.OpenSubscription(tenant, t.Sealed)
		if err != nil || unreadable != nil {
			results[t.ID] = "unreadable"
			o.refused++
			continue
		}
		err = key.Send(ctx, s, m)
		no, refused := errors.AsType[push.Refused](err)
		switch {
		case err == nil:
			results[t.ID] = ""
			o.delivered++
		case errors.Is(err, push.ErrGone) && t.New:
			// Google was seen to know a browser only some seconds after it had subscribed.
			results[t.ID] = "not_ready"
			o.retry++
		case errors.Is(err, push.ErrGone):
			results[t.ID] = "gone"
		case refused:
			results[t.ID] = fmt.Sprintf("http_%d", no.Status)
			if no.Status == http.StatusTooManyRequests || no.Status >= 500 {
				o.retry++
			} else {
				o.refused++
			}
		default:
			results[t.ID] = "unreachable"
			o.retry++
		}
	}
	if o.refused+o.retry > 0 {
		slog.Warn("message not delivered to all browsers", "tenant", tenant, "delivered", o.delivered, "refused", o.refused, "again", o.retry)
	}
	// A test that ran out of time still notes what happened.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return o, db.InTenant(ctx, a.pool, tenant, func(tx pgx.Tx) error {
		for _, id := range slices.Sorted(maps.Keys(results)) {
			sql, args := "UPDATE push_device SET problem = nullif($2, ''), last_sent_at = CASE WHEN $2 = '' THEN now() ELSE last_sent_at END WHERE id::text = $1", []any{id, results[id]}
			if results[id] == "gone" {
				sql, args = "DELETE FROM push_device WHERE id::text = $1", args[:1]
			}
			if _, err := tx.Exec(ctx, sql, args...); err != nil {
				return err
			}
		}
		return nil
	})
}

// run looks after everybody who wants to be told something.
func (a alerts) run(ctx context.Context, now time.Time) error {
	rows, _ := a.pool.Query(ctx, "SELECT t::text FROM tenants_with_alerts() t")
	tenants, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("find people with alerts: %w", db.Safe(err))
	}
	var errs []error
	for _, t := range tenants {
		if ctx.Err() != nil {
			break
		}
		if err := a.tell(ctx, t, now); err != nil {
			errs = append(errs, fmt.Errorf("alerts of tenant %s: %w", t, db.Safe(err)))
		}
	}
	return errors.Join(errs...)
}

// alert is a message and what to remember once it is out.
type alert struct {
	push.Message
	Subject string
	Last    *time.Time
	Forget  bool // the matter is over
}

func (a alerts) tell(ctx context.Context, tenant string, now time.Time) error {
	var list []alert
	err := db.InTenant(ctx, a.pool, tenant, func(tx pgx.Tx) (err error) {
		list, err = dueAlerts(ctx, tx, tenant, now)
		return err
	})
	if err != nil {
		return err
	}
	// No transaction is open while a push service answers.
	for _, m := range list {
		m.Topic = m.Subject
		o, err := a.send(ctx, tenant, m.Message)
		if err != nil {
			return err
		}
		if !o.over() {
			continue // the next run tries again
		}
		err = db.InTenant(ctx, a.pool, tenant, func(tx pgx.Tx) error {
			if m.Forget {
				_, err := tx.Exec(ctx, "DELETE FROM alert_state WHERE subject = $1", m.Subject)
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO alert_state (tenant_id, subject, seen_at, told_at, last_at) VALUES ($1, $2, $3, $3, $4)
				ON CONFLICT (tenant_id, subject) DO UPDATE SET told_at = excluded.told_at, last_at = excluded.last_at`, tenant, m.Subject, now, m.Last)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

type noticed struct {
	Subject string
	Seen    time.Time
	Told    *time.Time
	Last    *time.Time
}

// dueAlerts returns what to say now. It notes what it sees for the first time and forgets what is
// over without anybody having heard of it.
func dueAlerts(ctx context.Context, tx pgx.Tx, tenant string, now time.Time) ([]alert, error) {
	v := visitor{TenantID: tenant}
	var silent, keys, week, files, paused, ended, data bool
	err := tx.QueryRow(ctx, `SELECT t.time_zone, coalesce(r.date_style, 'words'), coalesce(r.clock, 24) = 12, s.silent, s.garmin, s.week, s.files,
			coalesce(g.paused, false), coalesce(g.key_expires_at <= $1, false),
			EXISTS (SELECT FROM summary y WHERE y.hour_at IS NULL AND y.day BETWEEN ($1 AT TIME ZONE t.time_zone)::date - 7 AND ($1 AT TIME ZONE t.time_zone)::date - 1)
		FROM tenant t JOIN alert_setting s ON s.tenant_id = t.id LEFT JOIN region_setting r ON r.tenant_id = t.id LEFT JOIN garmin_account g ON g.tenant_id = t.id`, now).
		Scan(&v.TimeZone, &v.show.Dates, &v.show.Twelve, &silent, &keys, &week, &files, &paused, &ended, &data)
	if err != nil {
		return nil, err
	}
	rows, _ := tx.Query(ctx, "SELECT subject, seen_at, told_at, last_at FROM alert_state")
	known, err := pgx.CollectRows(rows, pgx.RowToStructByPos[noticed])
	if err != nil {
		return nil, err
	}
	state := map[string]noticed{}
	for _, n := range known {
		state[n.Subject] = n
	}
	forget := func(subject string) error {
		_, err := tx.Exec(ctx, "DELETE FROM alert_state WHERE subject = $1", subject)
		return err
	}
	var out []alert

	if silent {
		list, err := supplies(ctx, tx, v, now)
		if err != nil {
			return nil, err
		}
		still := map[string]bool{}
		for _, s := range list {
			if !s.Connected {
				continue
			}
			still[s.Key] = true
			n, has := state[s.Key]
			switch {
			case s.Old: // no news, but if it was told, its return will be too
			case s.Stale && !has:
				if _, err := tx.Exec(ctx, "INSERT INTO alert_state (tenant_id, subject, seen_at, last_at) VALUES ($1, $2, $3, $4)", tenant, s.Key, now, s.Last); err != nil {
					return nil, err
				}
			case s.Stale:
				if n.Told == nil && now.Sub(n.Seen) >= sureAfter {
					out = append(out, alert{Message: v.silence(s), Subject: s.Key, Last: &s.Last})
				}
			case has && n.Told != nil && (n.Last == nil || s.Last.After(*n.Last)):
				out = append(out, alert{Message: push.Message{Title: shortName(s.Name) + " is sending again", Text: "New data has arrived.", Address: "/"}, Subject: s.Key, Forget: true})
			case has:
				if err := forget(s.Key); err != nil {
					return nil, err
				}
			}
		}
		// Blocked, disconnected or without data for months.
		for subject := range state {
			if (strings.HasPrefix(subject, "device:") || strings.HasPrefix(subject, "source:")) && !still[subject] {
				if err := forget(subject); err != nil {
					return nil, err
				}
			}
		}
	}

	if _, has := state["garmin"]; keys && (paused || ended) && !has {
		m := push.Message{Title: "Garmin needs a new key", Text: "Garmin does not accept the key any more. Nothing is fetched until you enter a new one.", Address: "/devices"}
		if ended {
			m.Text = "The key has ended. Nothing is fetched until you enter a new one."
		}
		out = append(out, alert{Message: m, Subject: "garmin"})
	} else if has && !paused && !ended {
		// The person entered the new key and knows.
		if err := forget("garmin"); err != nil {
			return nil, err
		}
	}

	if files {
		list, err := fileReminders(ctx, tx)
		if err != nil {
			return nil, err
		}
		for _, f := range list {
			subject, since := "file:"+f.Format, f.Last
			// Without a new file it is said again after the same time.
			if n := state[subject]; n.Told != nil && n.Told.After(since) {
				since = *n.Told
			}
			if f.due(now, since) {
				out = append(out, alert{Message: push.Message{Title: "Time for a new file from " + f.Title,
					Text: "The last one came on " + v.show.longDate(f.Last.In(v.location())) + ". Ask for a new one and upload it.", Address: f.Address}, Subject: subject, Last: &f.Last})
			}
		}
	}

	local := now.In(v.location())
	told := func() bool {
		n, has := state["week"]
		return has && n.Told != nil && n.Told.In(v.location()).Format(time.DateOnly) == local.Format(time.DateOnly)
	}
	if week && data && local.Weekday() == time.Monday && local.Hour() >= weekHour && !told() {
		out = append(out, alert{Message: push.Message{Title: "Your week is ready", Text: "See how the last 7 days compare with your usual week.", Address: "/week"}, Subject: "week"})
	}
	return out, nil
}

// silence says that a device or source stopped. It holds no health values.
func (v visitor) silence(s supply) push.Message {
	if s.Daily {
		return push.Message{Title: "Nothing new from " + shortName(s.Name), Text: "Its last day with data is " + v.show.longDay(s.Last) + ".", Address: "/devices"}
	}
	return push.Message{Title: shortName(s.Name) + " stopped sending", Text: "Its last data came on " + v.clock(&s.Last) + ".", Address: "/devices"}
}

// shortName keeps a name from a device from filling the message.
func shortName(name string) string {
	if r := []rune(name); len(r) > 60 {
		return string(r[:59]) + "…"
	}
	return name
}
