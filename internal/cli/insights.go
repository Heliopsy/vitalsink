package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thereisnotime/vitalsink/internal/insights"
)

const insightsUsage = `
Insights:
  insights show <tenant>                   show which insights are on, and their settings
  insights set <tenant> <insight> on|off   off also removes the results
  insights set <tenant> sleep-target <hours>|default
  insights set <tenant> max-heart-rate <bpm>|unset
                                           workouts have no zones and no load without it
`

func insight(ctx context.Context, url string, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] != "show" && args[0] != "set" {
		return errors.New("usage: vitalsink insights show|set")
	}
	fs := flag.NewFlagSet("insights "+args[0], flag.ContinueOnError)
	if args[0] == "show" {
		pos, err := parse(fs, args[1:], "<tenant>", 1)
		if err != nil {
			return err
		}
		return withPool(ctx, url, func(pool *pgxpool.Pool) error { return printInsights(ctx, pool, pos[0], out) })
	}
	pos, err := parse(fs, args[1:], "<tenant> <insight>|sleep-target|max-heart-rate <value>", 3)
	if err != nil {
		return err
	}
	tenant, name, value := pos[0], pos[1], pos[2]
	var apply func(*pgxpool.Pool) error
	switch name {
	case "sleep-target":
		var minutes *int
		if value != "default" {
			hours, err := strconv.ParseFloat(value, 64)
			m := int(math.Round(hours * 60))
			if err != nil || !(hours >= insights.MinSleepTarget/60 && hours <= insights.MaxSleepTarget/60) {
				return fmt.Errorf("invalid sleep target %q, use %d to %d hours, for example 7.5, or default",
					value, insights.MinSleepTarget/60, insights.MaxSleepTarget/60)
			}
			minutes = &m
		}
		apply = func(pool *pgxpool.Pool) error { return insights.SetSleepTarget(ctx, pool, tenant, minutes) }
	case "max-heart-rate":
		var bpm *int
		if value != "unset" {
			n, err := strconv.Atoi(value)
			if err != nil || n < insights.MinHeartRate || n > insights.MaxHeartRate {
				return fmt.Errorf("invalid heart rate %q, use %d to %d, or unset", value, insights.MinHeartRate, insights.MaxHeartRate)
			}
			bpm = &n
		}
		apply = func(pool *pgxpool.Pool) error { return insights.SetMaxHeartRate(ctx, pool, tenant, bpm) }
	default:
		if value != "on" && value != "off" {
			return fmt.Errorf("unknown setting %q, use on or off", value)
		}
		apply = func(pool *pgxpool.Pool) error { return insights.Turn(ctx, pool, tenant, name, value == "on") }
	}
	return withPool(ctx, url, func(pool *pgxpool.Pool) error {
		if err := apply(pool); err != nil {
			return err
		}
		if value == "off" {
			return printf(out, "%s of %s: off. Its results are removed.\n", name, tenant)
		}
		return printf(out, "%s of %s: %s. Results follow with the next run, within a few minutes.\n", name, tenant, value)
	})
}

func printInsights(ctx context.Context, pool *pgxpool.Pool, tenant string, out io.Writer) error {
	s, err := insights.Show(ctx, pool, tenant)
	if err != nil {
		return err
	}
	rows := [][]string{{"INSIGHT", "STATE", "RESULTS", "LAST DAY"}}
	for _, i := range s.Insights {
		state, last := "off", "-"
		if i.On {
			state = "on"
		}
		if i.Last != nil {
			last = i.Last.Format(time.DateOnly)
		}
		rows = append(rows, []string{i.Name, state, strconv.FormatInt(i.Results, 10), last})
	}
	target, rate := float64(insights.DefaultSleepTarget), "not set, so workouts have no zones and no load"
	if s.SleepTarget != nil {
		target = float64(*s.SleepTarget)
	}
	if s.MaxHeartRate != nil {
		rate = strconv.Itoa(*s.MaxHeartRate) + " bpm"
	}
	if err := printTable(out, rows); err != nil {
		return err
	}
	return printf(out, "\nsleep-target: %s hours\nmax-heart-rate: %s\n", strconv.FormatFloat(math.Round(target/60*100)/100, 'f', -1, 64), rate)
}
