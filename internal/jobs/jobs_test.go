package jobs

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river/rivertype"

	"github.com/thereisnotime/vitalsink/internal/testdb"
)

// start runs an engine as the service role. Tests that call it get the slow path of
// River too: electing a leader and staggering its start take up to two seconds.
func start(t *testing.T, pool *pgxpool.Pool, list ...Job) *River {
	t.Helper()
	r := NewRiver(pool)
	if err := r.Start(t.Context(), list); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(t, r) })
	return r
}

func stop(t *testing.T, r *River) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := r.Stop(ctx); err != nil {
		t.Error(err)
	}
}

func within(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not within %s: %s", limit, what)
		}
	}
}

func status(t *testing.T, pool *pgxpool.Pool, name string) Status {
	t.Helper()
	list, err := NewRiver(pool).Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		if s.Name == name {
			return s
		}
	}
	return Status{}
}

// spec: operations/Selectable job engine
func TestTwoCopiesNeverRunAJobTwiceAtOnce(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	var running, most, runs atomic.Int32
	// Runs longer than its interval, so there is always a reason to start it again.
	slow := Job{Name: "slow", Every: time.Second, Run: func(ctx context.Context) error {
		most.Store(max(most.Load(), running.Add(1)))
		defer running.Add(-1)
		runs.Add(1)
		select {
		case <-ctx.Done():
		case <-time.After(1500 * time.Millisecond):
		}
		return ctx.Err()
	}}
	a := start(t, testdb.Pool(t, d.AppURL), slow)
	start(t, testdb.Pool(t, d.AppURL), slow)
	within(t, 20*time.Second, "three runs", func() bool { return runs.Load() >= 3 })
	stop(t, a)
	before := runs.Load()
	within(t, 30*time.Second, "the other copy goes on", func() bool { return runs.Load() >= before+2 })
	if most.Load() != 1 {
		t.Errorf("%d runs at once", most.Load())
	}
}

// River starts a job again when it takes too long. The lock has to stop that.
func TestLockStopsASecondRun(t *testing.T) {
	t.Parallel()
	pool := testdb.Pool(t, testdb.New(t).AppURL)
	var runs atomic.Int32
	entered, leave := make(chan struct{}), make(chan struct{})
	w := &worker{pool: pool, job: Job{Name: "work", Every: time.Second, Run: func(context.Context) error {
		runs.Add(1)
		entered <- struct{}{}
		<-leave
		return nil
	}}}
	done := make(chan error, 1)
	go func() { done <- w.Work(t.Context(), nil) }()
	<-entered
	var later *rivertype.JobSnoozeError
	if err := w.Work(t.Context(), nil); !errors.As(err, &later) {
		t.Errorf("second run: got %v", err)
	}
	close(leave)
	if err := <-done; err != nil || runs.Load() != 1 {
		t.Errorf("first run: %v, %d runs", err, runs.Load())
	}
}

func TestLosingTheLockCancelsTheJob(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	entered := make(chan struct{})
	w := &worker{pool: testdb.Pool(t, d.AppURL), job: Job{Name: "work", Run: func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}}}
	done := make(chan error, 1)
	go func() { done <- w.Work(t.Context(), nil) }()
	<-entered
	killConnections(t, d)
	select {
	case err := <-done:
		if !errors.Is(err, errLockLost) {
			t.Errorf("got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the job went on without its lock")
	}
}

func TestFailedJobRetries(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	pool := testdb.Pool(t, d.AppURL)
	var runs atomic.Int32
	// The interval is long, so a second run can only be a retry.
	start(t, pool, Job{Name: "flaky", Every: time.Hour, Run: func(context.Context) error {
		if runs.Add(1) == 1 {
			return errors.New("first try fails")
		}
		return nil
	}})
	within(t, 10*time.Second, "a recorded failure that waits", func() bool {
		s := status(t, pool, "flaky")
		return s.LastErrorAt != nil && s.LastSuccessAt == nil && s.Waiting
	})
	within(t, 20*time.Second, "a successful retry", func() bool {
		s := status(t, pool, "flaky")
		return s.LastSuccessAt != nil && s.LastErrorAt != nil && !s.Waiting
	})
}

