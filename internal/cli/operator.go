package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/config"
	"github.com/thereisnotime/vitalsink/internal/export"
	"github.com/thereisnotime/vitalsink/internal/identity"
	"github.com/thereisnotime/vitalsink/internal/jobs"
)

const operatorUsage = `People and devices:
  tenant add [--time-zone <zone>] <name>   add a person, the default zone is UTC
  tenant list                              show names and time zones
  tenant export <name>                     print all data of a person as JSON lines
  tenant delete [--confirm <name>] <name>  delete a person with all devices and data
  pair [--url <https address>] <tenant> <adapter> <label>
                                           print a pairing code for a device. With the address
                                           the phone apps also get a link and a QR code
  device list                              show all devices with their ids
  device revoke <id>                       block a device for good
  status                                   show tenants, devices, messages, jobs and backups
`

// operate runs the commands that use the operator role.
func operate(ctx context.Context, cfg config.Config, args []string, in io.Reader, out io.Writer) error {
	url, name := cfg.AdminURL, args[0]
	args = args[1:]
	if (name == "tenant" || name == "device") && len(args) > 0 {
		name += " " + args[0]
		args = args[1:]
	}
	switch name {
	case "tenant add":
		fs := flag.NewFlagSet(name, flag.ContinueOnError)
		zone := fs.String("time-zone", "UTC", "")
		pos, err := parse(fs, args, "[--time-zone <zone>] <name>", 1)
		if err != nil {
			return err
		}
		return withPool(ctx, url, func(pool *pgxpool.Pool) error {
			if err := identity.CreateTenant(ctx, pool, pos[0], *zone); err != nil {
				return err
			}
			if err := printf(out, "added tenant %s, time zone %s\n", pos[0], *zone); err != nil {
				return err
			}
			return syncAfter(ctx, pool, cfg.Grafana, out, "The dashboards are ready. For the password, run: dashboards password "+pos[0]+"\n")
		})
	case "tenant list":
		if _, err := parse(flag.NewFlagSet(name, flag.ContinueOnError), args, "", 0); err != nil {
			return err
		}
		return withPool(ctx, url, func(pool *pgxpool.Pool) error { return printTenants(ctx, pool, out) })
	case "tenant export":
		pos, err := parse(flag.NewFlagSet(name, flag.ContinueOnError), args, "<name>", 1)
		if err != nil {
			return err
		}
		return withPool(ctx, url, func(pool *pgxpool.Pool) error { return export.Write(ctx, pool, pos[0], out) })
	case "tenant delete":
		fs := flag.NewFlagSet(name, flag.ContinueOnError)
		confirm := fs.String("confirm", "", "")
		pos, err := parse(fs, args, "[--confirm <name>] <name>", 1)
		if err != nil {
			return err
		}
		return deleteTenant(ctx, cfg, pos[0], *confirm, in, out)
	case "pair":
		fs := flag.NewFlagSet(name, flag.ContinueOnError)
		address := fs.String("url", "", "")
		pos, err := parse(fs, args, "[--url <https address>] <tenant> <adapter> <label>", 3)
		if err != nil {
			return err
		}
		if *address != "" {
			// Before the code exists, because it is shown only once.
			if _, _, err := pairingLink(*address, pos[1], "", pos[2]); err != nil {
				return err
			}
		}
		return withPool(ctx, url, func(pool *pgxpool.Pool) error {
			code, err := identity.CreateCode(ctx, pool, pos[0], pos[1], pos[2])
			if err != nil {
				return err
			}
			err = printf(out, "%s\nWorks once, within %d minutes. It is not shown again.\n",
				code, int(identity.CodeLifetime.Minutes()))
			if err != nil || *address == "" {
				return err
			}
			link, qr, err := pairingLink(*address, pos[1], code, pos[2])
			if err != nil {
				return err
			}
			return printf(out, "\nScan this with the phone, or open the link on it. Both contain the code.\n\n%s\n%s\n", qr, link)
		})
	case "device list":
		if _, err := parse(flag.NewFlagSet(name, flag.ContinueOnError), args, "", 0); err != nil {
			return err
		}
		return withPool(ctx, url, func(pool *pgxpool.Pool) error { return printDevices(ctx, pool, out) })
	case "device revoke":
		pos, err := parse(flag.NewFlagSet(name, flag.ContinueOnError), args, "<id>", 1)
		if err != nil {
			return err
		}
		return withPool(ctx, url, func(pool *pgxpool.Pool) error {
			if err := identity.RevokeDevice(ctx, pool, pos[0]); err != nil {
				return err
			}
			return printf(out, "revoked device %s\n", pos[0])
		})
	case "status":
		if _, err := parse(flag.NewFlagSet(name, flag.ContinueOnError), args, "", 0); err != nil {
			return err
		}
		return withPool(ctx, url, func(pool *pgxpool.Pool) error {
			if err := printTenants(ctx, pool, out); err != nil {
				return err
			}
			if err := printf(out, "\n"); err != nil {
				return err
			}
			if err := printDevices(ctx, pool, out); err != nil {
				return err
			}
			if err := printf(out, "\n"); err != nil {
				return err
			}
			if err := printGarmin(ctx, pool, out); err != nil {
				return err
			}
			if err := printMessages(ctx, pool, out); err != nil {
				return err
			}
			if err := printf(out, "\n"); err != nil {
				return err
			}
			if err := printJobs(ctx, cfg, pool, out); err != nil {
				return err
			}
			if err := printKept(ctx, pool, out); err != nil {
				return err
			}
			if err := printf(out, "\n"); err != nil {
				return err
			}
			return printBackup(ctx, pool, out)
		})
	case "tenant":
		return errors.New("usage: vitalsink tenant add|list|export|delete")
	case "device":
		return errors.New("usage: vitalsink device list|revoke")
	default:
		return unknown(name)
	}
}

