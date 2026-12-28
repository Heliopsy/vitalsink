package dashboards

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// ErrUnreachable means that Grafana did not answer. Trying again later is enough.
var ErrUnreachable = errors.New("cannot reach Grafana")

// Grafana is the server and its local administrator.
type Grafana struct{ URL, Password string }

// AdminLogin is the local administrator that Grafana creates on its first start.
const AdminLogin = "admin"

type httpError struct {
	status  int
	what    string
	message string
}

func (e *httpError) Error() string {
	return fmt.Sprintf("grafana refused to %s: %s (%d)", e.what, e.message, e.status)
}

func missing(err error) bool {
	e, ok := errors.AsType[*httpError](err)
	return ok && e.status == http.StatusNotFound
}

// call sends one request. org 0 leaves the choice to Grafana. what names the step for the error.
func (g Grafana) call(ctx context.Context, what, method, path string, org int64, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, g.URL+path, bytes.NewReader(body))
	if err != nil {
		return errors.New("VITALSINK_GRAFANA_URL is not a valid address")
	}
	req.SetBasicAuth(AdminLogin, g.Password)
	req.Header.Set("Content-Type", "application/json")
	if org != 0 {
		req.Header.Set("X-Grafana-Org-Id", strconv.FormatInt(org, 10))
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return ErrUnreachable
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, 10<<20))
	if err != nil {
		return ErrUnreachable
	}
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return errors.New("grafana refused the administrator password")
	case res.StatusCode == http.StatusBadGateway, res.StatusCode == http.StatusServiceUnavailable:
		return ErrUnreachable
	case res.StatusCode >= 300:
		var answer struct{ Message string }
		_ = json.Unmarshal(data, &answer)
		return &httpError{res.StatusCode, what, answer.Message}
	case out == nil:
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s: unexpected answer from Grafana", what)
	}
	return nil
}

type org struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type member struct {
	ID    int64  `json:"userId"`
	Login string `json:"login"`
}

type user struct {
	ID      int64  `json:"id"`
	Login   string `json:"login"`
	IsAdmin bool   `json:"isGrafanaAdmin"`
}

func (g Grafana) orgs(ctx context.Context) ([]org, error) {
	var all []org
	for page := 0; ; page++ {
		var some []org
		if err := g.call(ctx, "list organizations", "GET", fmt.Sprintf("/api/orgs?perpage=100&page=%d", page), 0, nil, &some); err != nil {
			return nil, err
		}
		all = append(all, some...)
		if len(some) < 100 {
			return all, nil
		}
	}
}

func (g Grafana) createOrg(ctx context.Context, name string) (int64, error) {
	var created struct {
		ID int64 `json:"orgId"`
	}
	err := g.call(ctx, "create the organization", "POST", "/api/orgs", 0, map[string]string{"name": name}, &created)
	return created.ID, err
}

// removeOrg deletes an organization with everyone in it, except server administrators.
// Someone from an identity provider who still has access gets a new account at the next sign-in.
func (g Grafana) removeOrg(ctx context.Context, id int64) error {
	var members []member
	if err := g.call(ctx, "list the members", "GET", fmt.Sprintf("/api/orgs/%d/users", id), 0, nil, &members); err != nil {
		return err
	}
	for _, m := range members {
		var u user
		if err := g.call(ctx, "read an account", "GET", fmt.Sprintf("/api/users/%d", m.ID), 0, nil, &u); err != nil {
			return err
		}
		if u.IsAdmin {
			continue
		}
		if err := g.call(ctx, "delete an account", "DELETE", fmt.Sprintf("/api/admin/users/%d", m.ID), 0, nil, nil); err != nil {
			return err
		}
	}
	return g.call(ctx, "delete the organization", "DELETE", fmt.Sprintf("/api/orgs/%d", id), 0, nil, nil)
}

// findUser returns nil when nobody has this login.
func (g Grafana) findUser(ctx context.Context, login string) (*user, error) {
	var u user
	err := g.call(ctx, "find the account", "GET", "/api/users/lookup?loginOrEmail="+url.QueryEscape(login), 0, nil, &u)
	if missing(err) || err == nil && u.Login != login {
		return nil, nil
	}
	return &u, err
}

// setPassword also ends all sessions of the account.
func (g Grafana) setPassword(ctx context.Context, id int64, password string) error {
	err := g.call(ctx, "set the password", "PUT", fmt.Sprintf("/api/admin/users/%d/password", id), 0,
		map[string]string{"password": password}, nil)
	if err != nil {
		return err
	}
	return g.call(ctx, "end the sessions", "POST", fmt.Sprintf("/api/admin/users/%d/logout", id), 0, nil, nil)
}
