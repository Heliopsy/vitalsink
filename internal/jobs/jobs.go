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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/config"
)

const (
	// Stops a hung job. Longer work has to continue in its next run.
	jobTimeout = time.Hour
	// The advisory lock that proves a job is running, for the job name in %s.
	lockKey = "hashtextextended('vitalsink job ' || %s, 0)"
)

// ErrWaiting means that no job can start now. The status that comes with it is still valid.
var ErrWaiting = errors.New("all jobs are waiting")

var (
	errBusy     = errors.New("the job is still running")
	errLockLost = errors.New("the database connection that guards the job was lost")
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
	// Trigger starts one job of the list soon, instead of at its next time. A job that waits or
	// runs already is not queued twice. ErrWaiting means that the engine cannot do it now.
	Trigger(ctx context.Context, name string) error
	// Status works without Start, so that another process can ask. It may return
	// ErrWaiting together with a list.
	Status(ctx context.Context) ([]Status, error)
}

// New returns the engine that the operator selected, not started.
func New(pool *pgxpool.Pool, cfg config.Config) (Engine, error) {
	switch cfg.JobEngine {
	case "", "river":
		return NewRiver(pool), nil
	case "temporal":
		return NewTemporal(pool, cfg.Temporal)
	default:
		return nil, fmt.Errorf("VITALSINK_JOB_ENGINE: unknown engine %q, use river or temporal", cfg.JobEngine)
	}
}

// guarded runs a job while holding its lock, or returns errBusy. No engine can promise alone
// that a job never runs twice at once: both start it again when they lose sight of it. The
// lock also covers a copy of the service that still uses the other engine.
func guarded(ctx context.Context, pool *pgxpool.Pool, j Job) error {
	// Not from the pool, because a long job would keep that connection from everyone else.
	// Closing it frees the lock, and so does a crash.
	conn, err := pgx.ConnectConfig(ctx, pool.Config().ConnConfig)
	if err != nil {
		return fmt.Errorf("lock job: %w", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = conn.Close(ctx)
	}()
	var free bool
	if err := conn.QueryRow(ctx, fmt.Sprintf("SELECT pg_try_advisory_lock("+lockKey+")", "$1"), j.Name).Scan(&free); err != nil {
		return fmt.Errorf("lock job: %w", err)
	}
	if !free {
		return errBusy
	}

	ctx, cancel := context.WithCancelCause(ctx)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		// Nothing is ever sent, so this returns when the connection breaks or ctx ends.
		_, _ = conn.WaitForNotification(ctx)
		cancel(errLockLost)
	}()
	defer func() {
		cancel(nil)
		<-watched
	}()
	return run(ctx, pool, j)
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

// warnings hides the regular messages of an engine, which come every few seconds.
type warnings struct{ slog.Handler }

func (warnings) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelWarn }

func (w warnings) WithAttrs(a []slog.Attr) slog.Handler { return warnings{w.Handler.WithAttrs(a)} }

func (w warnings) WithGroup(name string) slog.Handler { return warnings{w.Handler.WithGroup(name)} }
