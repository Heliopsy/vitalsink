// Package jobs runs background work on a schedule.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Job is work that repeats. Run must be safe to repeat, look for its own work in our
// tables and return soon after ctx ends. Its errors are logged and stored, so they
// must not contain health values, tokens or keys.
type Job struct {
	Name  string // at least two letters, digits, - or _. Changing it starts a new history
	Every time.Duration
	Run   func(context.Context) error
}

// Status is what the operator sees of one job. A time is nil if it never happened.
type Status struct {
	Name          string
	LastSuccessAt *time.Time
	LastErrorAt   *time.Time
	Waiting       bool // due, or waiting for a retry
}

// Engine decides when jobs start. Exactly one engine is active.
type Engine interface {
	// Start schedules the jobs and returns. Each job runs soon after the start, then
	// at its interval, and never twice at once, also with several copies of the service.
	Start(ctx context.Context, list []Job) error
	// Stop cancels running jobs, which run again later, and waits for them until ctx ends.
	Stop(ctx context.Context) error
	// Status works without Start, so that another process can ask.
	Status(ctx context.Context) ([]Status, error)
}

// run runs a job once and records the outcome. A panic becomes an error.
func run(ctx context.Context, pool *pgxpool.Pool, j Job) (err error) {
	defer func() {
		if r := recover(); r != nil {
			// The value could contain health data, so only its type and the place are kept.
			err = fmt.Errorf("panic with %T at %s", r, panicSite())
		}
		if err != nil && errors.Is(ctx.Err(), context.Canceled) {
			err = context.Cause(ctx) // stopped, which is not a failure of the job
			return
		}
		record(ctx, pool, j.Name, err == nil)
	}()
	return j.Run(ctx)
}

// panicSite lists the innermost functions of a panic. It has no arguments, unlike debug.Stack.
func panicSite() string {
	pc := make([]uintptr, 5)
	frames := runtime.CallersFrames(pc[:runtime.Callers(4, pc)]) // skips this file and gopanic
	var b strings.Builder
	for more := true; more; {
		var f runtime.Frame
		f, more = frames.Next()
		fmt.Fprintf(&b, "%s:%d ", f.Function, f.Line)
	}
	return strings.TrimSpace(b.String())
}

func record(ctx context.Context, pool *pgxpool.Pool, name string, success bool) {
	// The job may have used up its time.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_, err := pool.Exec(ctx, `
		INSERT INTO job_state AS s (name, last_success_at, last_error_at)
		VALUES ($1, CASE WHEN $2 THEN now() END, CASE WHEN NOT $2 THEN now() END)
		ON CONFLICT (name) DO UPDATE SET
			last_success_at = coalesce(excluded.last_success_at, s.last_success_at),
			last_error_at = coalesce(excluded.last_error_at, s.last_error_at)`, name, success)
	if err != nil {
		slog.Warn("job result not recorded", "job", name, "error", err)
	}
}
