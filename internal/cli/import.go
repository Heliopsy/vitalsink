package cli

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/adapters"
	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/imports"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

const importUsage = `  import <tenant> <file>                   bring in old data from an export of Google and others,
                                           see docs/backfill.md. The file - is standard input
`

// importFile uses two roles for the same reason as replay.
func importFile(ctx context.Context, cfg config.Config, args []string, in io.Reader, out io.Writer) error {
	pos, err := parse(flag.NewFlagSet("import", flag.ContinueOnError), args, "<tenant> <file>", 2)
	if err != nil {
		return err
	}
	var tenantID string
	err = withPool(ctx, cfg.AdminURL, func(pool *pgxpool.Pool) error {
		tenantID, err = identity.TenantID(ctx, pool, pos[0])
		return err
	})
	if err != nil {
		return err
	}
	var file *os.File
	if pos[1] == "-" {
		if file, _, err = imports.Spool(cmp.Or(cfg.ImportDir, os.TempDir()), in, math.MaxInt64-1); err != nil {
			return err
		}
		defer func() { _ = os.Remove(file.Name()) }()
	} else if file, err = os.Open(pos[1]); err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	format, fsys, err := imports.Detect(file, info.Size())
	if err != nil {
		return err
	}
	if err := printf(out, "%s, %s\n", format.Title, size(info.Size())); err != nil {
		return err
	}
	return withDatabase(ctx, "VITALSINK_DATABASE_URL", cfg.AppURL, func(pool *pgxpool.Pool) error {
		began, said := time.Now(), time.Now()
		res, err := imports.Run(ctx, &ingest.Ingester{Pool: pool, Parsers: adapters.Parsers}, tenantID, format, fsys, began, 0, func(r imports.Result) error {
			if time.Since(said) < 10*time.Second {
				return nil
			}
			said = time.Now()
			return printf(out, "%d values read so far\n", r.Found)
		})
		if err != nil && !errors.Is(err, imports.ErrDamaged) {
			return fmt.Errorf("stopped after %d values, run the command again to continue: %w", res.Found, err)
		}
		if err := imports.Record(ctx, pool, tenantID, format, info.Size(), began, res, err); err != nil {
			return err
		}
		if perr := printImport(out, res); perr != nil {
			return perr
		}
		return err
	})
}

func printImport(out io.Writer, r imports.Result) error {
	if err := printf(out, "%d values found, %d of them new\n%d impossible and left out\n%d of days that retention has deleted\n",
		r.Found, r.New, r.Rejected, r.Expired); err != nil {
		return err
	}
	if r.FailedParts > 0 {
		if err := printf(out, "%d of %d parts could not be read, their originals are stored\n", r.FailedParts, r.Parts); err != nil {
			return err
		}
	}
	if len(r.NotRead) == 0 {
		return nil
	}
	rows := [][]string{{"NOT READ", "COUNT"}}
	for _, name := range slices.Sorted(maps.Keys(r.NotRead)) {
		rows = append(rows, []string{name, fmt.Sprint(r.NotRead[name])})
	}
	return printTable(out, rows)
}
