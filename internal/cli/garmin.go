package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/term"

	"github.com/heliopsy/vitalsink/internal/adapters"
	"github.com/heliopsy/vitalsink/internal/adapters/garmin"
	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

const garminUsage = `
Garmin:
  garmin connect <tenant>                  enter or replace a person's key. It is asked for
                                           without showing it, or read with --key-file <file>.
                                           --expires <date> is the end chosen in Garmin Connect
  garmin disconnect <tenant>               forget the key and stop fetching. The data stays
  garmin reload <tenant> <day> [<last day>]
                                           ask Garmin to bring back the pulse over the day,
                                           which it puts away for older days
`

const maxKeyFile = 16 << 10

func connections(ctx context.Context, cfg config.Config, args []string, in io.Reader, out io.Writer) error {
	if len(args) > 0 && args[0] == "reload" {
		return reload(ctx, cfg, args[1:], out)
	}
	if len(args) == 0 || args[0] != "connect" && args[0] != "disconnect" {
		return errors.New("usage: vitalsink garmin connect|disconnect|reload")
	}
	fs := flag.NewFlagSet("garmin "+args[0], flag.ContinueOnError)
	if args[0] == "disconnect" {
		pos, err := parse(fs, args[1:], "<tenant>", 1)
		if err != nil {
			return err
		}
		return withPool(ctx, cfg.AdminURL, func(pool *pgxpool.Pool) error {
			if err := garmin.Disconnect(ctx, pool, pos[0]); err != nil {
				return err
			}
			return printf(out, "Forgot the Garmin key of %s. The data stays.\nDelete the key in Garmin Connect too.\n", pos[0])
		})
	}
	file, until := fs.String("key-file", "", ""), fs.String("expires", "", "")
	pos, err := parse(fs, args[1:], "[--key-file <file>] [--expires <date>] <tenant>", 1)
	if err != nil {
		return err
	}
	if cfg.GarminSecret == "" {
		return errors.New("VITALSINK_GARMIN_SECRET is not set")
	}
	box, err := garmin.NewBox(cfg.GarminSecret)
	if err != nil {
		return err
	}
	if *file != "" && *until == "" {
		return errors.New("--key-file also needs --expires <date>, for example 2027-01-31")
	}
	// Before the prompt, so that nobody enters a key for nothing.
	var expires time.Time
	if *until != "" {
		if expires, err = parseDay(*until); err != nil {
			return err
		}
	}
	return withPool(ctx, cfg.AdminURL, func(pool *pgxpool.Pool) error {
		key, err := readKey(ctx, *file, in, out)
		if err != nil {
			return err
		}
		if *until == "" {
			if err := printf(out, "Last day of the key, as chosen in Garmin Connect (like 2027-01-31): "); err != nil {
				return err
			}
			day, err := readLine(ctx, in)
			if err != nil {
				return errors.New("cancelled, the key was not stored")
			}
			if expires, err = parseDay(day); err != nil {
				return err
			}
		}
		replaced, err := garmin.Connect(ctx, pool, box, pos[0], key, expires)
		if err != nil {
			return err
		}
		if replaced {
			return printf(out, "Garmin accepted the key. It replaces the old one of %s.\nThe sync continues within 5 minutes.\n", pos[0])
		}
		return printf(out, "Garmin accepted the key of %s.\nThe last days arrive within 5 minutes, the history follows.\n", pos[0])
	})
}

// reload uses two roles for the same reason as replay.
func reload(ctx context.Context, cfg config.Config, args []string, out io.Writer) error {
	if len(args) != 2 && len(args) != 3 {
		return errors.New("usage: vitalsink garmin reload <tenant> <day> [<last day>]")
	}
	first, err := time.Parse(time.DateOnly, args[1])
	last := first
	if err == nil && len(args) == 3 {
		last, err = time.Parse(time.DateOnly, args[2])
	}
	if err != nil || last.Before(first) || last.After(time.Now()) {
		return errors.New("invalid days, use past days like 2026-01-30 2026-01-31, the first one first")
	}
	if cfg.GarminSecret == "" {
		return errors.New("VITALSINK_GARMIN_SECRET is not set")
	}
	box, err := garmin.NewBox(cfg.GarminSecret)
	if err != nil {
		return err
	}
	var tenantID string
	err = withPool(ctx, cfg.AdminURL, func(pool *pgxpool.Pool) error {
		tenantID, err = identity.TenantID(ctx, pool, args[0])
		return err
	})
	if err != nil {
		return err
	}
	return withDatabase(ctx, "VITALSINK_DATABASE_URL", cfg.AppURL, func(pool *pgxpool.Pool) error {
		r, err := garmin.New(&ingest.Ingester{Pool: pool, Parsers: adapters.Parsers}, box).Reload(ctx, tenantID, first, last)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%s has no Garmin key", args[0])
		}
		// Also after an error, so that the operator knows how far it came.
		if perr := printf(out, "%d days had their pulse already, %d asked for, %d of them came back\n", r.Had, r.Asked, r.Came); err == nil {
			err = perr
		}
		return err
	})
}

