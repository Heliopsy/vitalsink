// Package dashboards gives every tenant a Grafana organization of its own.
//
// Grafana keeps no state that matters: Sync builds everything again from the tenants in
// the database and the dashboard files in this program.
package dashboards

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/deploy/grafana"
)

const (
	// orgPrefix marks our organizations, so that Sync never touches others. It also keeps a
	// tenant named "2" from being read as an organization id in the group mapping.
	orgPrefix   = "vitalsink-"
	loginPrefix = "vitalsink_dash_"
	datasource  = "vitalsink"
	home        = "overview"
)

type tenant struct{ ID, Name, TimeZone string }

// Sync creates or repairs the organization, accounts, data source and dashboards of every
// tenant, and removes those of deleted tenants. It can be repeated at any time. One tenant
// that fails does not stop the others.
func Sync(ctx context.Context, pool *pgxpool.Pool, g Grafana) error {
	rows, err := pool.Query(ctx, "SELECT id::text, name, time_zone FROM tenant ORDER BY name")
	if err != nil {
		return err
	}
	tenants, err := pgx.CollectRows(rows, pgx.RowToStructByPos[tenant])
	if err != nil {
		return err
	}
	orgs, err := g.orgs(ctx)
	if err != nil {
		return err
	}
	ids := map[string]int64{}
	for _, o := range orgs {
		if name, ours := strings.CutPrefix(o.Name, orgPrefix); ours {
			ids[name] = o.ID
		}
	}
	var failed []string
	var first error
	note := func(name string, err error) {
		if err != nil {
			failed = append(failed, name)
			if first == nil {
				first = err
			}
		}
	}
	for _, t := range tenants {
		note(t.Name, g.syncTenant(ctx, pool, t, ids[t.Name]))
		delete(ids, t.Name)
	}
	for name, id := range ids {
		note(name, g.removeOrg(ctx, id))
	}
	if first != nil {
		return fmt.Errorf("dashboards of %s: %w", strings.Join(failed, ", "), first)
	}
	return nil
}

// SetPassword gives a tenant's account a new password, ends its sessions and returns the password.
func SetPassword(ctx context.Context, g Grafana, name string) (string, error) {
	u, err := g.findUser(ctx, name)
	if err != nil {
		return "", err
	}
	if u == nil || u.IsAdmin {
		return "", fmt.Errorf("no dashboard account for %q, run: vitalsink dashboards sync", name)
	}
	password := rand.Text()
	return password, g.setPassword(ctx, u.ID, password)
}

func (g Grafana) syncTenant(ctx context.Context, pool *pgxpool.Pool, t tenant, orgID int64) error {
	login := loginPrefix + strings.ReplaceAll(t.ID, "-", "")
	if orgID != 0 {
		// The data source tells whose organization this is. After a tenant was deleted and
		// added again under the same name, nobody may keep the access to it.
		var ds struct{ User string }
		err := g.call(ctx, "read the data source", "GET", "/api/datasources/uid/"+datasource, orgID, nil, &ds)
		if err != nil && !missing(err) {
			return err
		}
		if err == nil && ds.User != login {
			if err := g.removeOrg(ctx, orgID); err != nil {
				return err
			}
			orgID = 0
		}
	}
	if orgID == 0 {
		var err error
		if orgID, err = g.createOrg(ctx, orgPrefix+t.Name); err != nil {
			return err
		}
	}
	if err := g.syncDatasource(ctx, pool, t, orgID); err != nil {
		return err
	}
	if err := g.syncAccount(ctx, t.Name, orgID); err != nil {
		return err
	}
	if err := g.syncDashboards(ctx, orgID); err != nil {
		return err
	}
	// Local days are shown as midnight in the tenant's zone, so Grafana has to use that zone.
	return g.call(ctx, "set the home dashboard", "PUT", "/api/org/preferences", orgID,
		map[string]string{"homeDashboardUID": home, "timezone": t.TimeZone}, nil)
}

