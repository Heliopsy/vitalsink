// Package config reads settings from the environment.
package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/heliopsy/vitalsink/internal/dashboards"
)

// Config holds every setting. Each URL uses a different database role.
type Config struct {
	Listen     string // VITALSINK_LISTEN
	AppURL     string // VITALSINK_DATABASE_URL, role vitalsink_app, used by the server
	AdminURL   string // VITALSINK_ADMIN_URL, role vitalsink_admin, used by operator commands
	MigrateURL string // VITALSINK_MIGRATE_URL, a role that may create roles and tables

	Grafana      dashboards.Grafana // VITALSINK_GRAFANA_URL and VITALSINK_GRAFANA_PASSWORD, used by operator commands
	GarminSecret string             // VITALSINK_GARMIN_SECRET, encrypts the Garmin keys. Empty turns Garmin off

	Adapters []string // VITALSINK_ADAPTERS, comma separated names of what may receive uploads

	SSO SSO // sign-in to the web app with an identity provider

	ImportDir string // VITALSINK_IMPORT_DIR, where uploaded files with old data wait. Empty turns uploads off

	MapFile string // VITALSINK_MAP_FILE, a PMTiles file with streets. Without it the maps have none

	JobEngine string   // VITALSINK_JOB_ENGINE, river (default) or temporal
	Temporal  Temporal // used only if that engine is selected
}

// SSO is an OpenID Connect provider. Without an issuer it is off.
type SSO struct {
	Issuer                 string // VITALSINK_SSO_ISSUER, exactly as the provider writes it
	ClientID, ClientSecret string // VITALSINK_SSO_CLIENT_ID, VITALSINK_SSO_CLIENT_SECRET
	Groups                 string // VITALSINK_SSO_GROUPS, group:vitalsink-<person>:Viewer, as for Grafana
	Name                   string // VITALSINK_SSO_NAME, for the button
	Scopes                 string // VITALSINK_SSO_SCOPES
}

// Temporal says how to reach the server. CA, Cert, Key and APIKey hold the content, not a
// path, and any of them turns on TLS.
type Temporal struct {
	Address   string // VITALSINK_TEMPORAL_ADDRESS, host:port
	Namespace string // VITALSINK_TEMPORAL_NAMESPACE, for this install only
	CA        string // VITALSINK_TEMPORAL_CA, instead of the public authorities
	Cert, Key string // VITALSINK_TEMPORAL_CERT, VITALSINK_TEMPORAL_KEY, the client certificate
	APIKey    string // VITALSINK_TEMPORAL_API_KEY
}

// Load reads the environment. NAME_FILE names a file that holds the value.
func Load() (Config, error) {
	c := Config{}
	var adapters string
	for _, v := range []struct {
		name, fallback string
		dst            *string
	}{
		{"VITALSINK_LISTEN", "127.0.0.1:8080", &c.Listen},
		{"VITALSINK_DATABASE_URL", "", &c.AppURL},
		{"VITALSINK_ADMIN_URL", "", &c.AdminURL},
		{"VITALSINK_MIGRATE_URL", "", &c.MigrateURL},
		{"VITALSINK_GRAFANA_URL", "", &c.Grafana.URL},
		{"VITALSINK_GRAFANA_PASSWORD", "", &c.Grafana.Password},
		{"VITALSINK_GARMIN_SECRET", "", &c.GarminSecret},
		{"VITALSINK_ADAPTERS", "", &adapters},
		{"VITALSINK_SSO_ISSUER", "", &c.SSO.Issuer},
		{"VITALSINK_SSO_CLIENT_ID", "", &c.SSO.ClientID},
		{"VITALSINK_SSO_CLIENT_SECRET", "", &c.SSO.ClientSecret},
		{"VITALSINK_SSO_GROUPS", "", &c.SSO.Groups},
		{"VITALSINK_SSO_NAME", "Single sign-on", &c.SSO.Name},
		{"VITALSINK_SSO_SCOPES", "openid profile groups", &c.SSO.Scopes},
		{"VITALSINK_IMPORT_DIR", "", &c.ImportDir},
		{"VITALSINK_MAP_FILE", "", &c.MapFile},
		{"VITALSINK_JOB_ENGINE", "", &c.JobEngine},
		{"VITALSINK_TEMPORAL_ADDRESS", "", &c.Temporal.Address},
		{"VITALSINK_TEMPORAL_NAMESPACE", "default", &c.Temporal.Namespace},
		{"VITALSINK_TEMPORAL_CA", "", &c.Temporal.CA},
		{"VITALSINK_TEMPORAL_CERT", "", &c.Temporal.Cert},
		{"VITALSINK_TEMPORAL_KEY", "", &c.Temporal.Key},
		{"VITALSINK_TEMPORAL_API_KEY", "", &c.Temporal.APIKey},
	} {
		value, err := lookup(v.name)
		if err != nil {
			return Config{}, err
		}
		if value == "" {
			value = v.fallback
		}
		*v.dst = value
	}
	c.Adapters = strings.FieldsFunc(adapters, func(r rune) bool { return r == ',' || r == ' ' })
	return c, nil
}

func lookup(name string) (string, error) {
	value, path := os.Getenv(name), os.Getenv(name+"_FILE")
	if path == "" {
		return value, nil
	}
	if value != "" {
		return "", fmt.Errorf("set %s or %s_FILE, not both", name, name)
	}
	b, err := os.ReadFile(path) //nolint:gosec // the operator chooses the path
	if err != nil {
		return "", fmt.Errorf("%s_FILE: %w", name, err)
	}
	return strings.TrimSpace(string(b)), nil
}
