package cli_test

import (
	"bytes"
	"context"
	"io"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/thereisnotime/vitalsink/internal/cli"
	"github.com/thereisnotime/vitalsink/internal/identity"
	"github.com/thereisnotime/vitalsink/internal/testdb"
)

func run(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := cli.Run(t.Context(), args, strings.NewReader(stdin), &out)
	return out.String(), err
}

func ok(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	out, err := run(t, stdin, args...)
	if err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return out
}

func fails(t *testing.T, want, stdin string, args ...string) {
	t.Helper()
	_, err := run(t, stdin, args...)
	if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "\n") {
		t.Fatalf("%v: got %v, want one line with %q", args, err, want)
	}
}

// spec: tenancy/Tenant administration
func TestTenantCommands(t *testing.T) {
	t.Setenv("VITALSINK_ADMIN_URL", testdb.New(t).AdminURL)
	ok(t, "", "tenant", "add", "anna", "--time-zone", "Europe/Berlin")
	ok(t, "", "tenant", "add", "ben")
	fails(t, "already exists", "", "tenant", "add", "anna")
	fails(t, "invalid tenant name", "", "tenant", "add", "Not Valid")
	for _, zone := range []string{"Mars/Base", "", "Local", "localtime", "UTC+3"} {
		fails(t, "unknown time zone", "", "tenant", "add", "--time-zone", zone, "carl")
	}
	if got, want := ok(t, "", "tenant", "list"), "TENANT  TIME ZONE\nanna    Europe/Berlin\nben     UTC\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	fails(t, "nothing was deleted", "ben\n", "tenant", "delete", "anna")
	fails(t, "nothing was deleted", "", "tenant", "delete", "anna")
	fails(t, "nothing was deleted", "anna\n", "tenant", "delete", "anna", "--confirm", "ben")
	fails(t, "no tenant named", "", "tenant", "delete", "--confirm", "nobody", "nobody")
	if out := ok(t, "", "tenant", "list"); !strings.Contains(out, "anna") {
		t.Fatal("anna was deleted without confirmation")
	}
	typed := ok(t, "anna\n", "tenant", "delete", "anna")
	flagged := ok(t, "", "tenant", "delete", "--confirm", "ben", "ben")
	if !strings.Contains(typed, "backups still contain") || !strings.Contains(flagged, "backups still contain") {
		t.Fatalf("no word about backups: %q, %q", typed, flagged)
	}
	if out := ok(t, "", "tenant", "list"); out != "TENANT  TIME ZONE\n" {
		t.Fatalf("got %q", out)
	}
}

// spec: operations/Visible status
func TestDeviceCommands(t *testing.T) {
	d := testdb.New(t)
	t.Setenv("VITALSINK_ADMIN_URL", d.AdminURL)
	ok(t, "", "tenant", "add", "anna")
	fails(t, "use one of: healthlog-sync, health-bridge, generic", "", "pair", "anna", "garmin", "watch")
	fails(t, "no tenant named", "", "pair", "nobody", "generic", "phone")
	fails(t, "invalid label", "", "pair", "anna", "generic", "a\x1b[2Jb")

	out := ok(t, "", "pair", "anna", "generic", "test phone")
	code, _, _ := strings.Cut(out, "\n")
	if !regexp.MustCompile(`^[A-HJ-NP-Z2-9]{5}(-[A-HJ-NP-Z2-9]{5}){2}$`).MatchString(code) {
		t.Fatalf("unexpected first line of %d characters", len(code))
	}
	if strings.Contains(out, "://") {
		t.Fatal("a link without an address")
	}
	fails(t, "only for the phone apps", "", "pair", "anna", "generic", "phone", "--url", "https://health.example.org")
	fails(t, "must look like https://", "", "pair", "anna", "healthlog-sync", "phone", "--url", "http://health.example.org")
	linked := ok(t, "", "pair", "anna", "healthlog-sync", "phone", "--url", "https://health.example.org")
	other, _, _ := strings.Cut(linked, "\n")
	if !strings.Contains(linked, "healthlog-sync://pair?code="+other+"&server=https%3A%2F%2Fhealth.example.org\n") {
		t.Fatal("no link with the code and the address")
	}
	app := testdb.Pool(t, d.AppURL)
	token, p, err := identity.Redeem(t.Context(), app, "generic", code)
	if err != nil {
		t.Fatal(err)
	}
	if out := ok(t, "", "device", "list"); !regexp.MustCompile(p.DeviceID + ` +anna +generic +test phone +active +never\n`).MatchString(out) {
		t.Fatalf("got %q", out)
	}
	if _, err := identity.Authenticate(t.Context(), app, "generic", token); err != nil {
		t.Fatal(err)
	}
	fails(t, "no device", "", "device", "revoke", "not-an-id")
	ok(t, "", "device", "revoke", p.DeviceID)
	status := ok(t, "", "status")
	if !regexp.MustCompile(`anna +UTC\n(.*\n)*.*test phone +revoked +2\d{3}-.*Z\n`).MatchString(status) {
		t.Fatalf("got %q", status)
	}
	if strings.Contains(status, token) || strings.Contains(status, code) {
		t.Fatal("status shows a secret")
	}
}

