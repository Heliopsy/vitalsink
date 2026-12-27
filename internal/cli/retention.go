package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/retention"
)

const retentionUsage = `
Deleting old data, off by default:
  retention show <tenant>                  show the periods and what is due now
  retention set <tenant>                   change --originals or --readings, in days or "off".
                                           Asks for the tenant name, or takes --confirm <name>
`

func retain(ctx context.Context, url string, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 || args[0] != "show" && args[0] != "set" {
		return errors.New("usage: vitalsink retention show|set")
	}
	fs := flag.NewFlagSet("retention "+args[0], flag.ContinueOnError)
	if args[0] == "show" {
		pos, err := parse(fs, args[1:], "<tenant>", 1)
		if err != nil {
			return err
		}
		return withPool(ctx, url, func(pool *pgxpool.Pool) error {
			p, err := retention.Get(ctx, pool, pos[0])
			if err != nil {
				return err
			}
			return printDue(ctx, pool, pos[0], p, out)
		})
	}
	originals, readings, confirm := fs.String("originals", "", ""), fs.String("readings", "", ""), fs.String("confirm", "", "")
	const usage = "[--originals <days>|off] [--readings <days>|off] [--confirm <name>] <tenant>"
	pos, err := parse(fs, args[1:], usage, 1)
	if err != nil {
		return err
	}
	if *originals == "" && *readings == "" {
		return errors.New("usage: vitalsink retention set " + usage)
	}
	return withPool(ctx, url, func(pool *pgxpool.Pool) error {
		old, err := retention.Get(ctx, pool, pos[0])
		if err != nil {
			return err
		}
		p := old
		if p.Originals, err = period(*originals, old.Originals); err != nil {
			return err
		}
		if p.Readings, err = period(*readings, old.Readings); err != nil {
			return err
		}
		return setRetention(ctx, pool, pos[0], old, p, *confirm, in, out)
	})
}

// period reads a number of days. Nothing keeps the old period.
func period(s string, old *int) (*int, error) {
	switch s {
	case "":
		return old, nil
	case "off":
		return nil, nil
	}
	days, err := strconv.Atoi(s)
	if err != nil || days < retention.MinDays || days > retention.MaxDays {
		return nil, fmt.Errorf("invalid period %q, use %d to %d days, or off", s, retention.MinDays, retention.MaxDays)
	}
	return &days, nil
}

func setRetention(ctx context.Context, pool *pgxpool.Pool, tenant string, old, p retention.Policy, confirm string, in io.Reader, out io.Writer) error {
	shorter := func(days, before *int) bool { return days != nil && (before == nil || *days < *before) }
	moreOriginals, moreReadings := shorter(p.Originals, old.Originals), shorter(p.Readings, old.Readings)
	if moreOriginals || moreReadings {
		if err := printDue(ctx, pool, tenant, p, out); err != nil {
			return err
		}
		text := "\nFrom now on, this and everything that gets as old is deleted for good.\n"
		if moreOriginals {
			text += "Deleted originals can no longer be replayed, so a better parser cannot read them again.\n"
		}
		if moreReadings {
			text += "Readings go one day at a time, once the day is summarised and has not changed for 7 days.\n" +
				"Its summaries stay and never change again. Later readings for that day are left out.\n"
		}
		if err := printf(out, "%s", text); err != nil {
			return err
		}
		if err := confirmName(ctx, in, out, tenant, confirm, "nothing was changed"); err != nil {
			return err
		}
	}
	if err := retention.Set(ctx, pool, tenant, p); err != nil {
		return err
	}
	if err := printf(out, "%s keeps originals %s and readings %s.\n", tenant, keep(p.Originals), keep(p.Readings)); err != nil {
		return err
	}
	if shorter(old.Originals, p.Originals) || shorter(old.Readings, p.Readings) {
		return printf(out, "Data that was already deleted does not come back.\n")
	}
	return nil
}

func keep(days *int) string {
	if days == nil {
		return "forever"
	}
	return strconv.Itoa(*days) + " days"
}

func printDue(ctx context.Context, pool *pgxpool.Pool, tenant string, p retention.Policy, out io.Writer) error {
	v, err := retention.Look(ctx, pool, tenant, p)
	if err != nil {
		return err
	}
	date := func(t *time.Time) string {
		if t == nil {
			return "-"
		}
		return t.Format(time.DateOnly)
	}
	rows := [][]string{{"DATA", "KEEP", "DUE NOW", "FIRST DAY", "LAST DAY"}}
	rows = append(rows, []string{"originals", keep(p.Originals), strconv.FormatInt(v.Originals.Count, 10), date(v.Originals.From), date(v.Originals.To)},
		[]string{"readings", keep(p.Readings), strconv.FormatInt(v.Readings.Count, 10), date(v.Readings.From), date(v.Readings.To)})
	if err := printTable(out, rows); err != nil {
		return err
	}
	var notes strings.Builder
	for _, n := range []struct {
		count int64
		text  string
	}{
		{v.OnlyCopy, "waiting or failed originals of that age stay. They may be the only copy."},
		{v.Unread, "of the originals due contain items that vitalsink could not use. Nothing else has them."},
		{v.NoSummary, "readings of that age stay, because their metric has no summaries."},
	} {
		if n.count > 0 {
			_, _ = fmt.Fprintf(&notes, "%d %s\n", n.count, n.text)
		}
	}
	return printf(out, "%s", notes.String())
}

// printKept shows nothing if everything due was deleted.
func printKept(ctx context.Context, pool *pgxpool.Pool, out io.Writer) error {
	list, err := retention.Status(ctx, pool)
	if err != nil || len(list) == 0 {
		return err
	}
	rows := [][]string{{"TENANT", "OLD READINGS KEPT", "SOURCE", "DAYS", "READINGS", "FIRST DAY", "LAST DAY", "REASON"}}
	for _, k := range list {
		rows = append(rows, []string{k.Tenant, k.Metric, strconv.FormatInt(k.Source, 10), strconv.FormatInt(k.Days, 10),
			strconv.FormatInt(k.Readings, 10), k.From.Format(time.DateOnly), k.To.Format(time.DateOnly), k.Reason})
	}
	if err := printf(out, "\n"); err != nil {
		return err
	}
	return printTable(out, rows)
}
