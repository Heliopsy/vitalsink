package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
)

const (
	schema = "river"
	// Stops a hung job. Longer work has to continue in its next run.
	jobTimeout = time.Hour
	// How often to look for jobs that a crash left behind, and how old they must be.
	recoverEvery = 10 * time.Second
	// The advisory lock that proves a job is running, for the job name in %s.
	lockKey = "hashtextextended('vitalsink job ' || %s, 0)"
)

var errLockLost = errors.New("the database connection that guards the job was lost")

// River runs jobs from a queue inside PostgreSQL.
type River struct {
	pool   *pgxpool.Pool
	client *river.Client[pgx.Tx]
	cancel context.CancelFunc
}

var _ Engine = (*River)(nil)

// NewRiver returns an engine that is not started.
func NewRiver(pool *pgxpool.Pool) *River { return &River{pool: pool} }

// Start implements Engine.
func (r *River) Start(ctx context.Context, list []Job) error {
	if len(list) == 0 {
		return nil // River refuses to start without jobs
	}
	workers := river.NewWorkers()
	periodic := make([]*river.PeriodicJob, 0, len(list))
	for _, j := range list {
		river.AddWorkerArgs(workers, args{j.Name}, &worker{pool: r.pool, job: j})
		periodic = append(periodic, river.NewPeriodicJob(river.PeriodicInterval(j.Every),
			func() (river.JobArgs, *river.InsertOpts) {
				// While one is waiting or running, no second one is added.
				return args{j.Name}, &river.InsertOpts{UniqueOpts: river.UniqueOpts{ByState: []rivertype.JobState{
					rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning,
					rivertype.JobStateRetryable, rivertype.JobStateScheduled,
				}}}
			},
			// River forgets the schedule when the service stops, so a missed job runs now.
			&river.PeriodicJobOpts{RunOnStart: true}))
	}
	client, err := river.NewClient(riverpgxv5.New(r.pool), &river.Config{
		Schema:       schema,
		Logger:       slog.New(warnings{slog.Default().Handler()}),
		ErrorHandler: failures{},
		Workers:      workers,
		PeriodicJobs: periodic,
		// One slot per job, so a long one never holds up another.
		Queues:     map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: len(list)}},
		JobTimeout: jobTimeout,
		// Listening would occupy one pool connection. Polling once a second is enough here.
		PollOnly: true,
		// Rebuilding an index needs its owner, which the service is not.
		ReindexerIndexNames: []string{},
	})
	if err != nil {
		return fmt.Errorf("set up jobs: %w", err)
	}
	// Only Stop ends the jobs, so that shutdown can wait for them.
	ctx, r.cancel = context.WithCancel(context.WithoutCancel(ctx))
	if err := client.Start(ctx); err != nil {
		r.cancel()
		return fmt.Errorf("start jobs: %w", err)
	}
	r.client = client
	go r.recoverLoop(ctx)
	return nil
}

// Stop implements Engine.
func (r *River) Stop(ctx context.Context) error {
	if r.client == nil {
		return nil
	}
	defer r.cancel()
	if err := r.client.StopAndCancel(ctx); err != nil {
		return fmt.Errorf("stop jobs: %w", err)
	}
	return nil
}

// Status implements Engine.
func (r *River) Status(ctx context.Context) ([]Status, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT coalesce(s.name, w.kind), s.last_success_at, s.last_error_at, w.kind IS NOT NULL
		FROM job_state s
		FULL JOIN (SELECT DISTINCT kind FROM river.river_job
			WHERE state IN ('available', 'pending', 'retryable', 'scheduled')) w ON w.kind = s.name
		ORDER BY 1`)
	if err != nil {
		return nil, fmt.Errorf("read job status: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Status])
	if err != nil {
		return nil, fmt.Errorf("read job status: %w", err)
	}
	return list, nil
}

func (r *River) recoverLoop(ctx context.Context) {
	tick := time.NewTicker(recoverEvery)
	defer tick.Stop()
	for {
		if err := r.recoverLost(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("looking for interrupted jobs failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// recoverLost puts jobs back in the queue that were running when the service or the
// database died. River alone would only do so after jobTimeout, and until then they block
// their own next run. A free lock shows that nobody runs them. In the moment before a
// starting job takes its lock, or after a finished one releases it, this can only cause an
// extra run, never two at once.
func (r *River) recoverLost(ctx context.Context) error {
	tag, err := r.pool.Exec(ctx, fmt.Sprintf(`
		WITH old AS MATERIALIZED (
			SELECT id, kind FROM river.river_job
			WHERE state = 'running' AND attempted_at < now() - $1::interval)
		UPDATE river.river_job j SET state = 'available', attempt = greatest(j.attempt - 1, 0)
		FROM old WHERE j.id = old.id AND j.state = 'running' AND pg_try_advisory_xact_lock(`+lockKey+`)`, "old.kind"),
		recoverEvery)
	if err == nil && tag.RowsAffected() > 0 {
		slog.Info("interrupted jobs will run again", "count", tag.RowsAffected())
	}
	return err
}

// warnings hides River's regular messages, which come every few seconds.
type warnings struct{ slog.Handler }

func (warnings) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelWarn }

// failures logs failed jobs, which River only reports as information.
type failures struct{}

func (failures) HandleError(_ context.Context, j *rivertype.JobRow, err error) *river.ErrorHandlerResult {
	slog.Warn("job failed", "job", j.Kind, "attempt", j.Attempt, "error", err)
	return nil
}

// HandlePanic is for a panic outside run, which turns panics into errors.
func (failures) HandlePanic(_ context.Context, j *rivertype.JobRow, _ any, trace string) *river.ErrorHandlerResult {
	slog.Error("job engine panicked", "job", j.Kind, "trace", trace)
	return nil
}

// args is empty in the database: jobs find their work in our own tables.
type args struct{ name string }

func (a args) Kind() string { return a.name }

type worker struct {
	river.WorkerDefaults[args]
	pool *pgxpool.Pool
	job  Job
}

// NextRetry waits longer after each failure, but never longer than the job's interval.
func (w *worker) NextRetry(j *river.Job[args]) time.Time {
	return time.Now().Add(min(w.job.Every, time.Duration(j.Attempt*j.Attempt)*5*time.Second))
}

// Work holds a lock while the job runs. River's own rule against duplicates is not enough,
// because it gives up on a job that takes too long and starts it again.
func (w *worker) Work(ctx context.Context, _ *river.Job[args]) error {
	// Not from the pool, because a long job would keep that connection from everyone else.
	// Closing it frees the lock, and so does a crash.
	conn, err := pgx.ConnectConfig(ctx, w.pool.Config().ConnConfig)
	if err != nil {
		return fmt.Errorf("lock job: %w", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = conn.Close(ctx)
	}()
	var free bool
	if err := conn.QueryRow(ctx, fmt.Sprintf("SELECT pg_try_advisory_lock("+lockKey+")", "$1"), w.job.Name).Scan(&free); err != nil {
		return fmt.Errorf("lock job: %w", err)
	}
	if !free {
		return river.JobSnooze(time.Second)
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
	return run(ctx, w.pool, w.job)
}
