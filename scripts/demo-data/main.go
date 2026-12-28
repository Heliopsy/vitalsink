// Command demo-data fills a new tenant "demo" of the running installation with invented
// data. It goes the way of any other script: pairing code, token, public upload format.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"time"
	_ "time/tzdata" // the machine may have no time zones

	"github.com/thereisnotime/vitalsink/internal/demo"
)

const (
	tenant   = "demo"
	zone     = "Europe/Berlin"
	howToEnd = "Delete it with all its data: just admin tenant delete " + tenant
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "demo-data:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	address, err := script(ctx, "scripts/compose.sh", "port", "vitalsink", "8080")
	if err != nil || address == "" {
		return errors.New("vitalsink is not running, start it with: just up")
	}
	base := "http://" + address
	// An empty request shows whether the adapter is on, before anything is created.
	status, _, err := post(ctx, base+"/v1/generic/pair", "", []byte("{}"))
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		return errors.New("the generic adapter is off. Add generic to VITALSINK_ADAPTERS in .env, for example VITALSINK_ADAPTERS=generic, and run: just up")
	}

	tenants, err := script(ctx, "scripts/admin.sh", "tenant", "list")
	if err != nil {
		return err
	}
	for line := range strings.Lines(tenants) {
		if name, _, _ := strings.Cut(line, " "); name == tenant {
			return errors.New("a tenant named " + tenant + " exists already, nothing was changed. " + howToEnd)
		}
	}
	if _, err := script(ctx, "scripts/admin.sh", "tenant", "add", "--time-zone", zone, tenant); err != nil {
		return err
	}
	if err := fill(ctx, base); err != nil {
		return fmt.Errorf("%w\nThe demo data is incomplete. %s", err, howToEnd)
	}
	fmt.Println("done. The summaries follow within a few minutes, see: just admin status")
	fmt.Println(howToEnd)
	return nil
}

func fill(ctx context.Context, base string) error {
	tokens := map[string]string{}
	for _, source := range []string{demo.Watch, demo.Phone} {
		out, err := script(ctx, "scripts/admin.sh", "pair", tenant, "generic", source)
		if err != nil {
			return err
		}
		code, _, _ := strings.Cut(out, "\n")
		request, err := json.Marshal(map[string]string{"code": code})
		if err != nil {
			return err
		}
		status, answer, err := post(ctx, base+"/v1/generic/pair", "", request)
		if err != nil {
			return err
		}
		var paired struct{ Token string }
		if status != http.StatusOK || json.Unmarshal(answer, &paired) != nil {
			return fmt.Errorf("pairing failed with status %d", status)
		}
		tokens[source] = paired.Token
	}

	loc, err := time.LoadLocation(zone)
	if err != nil {
		return err
	}
	// Today is not over, so the data ends yesterday.
	messages, err := demo.Messages(time.Now().In(loc).AddDate(0, 0, -1))
	if err != nil {
		return err
	}
	for i, m := range messages {
		status, answer, err := post(ctx, base+"/v1/generic/upload", tokens[m.Source], m.Body)
		if err != nil {
			return err
		}
		if status != http.StatusOK {
			return fmt.Errorf("message %d was refused with status %d: %s", i+1, status, bytes.TrimSpace(answer))
		}
		if (i+1)%50 == 0 || i+1 == len(messages) {
			fmt.Printf("sent %d of %d messages\n", i+1, len(messages))
		}
	}
	return nil
}

func script(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // our own scripts with fixed arguments
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", name, args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}

func post(ctx context.Context, url, token string, body []byte) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = res.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	return res.StatusCode, answer, err
}
