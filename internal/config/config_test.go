package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLoadFromFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "url")
	if err := os.WriteFile(path, []byte("postgres://x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VITALSINK_DATABASE_URL_FILE", path)
	t.Setenv("VITALSINK_GARMIN_SECRET_FILE", path)
	t.Setenv("VITALSINK_ADAPTERS", "generic, health-bridge")
	t.Setenv("VITALSINK_TEMPORAL_API_KEY_FILE", path)
	c, err := Load()
	if err != nil || c.AppURL != "postgres://x" || c.GarminSecret != "postgres://x" || c.Listen != "127.0.0.1:8080" ||
		c.JobEngine != "" || c.Temporal.Namespace != "default" || c.Temporal.APIKey != "postgres://x" ||
		!slices.Equal(c.Adapters, []string{"generic", "health-bridge"}) {
		t.Fatalf("got %+v, %v", c, err)
	}
	t.Setenv("VITALSINK_DATABASE_URL", "postgres://y")
	if _, err := Load(); err == nil {
		t.Fatal("both forms set: want an error")
	}
}