func deleteTenant(ctx context.Context, cfg config.Config, name, confirm string, in io.Reader, out io.Writer) error {
	if confirm == "" {
		if err := printf(out, "This deletes tenant %s with all its devices and data.\n", name); err != nil {
			return err
		}
	}
	if err := confirmName(ctx, in, out, name, confirm, "nothing was deleted"); err != nil {
		return err
	}
	return withPool(ctx, cfg.AdminURL, func(pool *pgxpool.Pool) error {
		if err := identity.DeleteTenant(ctx, pool, name); err != nil {
			return err
		}
		if err := printf(out, "deleted tenant %s\nOlder backups still contain its data until they expire.\n", name); err != nil {
			return err
		}
		return syncAfter(ctx, pool, cfg.Grafana, out, "")
	})
}

// confirmName asks for the name unless a script gave it already.
func confirmName(ctx context.Context, in io.Reader, out io.Writer, name, given, otherwise string) error {
	if given == "" {
		if err := printf(out, "Type the tenant name to confirm: "); err != nil {
			return err
		}
		var err error
		if given, err = readLine(ctx, in); err != nil {
			return errors.New("cancelled, " + otherwise)
		}
	}
	if given != name {
		return errors.New("the name does not match, " + otherwise)
	}
	return nil
}

// readLine gives up when ctx ends. Otherwise Ctrl-C would do nothing at the prompt.
func readLine(ctx context.Context, in io.Reader) (string, error) {
	line := make(chan string, 1)
	go func() {
		s, _ := bufio.NewReader(in).ReadString('\n')
		line <- strings.TrimSpace(s)
	}()
	select {
	case s := <-line:
		return s, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func printTenants(ctx context.Context, pool *pgxpool.Pool, out io.Writer) error {
	tenants, err := identity.ListTenants(ctx, pool)
	if err != nil {
		return err
	}
	rows := [][]string{{"TENANT", "TIME ZONE"}}
	for _, t := range tenants {
		rows = append(rows, []string{t.Name, t.TimeZone})
	}
	return printTable(out, rows)
}

func printDevices(ctx context.Context, pool *pgxpool.Pool, out io.Writer) error {
	devices, err := identity.ListDevices(ctx, pool)
	if err != nil {
		return err
	}
	rows := [][]string{{"DEVICE", "TENANT", "ADAPTER", "LABEL", "STATE", "LAST USED"}}
	for _, d := range devices {
		rows = append(rows, []string{d.ID, d.Tenant, d.Adapter, d.Label, d.State, moment(d.LastUsedAt)})
	}
	return printTable(out, rows)
}

func printJobs(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, out io.Writer) error {
	engine, err := jobs.New(pool, cfg)
	if err != nil {
		return err
	}
	list, waiting := engine.Status(ctx)
	if waiting != nil && !errors.Is(waiting, jobs.ErrWaiting) {
		return waiting
	}
	rows := [][]string{{"JOB", "LAST SUCCESS", "LAST ERROR", "WAITING"}}
	for _, j := range list {
		waiting := "no"
		if j.Waiting {
			waiting = "yes"
		}
		rows = append(rows, []string{j.Name, moment(j.LastSuccessAt), moment(j.LastErrorAt), waiting})
	}
	if err := printTable(out, rows); err != nil || waiting == nil {
		return err
	}
	return printf(out, "%s\n", strings.ReplaceAll(waiting.Error(), "\n", " "))
}

func moment(t *time.Time) string {
	if t == nil {
		return "never"
	}
	return t.UTC().Format(time.RFC3339)
}

func printTable(out io.Writer, rows [][]string) error {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, r := range rows {
		if err := printf(w, "%s\n", strings.Join(r, "\t")); err != nil {
			return err
		}
	}
	return w.Flush()
}

func printf(out io.Writer, format string, args ...any) error {
	_, err := fmt.Fprintf(out, format, args...)
	return err
}

// parse returns exactly n arguments. Unlike flag alone, it accepts flags after them.
func parse(fs *flag.FlagSet, args []string, usage string, n int) ([]string, error) {
	fs.SetOutput(io.Discard)
	var pos []string
	for {
		err := fs.Parse(args)
		if err != nil && !errors.Is(err, flag.ErrHelp) {
			return nil, err
		}
		if err == nil && fs.NArg() > 0 {
			pos = append(pos, fs.Arg(0))
			args = fs.Args()[1:]
			continue
		}
		if err != nil || len(pos) != n {
			return nil, errors.New(strings.TrimSpace("usage: vitalsink " + fs.Name() + " " + usage))
		}
		return pos, nil
	}
}

func withPool(ctx context.Context, url string, fn func(*pgxpool.Pool) error) error {
	return withDatabase(ctx, "VITALSINK_ADMIN_URL", url, fn)
}

// withDatabase opens the database in the named setting.
func withDatabase(ctx context.Context, setting, url string, fn func(*pgxpool.Pool) error) error {
	if url == "" {
		return errors.New(setting + " is not set")
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return errors.New(setting + " is not a valid database URL")
	}
	defer pool.Close()
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		return explain(setting, err)
	}
	return explain(setting, fn(pool))
}

// explain replaces driver errors, which contain parts of the database URL.
func explain(setting string, err error) error {
	var pgErr *pgconn.PgError
	var connErr *pgconn.ConnectError
	var netErr net.Error
	isPg := errors.As(err, &pgErr)
	switch {
	case isPg && strings.HasPrefix(pgErr.Code, "28"):
		return errors.New("the database refused the login in " + setting)
	case errors.As(err, &connErr), errors.As(err, &netErr):
		return errors.New("cannot reach the database, check " + setting)
	case isPg && pgErr.Code == "42P01":
		return errors.New("the database has no schema yet, run: vitalsink migrate")
	case isPg:
		return fmt.Errorf("database error: %s (%s)", pgErr.Message, pgErr.Code)
	}
	return err
}
