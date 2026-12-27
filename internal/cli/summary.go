package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/summary"
)

const summaryUsage = `
Summaries and sources:
  summary show <tenant>                    show which summaries each metric gets
  summary set <tenant> <metric> <choice>   hourly, daily, both or none
  priority show <tenant> <metric>          show the sources with their ids, best first
  priority set <tenant> <metric> <ids>     best first, separated by commas, or "default"
`

// summaries runs the commands for summary settings and the order of sources.
func summaries(ctx context.Context, url string, args []string, out io.Writer) error {
	name := args[0]
	if len(args) < 2 || args[1] != "show" && args[1] != "set" {
		return fmt.Errorf("usage: vitalsink %s show|set", name)
	}
	name += " " + args[1]
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	args = args[2:]
	switch name {
	case "summary show":
		pos, err := parse(fs, args, "<tenant>", 1)
		if err != nil {
			return err
		}
		return withPool(ctx, url, func(pool *pgxpool.Pool) error { return printSettings(ctx, pool, pos[0], out) })
	case "summary set":
		pos, err := parse(fs, args, "<tenant> <metric> hourly|daily|both|none", 3)
		if err != nil {
			return err
		}
		s := summary.Setting{Metric: pos[1]}
		switch pos[2] {
		case "both":
			s.Hourly, s.Daily = true, true
		case "hourly":
			s.Hourly = true
		case "daily":
			s.Daily = true
		case "none":
		default:
			return fmt.Errorf("unknown setting %q, use hourly, daily, both or none", pos[2])
		}
		return withPool(ctx, url, func(pool *pgxpool.Pool) error {
			if err := summary.Set(ctx, pool, pos[0], s); err != nil {
				return err
			}
			return printf(out, "%s of %s: %s. Existing days follow with the next rebuild.\n", pos[1], pos[0], pos[2])
		})
	case "priority show":
		pos, err := parse(fs, args, "<tenant> <metric>", 2)
		if err != nil {
			return err
		}
		return withPool(ctx, url, func(pool *pgxpool.Pool) error { return printOrder(ctx, pool, pos[0], pos[1], out) })
	default:
		pos, err := parse(fs, args, "<tenant> <metric> <source>,<source>...|default", 3)
		if err != nil {
			return err
		}
		var ids []int64
		if pos[2] != "default" {
			for part := range strings.SplitSeq(pos[2], ",") {
				id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
				if err != nil {
					return errors.New("give source ids like 3,1, see: vitalsink priority show <tenant> <metric>")
				}
				ids = append(ids, id)
			}
		}
		return withPool(ctx, url, func(pool *pgxpool.Pool) error {
			if err := summary.SetOrder(ctx, pool, pos[0], pos[1], ids); err != nil {
				return err
			}
			return printOrder(ctx, pool, pos[0], pos[1], out)
		})
	}
}

func printSettings(ctx context.Context, pool *pgxpool.Pool, tenant string, out io.Writer) error {
	settings, err := summary.Settings(ctx, pool, tenant)
	if err != nil {
		return err
	}
	rows := [][]string{{"METRIC", "SUMMARIES"}}
	for _, s := range settings {
		state := "none"
		switch {
		case s.Hourly && s.Daily:
			state = "both"
		case s.Hourly:
			state = "hourly"
		case s.Daily:
			state = "daily"
		}
		rows = append(rows, []string{s.Metric, state})
	}
	return printTable(out, rows)
}

func printOrder(ctx context.Context, pool *pgxpool.Pool, tenant, metric string, out io.Writer) error {
	sources, err := summary.Order(ctx, pool, tenant, metric)
	if err != nil {
		return err
	}
	// Device and app names come from uploads and must not control the terminal.
	clean := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsPrint(r) {
				return r
			}
			return '?'
		}, s)
	}
	rows := [][]string{{"SOURCE", "RANK", "PROVIDER", "DEVICE", "APP"}}
	for _, s := range sources {
		rank := "default"
		if s.Rank != nil {
			rank = strconv.Itoa(int(*s.Rank))
		}
		rows = append(rows, []string{strconv.FormatInt(s.ID, 10), rank, clean(s.Provider), clean(s.Device), clean(s.App)})
	}
	return printTable(out, rows)
}
