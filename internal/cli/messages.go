package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/adapters"
	"github.com/thereisnotime/vitalsink/internal/config"
	"github.com/thereisnotime/vitalsink/internal/identity"
	"github.com/thereisnotime/vitalsink/internal/ingest"
)

const replayUsage = `  replay <tenant>                          parse stored messages again, limited by
                                           --adapter, --status, --from and --to
`

// replay uses two roles. Only the operator can find a tenant by name, and only the service
// can write readings, one tenant at a time. Allowing the operator to write as well would
// open every tenant's data to change, for good, to save one setting.
func replay(ctx context.Context, cfg config.Config, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	var f ingest.Filter
	fs.StringVar(&f.Adapter, "adapter", "", "")
	fs.StringVar(&f.Status, "status", "", "")
	from, to := fs.String("from", "", ""), fs.String("to", "", "")
	pos, err := parse(fs, args, "[--adapter <name>] [--status stored|parsed|failed] [--from <time>] [--to <time>] <tenant>", 1)
	if err != nil {
		return err
	}
	if f.Status != "" && !slices.Contains([]string{"stored", "parsed", "failed"}, f.Status) {
		return fmt.Errorf("unknown status %q, use stored, parsed or failed", f.Status)
	}
	if f.From, err = parseTime(*from); err != nil {
		return err
	}
	if f.To, err = parseTime(*to); err != nil {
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
	return withDatabase(ctx, "VITALSINK_DATABASE_URL", cfg.AppURL, func(pool *pgxpool.Pool) error {
		in := ingest.Ingester{Pool: pool, Parsers: adapters.Parsers}
		done, err := in.Replay(ctx, tenantID, f)
		// Also after an error, so that the operator knows how far it came.
		if perr := printf(out, "%d parsed, %d failed, %d skipped without a parser\n", done.Parsed, done.Failed, done.Skipped); err == nil {
			err = perr
		}
		return err
	})
}

func parseTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{time.DateOnly, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid time %q, use 2026-01-31 or 2026-01-31T08:00:00Z", s)
}

func printMessages(ctx context.Context, pool *pgxpool.Pool, out io.Writer) error {
	adapters, unknown, err := ingest.Status(ctx, pool)
	if err != nil {
		return err
	}
	rows := [][]string{{"TENANT", "ADAPTER", "LAST MESSAGE", "STORED", "WAITING", "FAILED", "REJECTED ITEMS", "TOO LATE", "SIZE"}}
	for _, a := range adapters {
		rows = append(rows, []string{a.Tenant, a.Adapter, a.LastMessage.UTC().Format(time.RFC3339),
			strconv.Itoa(a.Messages), strconv.Itoa(a.Waiting), strconv.Itoa(a.Failed), strconv.Itoa(a.Rejected), strconv.Itoa(a.Expired), size(a.Bytes)})
	}
	if err := printTable(out, rows); err != nil || len(unknown) == 0 {
		return err
	}
	if err := printf(out, "\n"); err != nil {
		return err
	}
	rows = [][]string{{"TENANT", "ADAPTER", "UNKNOWN TYPE", "COUNT"}}
	for _, u := range unknown {
		rows = append(rows, []string{u.Tenant, u.Adapter, u.Name, strconv.FormatInt(u.Count, 10)})
	}
	return printTable(out, rows)
}

func size(bytes int64) string {
	switch {
	case bytes < 1000:
		return fmt.Sprintf("%d B", bytes)
	case bytes < 1000_000:
		return fmt.Sprintf("%.1f kB", float64(bytes)/1000)
	case bytes < 1000_000_000:
		return fmt.Sprintf("%.1f MB", float64(bytes)/1000_000)
	}
	return fmt.Sprintf("%.1f GB", float64(bytes)/1000_000_000)
}