func parseDay(s string) (time.Time, error) {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return t, errors.New("invalid date for the end of the key, use a form like 2027-01-31")
	}
	return t, nil
}

func readKey(ctx context.Context, file string, in io.Reader, out io.Writer) (string, error) {
	if file != "" {
		r := in
		if file != "-" {
			f, err := os.Open(file) //nolint:gosec // the operator chooses the file
			if err != nil {
				return "", errors.New("cannot read the key file")
			}
			defer func() { _ = f.Close() }()
			r = f
		}
		b, err := io.ReadAll(io.LimitReader(r, maxKeyFile))
		if err != nil {
			return "", errors.New("cannot read the key file")
		}
		return string(b), nil
	}
	f, ok := in.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return "", errors.New("there is no terminal to ask for the key, use --key-file")
	}
	if err := printf(out, "Garmin key (not shown while you type or paste): "); err != nil {
		return "", err
	}
	fd := int(f.Fd())
	before, err := term.GetState(fd)
	if err != nil {
		return "", errors.New("cannot hide the key on this terminal, use --key-file")
	}
	type result struct {
		key []byte
		err error
	}
	done := make(chan result, 1)
	go func() {
		key, err := term.ReadPassword(fd)
		done <- result{key, err}
	}()
	select {
	case r := <-done:
		_ = printf(out, "\n")
		if r.err != nil {
			return "", errors.New("cancelled, no key was stored")
		}
		return string(r.key), nil
	case <-ctx.Done():
		_ = term.Restore(fd, before) // or the shell would stay without an echo
		_ = printf(out, "\n")
		return "", errors.New("cancelled, no key was stored")
	}
}

// printGarmin shows nothing if nobody uses Garmin.
func printGarmin(ctx context.Context, pool *pgxpool.Pool, out io.Writer) error {
	list, err := garmin.Accounts(ctx, pool)
	if err != nil || len(list) == 0 {
		return err
	}
	rows := [][]string{{"GARMIN", "STATE", "KEY ENDS", "LAST SUCCESS", "LAST ERROR", "ERROR", "HISTORY"}}
	var warnings string
	for _, a := range list {
		state, history, code := "active", "from "+a.ImportedFrom.Format(time.DateOnly)+", going on", a.LastError
		if a.Paused {
			state = "paused"
		}
		if a.ImportDone {
			history = "complete, other kinds going on"
			if a.MoreDone {
				history = "complete"
			}
		}
		if code == "" {
			code = "-"
		}
		rows = append(rows, []string{a.Tenant, state, a.KeyExpiresAt.UTC().Format(time.DateOnly),
			moment(a.LastSuccessAt), moment(a.LastErrorAt), code, history})
		if len(a.Refused) > 0 {
			warnings += fmt.Sprintf("Garmin does not give %s: %s. That is no fault, and it is asked again every week.\n", a.Tenant, strings.Join(a.Refused, ", "))
		}
		left := time.Until(a.KeyExpiresAt)
		switch {
		case left <= 0:
			warnings += fmt.Sprintf("WARNING: the Garmin key of %s has expired.", a.Tenant)
		case a.Paused:
			warnings += fmt.Sprintf("WARNING: the Garmin key of %s does not work any more.", a.Tenant)
		case left <= garmin.WarnBefore:
			warnings += fmt.Sprintf("WARNING: the Garmin key of %s expires in %d days.", a.Tenant, int(left.Hours()/24)+1)
		default:
			continue
		}
		warnings += fmt.Sprintf(" Create a new one and run: garmin connect %s\n", a.Tenant)
	}
	if err := printTable(out, rows); err != nil {
		return err
	}
	return printf(out, "%s\n", warnings)
}