func TestPanicIsContained(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	pool := testdb.Pool(t, d.AppURL)
	var other atomic.Int32
	start(t, pool,
		Job{Name: "broken", Every: time.Hour, Run: func(context.Context) error { panic("secret value") }},
		Job{Name: "other", Every: time.Second, Run: func(context.Context) error { other.Add(1); return nil }})
	within(t, 10*time.Second, "a recorded panic", func() bool { return status(t, pool, "broken").LastErrorAt != nil })
	before := other.Load()
	within(t, 10*time.Second, "other jobs go on", func() bool { return other.Load() > before })
	var stored string
	within(t, 5*time.Second, "a stored error", func() bool {
		return testdb.Pool(t, d.OwnerURL).QueryRow(t.Context(),
			"SELECT errors::text FROM river.river_job WHERE kind = 'broken' AND errors IS NOT NULL").Scan(&stored) == nil
	})
	if strings.Contains(stored, "secret") || !strings.Contains(stored, "TestPanicIsContained") {
		t.Errorf("want the place and not the value, got %s", stored)
	}
}

func TestShutdownCancelsAndResumes(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	pool := testdb.Pool(t, d.AppURL)
	entered := make(chan struct{})
	first := start(t, pool, Job{Name: "long", Every: time.Hour, Run: func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}})
	<-entered
	begin := time.Now()
	stop(t, first)
	if took := time.Since(begin); took > 5*time.Second {
		t.Errorf("stopping took %s", took)
	}
	if s := status(t, pool, "long"); !s.Waiting || s.LastErrorAt != nil {
		t.Errorf("an interrupted job must wait and is not a failure: %+v", s)
	}
	var ran atomic.Bool
	start(t, pool, Job{Name: "long", Every: time.Hour, Run: func(context.Context) error { ran.Store(true); return nil }})
	within(t, 10*time.Second, "the job runs again", ran.Load)
}

// The service was down when the job was due. Nothing is queued, and its interval is far away.
func TestMissedJobRunsAfterStart(t *testing.T) {
	t.Parallel()
	pool := testdb.Pool(t, testdb.New(t).AppURL)
	var runs atomic.Int32
	daily := Job{Name: "daily", Every: 24 * time.Hour, Run: func(context.Context) error { runs.Add(1); return nil }}
	first := start(t, pool, daily)
	within(t, 10*time.Second, "the first run", func() bool { return runs.Load() == 1 })
	stop(t, first)
	start(t, pool, daily)
	within(t, 10*time.Second, "a run after the restart", func() bool { return runs.Load() == 2 })
}

// A killed service leaves its job marked as running, which blocks the next run.
func TestJobOfAKilledServiceRunsAgain(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	pool := testdb.Pool(t, d.AppURL)
	var ran atomic.Bool
	job := Job{Name: "work", Every: 24 * time.Hour, Run: func(context.Context) error { ran.Store(true); return nil }}
	first := start(t, pool, job)
	within(t, 10*time.Second, "the first run", ran.Load)
	stop(t, first)
	if _, err := pool.Exec(t.Context(), `UPDATE river.river_job
		SET state = 'running', finalized_at = NULL, attempted_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	ran.Store(false)
	start(t, pool, job)
	within(t, 15*time.Second, "the job runs again", ran.Load)
}

// recoverLost must not touch a job that is really running, however long it takes.
func TestRunningJobIsNotRecovered(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	pool := testdb.Pool(t, d.AppURL)
	entered, leave := make(chan struct{}), make(chan struct{})
	r := start(t, pool, Job{Name: "work", Every: 24 * time.Hour, Run: func(context.Context) error {
		close(entered)
		<-leave
		return nil
	}})
	<-entered
	defer close(leave)
	if _, err := pool.Exec(t.Context(), "UPDATE river.river_job SET attempted_at = now() - interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	if err := r.recoverLost(t.Context()); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := pool.QueryRow(t.Context(), "SELECT state FROM river.river_job").Scan(&state); err != nil || state != "running" {
		t.Errorf("got %s, %v", state, err)
	}
}

// Every connection breaks while jobs run and wait, as in a restart of the database.
func TestWorkSurvivesLostConnections(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	var runs atomic.Int32
	start(t, testdb.Pool(t, d.AppURL), Job{Name: "work", Every: time.Second, Run: func(context.Context) error {
		runs.Add(1)
		return nil
	}})
	within(t, 10*time.Second, "the first run", func() bool { return runs.Load() > 0 })
	killConnections(t, d)
	before := runs.Load()
	within(t, 30*time.Second, "more runs", func() bool { return runs.Load() >= before+2 })
}

func TestStopWithoutJobs(t *testing.T) {
	t.Parallel()
	r := NewRiver(nil)
	if err := errors.Join(r.Start(t.Context(), nil), r.Stop(t.Context())); err != nil {
		t.Error(err)
	}
}

func killConnections(t *testing.T, d testdb.DB) {
	t.Helper()
	if _, err := testdb.Pool(t, d.OwnerURL).Exec(t.Context(), `SELECT pg_terminate_backend(pid) FROM pg_stat_activity
		WHERE datname = current_database() AND usename = 'vitalsink_app'`); err != nil {
		t.Fatal(err)
	}
}
