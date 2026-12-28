// Package cli is the operator's command line.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime/debug"

	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/server"
)

const usage = `usage: vitalsink <command>

` + operatorUsage + replayUsage + importUsage + summaryUsage + insightsUsage + retentionUsage + garminUsage + dashboardsUsage + webUsage + `
Server:
  migrate                                  create or update the database schema
  serve                                    run the server
  health                                   check that the server on this machine is ready

Other:
  help                                     show this text
  version                                  show the version
`

// Run executes one command.
func Run(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return printf(out, "%s", usage)
	}
	// These have to work without any settings.
	switch args[0] {
	case "help", "-h", "--help":
		return printf(out, "%s", usage)
	case "version", "--version":
		return printVersion(out)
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
		return operate(ctx, cfg, args, in, out)
	case "replay":
		return replay(ctx, cfg, args[1:], out)
	case "import":
		return importFile(ctx, cfg, args[1:], in, out)
	case "summary", "priority":
		return summaries(ctx, cfg.AdminURL, args, out)
	case "insights":
		return insight(ctx, cfg.AdminURL, args[1:], out)
	case "retention":
		return retain(ctx, cfg.AdminURL, args[1:], in, out)
	case "web":
		return webAccess(ctx, cfg.AdminURL, args[1:], out)
	case "dashboards":
		return dashboard(ctx, cfg, args[1:], out)
	case "garmin":
		return connections(ctx, cfg, args[1:], in, out)
	case "serve":
		if cfg.AppURL == "" {
			return errors.New("VITALSINK_DATABASE_URL is not set")
		}
		return server.Run(ctx, cfg)
	case "health":
		return server.Healthy(ctx, cfg.Listen)
	default:
		return unknown(args[0])
	}
}

func unknown(command string) error {
	return fmt.Errorf("unknown command %q, see: vitalsink help", command)
}

// printVersion shows what Go recorded. Builds without the git history, like the image, say "(devel)".
func printVersion(out io.Writer) error {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return errors.New("this build has no version information")
	}
	return printf(out, "vitalsink %s %s\n", info.Main.Version, info.GoVersion)
}