// spec: iphone-ingest/Compatible with an unchanged app
func TestPairWithLink(t *testing.T) {
	t.Setenv("VITALSINK_ADMIN_URL", testdb.New(t).AdminURL)
	ok(t, "", "tenant", "add", "anna")
	fails(t, "only for the phone apps", "", "pair", "anna", "generic", "phone", "--url", "https://vitalsink.example")
	for _, address := range []string{"http://vitalsink.example", "vitalsink.example", "https://user@vitalsink.example", "https://vitalsink.example/?a=b", "https://"} {
		fails(t, "must look like", "", "pair", "anna", "health-bridge", "phone", "--url", address)
	}
	out := ok(t, "", "pair", "anna", "health-bridge", "Anna's iPhone", "--url", "https://vitalsink.example")
	if !strings.Contains(out, "\nhealthbridge://pair?payload=") || !strings.Contains(out, "▀") {
		t.Fatal("no link or no QR code")
	}
	if out := ok(t, "", "pair", "anna", "health-bridge", "Anna's iPhone"); strings.Contains(out, "healthbridge:") {
		t.Fatal("a link without an address")
	}
}

func TestErrorsHideTheURL(t *testing.T) {
	base := testdb.New(t).AdminURL
	for name, url := range map[string]string{ //nolint:gosec // made-up passwords
		"wrong password": strings.Replace(base, ":test@", ":hunter2@", 1),
		"no server":      "postgres://someone:hunter2@127.0.0.1:1/x",
		"not a URL":      "postgres://someone:hunter2@127.0.0.1:port/x",
	} {
		t.Setenv("VITALSINK_ADMIN_URL", url)
		_, err := run(t, "", "status")
		if err == nil || !strings.Contains(err.Error(), "VITALSINK_ADMIN_URL") {
			t.Fatalf("%s: got %v", name, err)
		}
		for _, part := range []string{"hunter2", "127.0.0.1", "someone", "\n"} {
			if strings.Contains(err.Error(), part) {
				t.Errorf("%s: the error contains %q", name, part)
			}
		}
	}
}

func TestUsageErrors(t *testing.T) {
	t.Setenv("VITALSINK_ADMIN_URL", "")
	fails(t, "VITALSINK_ADMIN_URL is not set", "", "status")
	for _, args := range [][]string{
		{"tenant"}, {"tenant", "add"}, {"tenant", "delete", "a", "b"}, {"tenant", "add", "--help"},
		{"pair", "anna"}, {"device"}, {"device", "revoke"}, {"status", "extra"},
	} {
		fails(t, "usage: vitalsink "+args[0], "", args...)
	}
}

func TestPromptEndsWithContext(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	in, w := io.Pipe() // never delivers a line
	defer func() { _ = w.Close() }()
	err := cli.Run(ctx, []string{"tenant", "delete", "anna"}, in, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "nothing was deleted") {
		t.Fatalf("got %v", err)
	}
}

// spec: operations/Selectable job engine
func TestStatusWithoutTemporal(t *testing.T) {
	d := testdb.New(t)
	t.Setenv("VITALSINK_ADMIN_URL", d.AdminURL)
	t.Setenv("VITALSINK_JOB_ENGINE", "temporal")
	t.Setenv("VITALSINK_TEMPORAL_ADDRESS", "127.0.0.1:1") // nothing listens there
	if _, err := testdb.Pool(t, d.AppURL).Exec(t.Context(), "INSERT INTO job_state (name) VALUES ('summaries')"); err != nil {
		t.Fatal(err)
	}
	if out := ok(t, "", "status"); !regexp.MustCompile(`summaries +never +never +yes\nall jobs are waiting: Temporal is not usable: .+\n`).MatchString(out) {
		t.Errorf("got %q", out)
	}
	t.Setenv("VITALSINK_JOB_ENGINE", "cron")
	fails(t, "unknown engine", "", "status")
}
