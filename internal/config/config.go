// Package config reads settings from the environment.
package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/thereisnotime/vitalsink/internal/dashboards"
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
