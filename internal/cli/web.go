package cli

import (
	"context"
	"errors"
	"flag"
	"io"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/web"
)

const webUsage = `
Web app:
  web password <tenant>                    set and print a new password for the web app
  web admin <tenant> on|off                decide who may add people in the web app
`

func webAccess(ctx context.Context, url string, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: vitalsink web password|admin")
	}
	fs := flag.NewFlagSet("web "+args[0], flag.ContinueOnError)
	switch args[0] {
	case "password":
		pos, err := parse(fs, args[1:], "<tenant>", 1)
		if err != nil {
			return err
		}
		return withPool(ctx, url, func(pool *pgxpool.Pool) error {
			password, err := web.SetPassword(ctx, pool, pos[0])
			if err != nil {
				return err
			}
			return printf(out, "%s\nThe name is %s. The password is not shown again, the old one and open sessions have ended.\n", password, pos[0])
		})
	case "admin":
		pos, err := parse(fs, args[1:], "<tenant> on|off", 2)
		if err != nil {
			return err
		}
		if pos[1] != "on" && pos[1] != "off" {
			return errors.New("usage: vitalsink web admin <tenant> on|off")
		}
		return withPool(ctx, url, func(pool *pgxpool.Pool) error {
			if err := web.SetAdmin(ctx, pool, pos[0], pos[1] == "on"); err != nil {
				return err
			}
			return printf(out, "administrator %s: %s\n", pos[0], pos[1])
		})
	default:
		return unknown("web " + args[0])
	}
}