// syncDatasource sets a new database password each time. So nobody has to store it, and a
// password that got lost or changed on one side is repaired.
func (g Grafana) syncDatasource(ctx context.Context, pool *pgxpool.Pool, t tenant, orgID int64) error {
	password := rand.Text()
	verifier, err := scramVerifier(password)
	if err != nil {
		return err
	}
	var login string
	if err := pool.QueryRow(ctx, "SELECT set_dashboard_login($1, $2)", t.ID, verifier).Scan(&login); err != nil {
		return err
	}
	db := pool.Config().ConnConfig
	sslmode := "disable"
	if db.TLSConfig != nil {
		sslmode = "require"
	}
	ds := map[string]any{
		"uid": datasource, "name": "vitalsink", "type": "grafana-postgresql-datasource", "access": "proxy", "isDefault": true,
		"url":  net.JoinHostPort(db.Host, strconv.Itoa(int(db.Port))),
		"user": login,
		"jsonData": map[string]any{
			"database": db.Database, "sslmode": sslmode, "postgresVersion": 1500,
			// Fewer than the login may open, because a changed data source starts a second pool.
			"maxOpenConns": 4, "maxIdleConns": 1, "connMaxLifetime": 300,
		},
		"secureJsonData": map[string]string{"password": password},
	}
	err = g.call(ctx, "change the data source", "PUT", "/api/datasources/uid/"+datasource, orgID, ds, nil)
	if missing(err) {
		err = g.call(ctx, "create the data source", "POST", "/api/datasources", orgID, ds, nil)
	}
	return err
}

// syncAccount makes sure that the account sees this organization and no other. People can
// change their own login, so an account from elsewhere is only taken over with a new password.
func (g Grafana) syncAccount(ctx context.Context, name string, orgID int64) error {
	u, err := g.findUser(ctx, name)
	if err != nil {
		return err
	}
	if u == nil {
		// OrgId only works while auto_assign_org keeps its default. Turned off, Grafana would
		// ignore it and make everyone the administrator of a new organization.
		return g.call(ctx, "create the account", "POST", "/api/admin/users", 0,
			map[string]any{"login": name, "name": name, "password": rand.Text(), "OrgId": orgID}, nil)
	}
	if u.IsAdmin {
		return fmt.Errorf("the Grafana login %q belongs to an administrator", name)
	}
	var orgs []struct {
		ID   int64 `json:"orgId"`
		Role string
	}
	if err := g.call(ctx, "read the account", "GET", fmt.Sprintf("/api/users/%d/orgs", u.ID), 0, nil, &orgs); err != nil {
		return err
	}
	found := false
	for _, o := range orgs {
		found = found || o.ID == orgID
	}
	members := fmt.Sprintf("/api/orgs/%d/users", orgID)
	if !found {
		if err := g.setPassword(ctx, u.ID, rand.Text()); err != nil {
			return err
		}
		err := g.call(ctx, "add the account", "POST", members, 0, map[string]string{"loginOrEmail": name, "role": "Viewer"}, nil)
		if err != nil {
			return err
		}
	}
	for _, o := range orgs {
		switch {
		case o.ID != orgID:
			err = g.call(ctx, "remove the account from another organization", "DELETE", fmt.Sprintf("/api/orgs/%d/users/%d", o.ID, u.ID), 0, nil, nil)
		case o.Role != "Viewer":
			err = g.call(ctx, "change the role", "PATCH", fmt.Sprintf("%s/%d", members, u.ID), 0, map[string]string{"role": "Viewer"}, nil)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (g Grafana) syncDashboards(ctx context.Context, orgID int64) error {
	return fs.WalkDir(grafana.Dashboards, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		file, err := grafana.Dashboards.ReadFile(path)
		if err != nil {
			return err
		}
		err = g.call(ctx, "save a dashboard", "POST", "/api/dashboards/db", orgID,
			map[string]any{"dashboard": json.RawMessage(file), "overwrite": true}, nil)
		if err != nil {
			return fmt.Errorf("%s: %w", d.Name(), err)
		}
		return nil
	})
}

// scramVerifier is what PostgreSQL stores instead of a password, see RFC 5803.
func scramVerifier(password string) (string, error) {
	const iterations = 4096
	salt := make([]byte, 16)
	_, _ = rand.Read(salt) // never fails, it ends the program instead
	salted, err := pbkdf2.Key(sha256.New, password, salt, iterations, sha256.Size)
	if err != nil {
		return "", errors.New("cannot derive a database password")
	}
	mac := func(text string) []byte {
		h := hmac.New(sha256.New, salted)
		h.Write([]byte(text))
		return h.Sum(nil)
	}
	stored := sha256.Sum256(mac("Client Key"))
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", iterations, b64(salt), b64(stored[:]), b64(mac("Server Key"))), nil
}
