// Package cli is the operator's command line.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/thereisnotime/vitalsink/internal/config"
	"github.com/thereisnotime/vitalsink/internal/db"
)

const usage = `usage: vitalsink <command>

commands:
  migrate   create or update the database schema
` + operatorUsage

// Run executes one command.
func Run(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		_, err := fmt.Fprint(out, usage)
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	switch args[0] {
	case "migrate":
		if cfg.MigrateURL == "" {
			return errors.New("VITALSINK_MIGRATE_URL is not set")
		}
		return db.Migrate(ctx, cfg.MigrateURL)
	case "tenant", "pair", "device", "status":
		return operate(ctx, cfg.AdminURL, args, in, out)
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}
