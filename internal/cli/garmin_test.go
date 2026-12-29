package cli_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/heliopsy/vitalsink/internal/cli"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

const garminKey = "synthetic-garmin-key"

// tokenOnly accepts one key, like Garmin's token service.
type tokenOnly struct{}

func (tokenOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	status, body := http.StatusUnauthorized, "no"
	if r.URL.Host == "personal.connectapi.garmin.com" && r.Header.Get("Authorization") == "ApiKey "+garminKey {
		claims := fmt.Sprintf(`{"exp":%d}`, time.Now().Add(24*time.Hour).Unix())
		status, body = http.StatusOK, "h."+base64.RawURLEncoding.EncodeToString([]byte(claims))+".s"
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func setupGarmin(t *testing.T) testdb.DB {
	t.Helper()
	d := testdb.New(t)
	t.Setenv("VITALSINK_ADMIN_URL", d.AdminURL)
	t.Setenv("VITALSINK_GARMIN_SECRET", strings.Repeat("ab", 32))
	old := http.DefaultTransport
	http.DefaultTransport = tokenOnly{}
	t.Cleanup(func() { http.DefaultTransport = old })
	ok(t, "", "tenant", "add", "anna")
	return d
}

// spec: garmin-sync/Private key entry
// spec: garmin-sync/Key expiry warning
func TestGarminCommands(t *testing.T) {
	d := setupGarmin(t)
	in := func(days int) string { return time.Now().UTC().AddDate(0, 0, days).Format(time.DateOnly) }
	file := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(file, []byte(garminKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := ok(t, "", "status"); strings.Contains(out, "GARMIN") {
		t.Errorf("status shows Garmin although nobody uses it: %q", out)
	}
	fails(t, "did not accept the key (HTTP 401), it was not stored", "wrong", "garmin", "connect", "anna", "--key-file", "-", "--expires", in(100))
	fails(t, "no terminal", garminKey, "garmin", "connect", "anna")
	fails(t, "needs --expires", "", "garmin", "connect", "anna", "--key-file", file)
	fails(t, "invalid date", "", "garmin", "connect", "anna", "--key-file", file, "--expires", "soon")
	fails(t, "no tenant named", "", "garmin", "connect", "nobody", "--key-file", file, "--expires", in(100))
	fails(t, "cannot read the key file", "", "garmin", "connect", "anna", "--key-file", file+"x", "--expires", in(100))

	if out := ok(t, "", "garmin", "connect", "anna", "--key-file", file, "--expires", in(100)); strings.Contains(out, garminKey) {
		t.Error("shows the key")
	}
	if out := ok(t, "", "status"); !strings.Contains(out, "active") || strings.Contains(out, "WARNING: the Garmin") {
		t.Errorf("got %q", out)
	}
	if out := ok(t, garminKey, "garmin", "connect", "anna", "--key-file", "-", "--expires", in(14)); !strings.Contains(out, "replaces") {
		t.Errorf("got %q", out)
	}
	if out := ok(t, "", "status"); !strings.Contains(out, "WARNING: the Garmin key of anna expires in 14 days. Create a new one") {
		t.Errorf("got %q", out)
	}
	admin := testdb.Pool(t, d.AdminURL)
	for _, c := range []struct{ change, want string }{
		{"paused = true, last_error = 'key_rejected', last_error_at = now()", "does not work any more"},
		{"key_expires_at = now()", "has expired"},
	} {
		if _, err := admin.Exec(t.Context(), "UPDATE garmin_account SET "+c.change); err != nil {
			t.Fatal(err)
		}
		if out := ok(t, "", "status"); !strings.Contains(out, c.want) {
			t.Errorf("got %q, want %q", out, c.want)
		}
	}
	ok(t, "", "garmin", "disconnect", "anna")
	fails(t, "has no Garmin key", "", "garmin", "disconnect", "anna")
	fails(t, "usage: vitalsink garmin", "", "garmin")
	t.Setenv("VITALSINK_DATABASE_URL", d.AppURL)
	fails(t, "usage: vitalsink garmin reload", "", "garmin", "reload", "anna")
	fails(t, "invalid days", "", "garmin", "reload", "anna", in(-1), in(-2))
	fails(t, "invalid days", "", "garmin", "reload", "anna", in(3))
	fails(t, "no tenant named", "", "garmin", "reload", "nobody", in(-2))
	fails(t, "anna has no Garmin key", "", "garmin", "reload", "anna", in(-2))
	t.Setenv("VITALSINK_GARMIN_SECRET", "")
	fails(t, "VITALSINK_GARMIN_SECRET is not set", "", "garmin", "connect", "anna")
}

// spec: garmin-sync/Private key entry
func TestGarminKeyIsNotShownOnTheTerminal(t *testing.T) {
	setupGarmin(t)
	master, terminal := openTerminal(t)
	var out bytes.Buffer
	done := make(chan error, 1)
	shown := make(chan string, 1)
	go func() { // what a person would see, the echo of the terminal included
		b := make([]byte, 4096)
		var all []byte
		for {
			n, err := master.Read(b)
			all = append(all, b[:n]...)
			if err != nil || bytes.Contains(all, []byte("2")) {
				shown <- string(all)
				return
			}
		}
	}()
	go func() { done <- cli.Run(t.Context(), []string{"garmin", "connect", "anna"}, terminal, &out) }()
	// The echo has to be off before the key is typed.
	for range 500 {
		if s, err := unix.IoctlGetTermios(int(terminal.Fd()), unix.TCGETS); err == nil && s.Lflag&unix.ECHO == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := master.WriteString(garminKey + "\n"); err != nil {
		t.Fatal(err)
	}
	// Typed ahead, but only shown once the echo is back.
	for range 500 {
		if s, err := unix.IoctlGetTermios(int(terminal.Fd()), unix.TCGETS); err == nil && s.Lflag&unix.ECHO != 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := master.WriteString(time.Now().AddDate(0, 3, 0).Format(time.DateOnly) + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if text := <-shown + out.String(); strings.Contains(text, garminKey) || !strings.Contains(text, "accepted the key") {
		t.Errorf("the terminal shows %d characters, with the key: %v", len(text), strings.Contains(text, garminKey))
	}
}

func openTerminal(t *testing.T) (master, terminal *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no pseudo terminals here")
	}
	t.Cleanup(func() { _ = master.Close() })
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	terminal, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = terminal.Close() })
	return master, terminal
}
