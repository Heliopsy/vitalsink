package cli

import (
	"context"
	"errors"
	"flag"
	"io"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/config"
	"github.com/thereisnotime/vitalsink/internal/dashboards"
)

const dashboardsUsage = `
Dashboards:
  dashboards sync                          create or repair the Grafana access of all tenants
  dashboards password <tenant>             set and print a new Grafana password
`

func dashboard(ctx context.Context, cfg config.Config, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: vitalsink dashboards sync|password")
	}
	if cfg.Grafana.URL == "" {
		return errors.New("VITALSINK_GRAFANA_URL is not set")
	}
	fs := flag.NewFlagSet("dashboards "+args[0], flag.ContinueOnError)
	switch args[0] {
	case "sync":
		if _, err := parse(fs, args[1:], "", 0); err != nil {
			return err
		}
		return withPool(ctx, cfg.AdminURL, func(pool *pgxpool.Pool) error {
			if err := dashboards.Sync(ctx, pool, cfg.Grafana); err != nil {
				return err
			}
			return printf(out, "dashboards are up to date\n")
		})
	case "password":
		pos, err := parse(fs, args[1:], "<tenant>", 1)
		if err != nil {
			return err
		}
		password, err := dashboards.SetPassword(ctx, cfg.Grafana, pos[0])
		if err != nil {
			return err
		}
		return printf(out, "%s\nThe user is %s. The password is not shown again, older ones and open sessions have ended.\n", password, pos[0])
	default:
		return unknown("dashboards " + args[0])
	}
}

// syncAfter keeps Grafana in step after a tenant was added or deleted. The tenant itself is
// already saved, so a Grafana that is down only delays the rest.
func syncAfter(ctx context.Context, pool *pgxpool.Pool, g dashboards.Grafana, out io.Writer, done string) error {
	if g.URL == "" {
		return nil
	}
	if err := dashboards.Sync(ctx, pool, g); err != nil {
		return printf(out, "The dashboards are not up to date: %v\nWhen Grafana works again, run: dashboards sync\n", explain("VITALSINK_ADMIN_URL", err))
	}
	return printf(out, "%s", done)
}
