package jobs

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/log"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/heliopsy/vitalsink/internal/config"
)

const (
	// Names on the Temporal server. Changing one leaves the old schedules behind.
	temporalQueue    = "vitalsink"
	temporalWorkflow = "job"
	temporalPrefix   = "vitalsink-"

	// How long to wait before trying an unusable server again.
	reconnectEvery = 5 * time.Second
	// A job whose service died starts again after this time without a sign of life.
	heartbeatTimeout = 20 * time.Second
	heartbeatEvery   = 5 * time.Second
	statusTimeout    = 5 * time.Second
	// A step of the workflow takes milliseconds. A stopping service can take one with it, and
	// the server hands it out again only after this time. Its default of 10 seconds would
	// delay the first run after a quick restart.
	stepTimeout = 3 * time.Second
)

// Temporal lets a Temporal server decide when jobs start. The server learns only names,
// times and fixed texts, because its history is readable for everyone who may use it.
type Temporal struct {
	pool    *pgxpool.Pool
	options client.Options
	cancel  context.CancelFunc
	done    chan struct{}
	running sync.WaitGroup
}

var _ Engine = (*Temporal)(nil)

// NewTemporal checks the settings and returns an engine that is not started. It does not connect.
func NewTemporal(pool *pgxpool.Pool, cfg config.Temporal) (*Temporal, error) {
	if _, _, err := net.SplitHostPort(cfg.Address); err != nil {
		return nil, errors.New("VITALSINK_TEMPORAL_ADDRESS must be host:port")
	}
	// A cache for workflows is useless when they have one step. Its queue is named after the
	// host, and a restarted service would wait for the old one to expire.
	worker.SetStickyWorkflowCacheSize(0)
	o := client.Options{
		HostPort:  cfg.Address,
		Namespace: cfg.Namespace,
		Logger:    log.NewStructuredLogger(slog.New(warnings{slog.Default().Handler()})),
		// The default contains the host name.
		Identity: "vitalsink",
		// These reports about this machine are not needed.
		WorkerHeartbeatInterval:      -1,
		DisableWorkerEnvironmentInfo: true,
		RPCTimeout:                   5 * time.Second,
	}
	if cfg.CA != "" || cfg.Cert != "" || cfg.Key != "" || cfg.APIKey != "" {
		t := &tls.Config{MinVersion: tls.VersionTLS12}
		if cfg.CA != "" {
			t.RootCAs = x509.NewCertPool()
			if !t.RootCAs.AppendCertsFromPEM([]byte(cfg.CA)) {
				return nil, errors.New("VITALSINK_TEMPORAL_CA holds no certificate")
			}
		}
		if cfg.Cert != "" || cfg.Key != "" {
			pair, err := tls.X509KeyPair([]byte(cfg.Cert), []byte(cfg.Key))
			if err != nil {
				return nil, errors.New("VITALSINK_TEMPORAL_CERT and VITALSINK_TEMPORAL_KEY are not a matching pair")
			}
			t.Certificates = []tls.Certificate{pair}
		}
		o.ConnectionOptions.TLS = t
	}
	if cfg.APIKey != "" {
		o.Credentials = client.NewAPIKeyStaticCredentials(cfg.APIKey)
	}
	return &Temporal{pool: pool, options: o}, nil
}

// Start implements Engine. The server may be unreachable: jobs start when it is back.
func (t *Temporal) Start(ctx context.Context, list []Job) error {
	if len(list) == 0 {
		return nil
	}
	names := make([]string, len(list))
	for i, j := range list {
		names[i] = j.Name
	}
	// So that Status knows the jobs before the server has seen them.
	if _, err := t.pool.Exec(ctx, "INSERT INTO job_state (name) SELECT unnest($1::text[]) ON CONFLICT DO NOTHING", names); err != nil {
		return fmt.Errorf("start jobs: %w", err)
	}
	// Only Stop ends the jobs, so that shutdown can wait for them.
	ctx, t.cancel = context.WithCancel(context.WithoutCancel(ctx))
	t.done = make(chan struct{})
	go func() {
		defer close(t.done)
		var last string
		for {
			err := t.work(ctx, list)
			if ctx.Err() != nil {
				return
			}
			if err.Error() != last {
				last = err.Error()
				slog.Warn("Temporal is not usable, jobs wait", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(reconnectEvery):
			}
		}
	}()
	return nil
}

// Stop implements Engine.
func (t *Temporal) Stop(ctx context.Context) error {
	if t.cancel == nil {
		return nil
	}
	t.cancel()
	select {
	case <-t.done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("stop jobs: %w", ctx.Err())
	}
}

// work runs jobs until ctx ends or the server refuses this worker for good. The SDK itself
// gets over lost connections.
func (t *Temporal) work(ctx context.Context, list []Job) error {
	c, err := client.DialContext(ctx, t.options)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := schedule(ctx, c.ScheduleClient(), c, list); err != nil {
		return err
	}

	jobs, cancel := context.WithCancel(ctx)
	defer cancel()
	failed := make(chan error, 1)
	w := worker.New(c, temporalQueue, worker.Options{
		BackgroundActivityContext:    jobs,
		MaxHeartbeatThrottleInterval: heartbeatEvery,
		// Time to report cancelled jobs, so that they do not have to time out.
		WorkerStopTimeout: 2 * time.Second,
		OnFatalError:      func(err error) { failed <- err },
	})
	w.RegisterWorkflowWithOptions(jobWorkflow, workflow.RegisterOptions{Name: temporalWorkflow})
	for _, j := range list {
		w.RegisterActivityWithOptions(t.activity(j), activity.RegisterOptions{Name: j.Name})
	}
	if err := w.Start(); err != nil {
		return err
	}
	slog.Info("connected to Temporal")
	select {
	case <-ctx.Done():
	case err = <-failed:
	}
	cancel()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		w.Stop()
	}()
	select {
	case <-stopped:
	case <-time.After(4 * time.Second):
		// The server does not answer. It will notice by the missing signs of life.
	}
	t.running.Wait()
	return err
}

// schedule makes the schedules on the server match the list and starts every job once.
func schedule(ctx context.Context, s client.ScheduleClient, c client.Client, list []Job) error {
	const skip = enums.SCHEDULE_OVERLAP_POLICY_SKIP // while one is waiting or running, no second one is added
	wanted := map[string]bool{}
	for _, j := range list {
		id := temporalPrefix + j.Name
		wanted[id] = true
		spec := client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: j.Every}}}
		action := &client.ScheduleWorkflowAction{
			ID: id, Workflow: temporalWorkflow, Args: []any{j.Name, j.Every}, TaskQueue: temporalQueue,
			WorkflowTaskTimeout: stepTimeout,
		}
		// After an outage of the server, one missed run is made up for. It accepts no less than 10 seconds.
		catchup := max(j.Every, 10*time.Second)
		_, err := s.Create(ctx, client.ScheduleOptions{
			ID: id, Spec: spec, Action: action, Overlap: skip, CatchupWindow: catchup, TriggerImmediately: true,
		})
		if errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
			h := s.GetHandle(ctx, id)
			err = h.Update(ctx, client.ScheduleUpdateOptions{
				DoUpdate: func(in client.ScheduleUpdateInput) (*client.ScheduleUpdate, error) {
					return &client.ScheduleUpdate{Schedule: &client.Schedule{
						Spec: &spec, Action: action, State: in.Description.Schedule.State,
						Policy: &client.SchedulePolicies{Overlap: skip, CatchupWindow: catchup},
					}}, nil
				},
			})
			if err == nil {
				// Not skip: a run that is only waiting to be closed after a restart would swallow
				// this one, and a daily job would then wait for a day.
				err = h.Trigger(ctx, client.ScheduleTriggerOptions{Overlap: enums.SCHEDULE_OVERLAP_POLICY_BUFFER_ONE})
			}
		}
		if err != nil {
			return fmt.Errorf("schedule job %s: %w", j.Name, err)
		}
	}

	all, err := s.List(ctx, client.ScheduleListOptions{PageSize: 100})
	if err != nil {
		return fmt.Errorf("list schedules: %w", err)
	}
	for all.HasNext() {
		e, err := all.Next()
		if err != nil {
			return fmt.Errorf("list schedules: %w", err)
		}
		if strings.HasPrefix(e.ID, temporalPrefix) && !wanted[e.ID] {
			if err := remove(ctx, s.GetHandle(ctx, e.ID), c); err != nil {
				return fmt.Errorf("remove %s: %w", e.ID, err)
			}
			slog.Info("removed the schedule of an old job", "schedule", e.ID)
		}
	}
	return nil
}

// remove deletes a schedule and what it started, which nobody would finish.
func remove(ctx context.Context, h client.ScheduleHandle, c client.Client) error {
	d, err := h.Describe(ctx)
	if err == nil {
		err = h.Delete(ctx)
	}
	if missing(err) {
		return nil // the list lags behind, or another copy was faster
	}
	if err != nil {
		return err
	}
	for _, w := range d.Info.RunningWorkflows {
		if err := c.TerminateWorkflow(ctx, w.WorkflowID, "", "this job no longer exists"); err != nil && !missing(err) {
			return err
		}
	}
	return nil
}

func missing(err error) bool {
	var e *serviceerror.NotFound
	return errors.As(err, &e)
}

// jobWorkflow must stay this simple: River could not run more than one step.
func jobWorkflow(ctx workflow.Context, name string, every time.Duration) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: jobTimeout,
		HeartbeatTimeout:    heartbeatTimeout,
		// Repeats until it works. The next run comes only after that.
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    min(every, 5*time.Second),
			BackoffCoefficient: 2,
			MaximumInterval:    min(every, time.Hour),
		},
	})
	return workflow.ExecuteActivity(ctx, name).Get(ctx, nil)
}

func (t *Temporal) activity(j Job) func(context.Context) error {
	return func(ctx context.Context) error {
		t.running.Add(1)
		defer t.running.Done()
		beat, stop := context.WithCancel(ctx)
		defer stop()
		go func() {
			tick := time.NewTicker(heartbeatEvery)
			defer tick.Stop()
			for {
				select {
				case <-beat.Done():
					return
				case <-tick.C:
					activity.RecordHeartbeat(beat)
				}
			}
		}()

		err := guarded(ctx, t.pool, j)
		switch {
		case err == nil:
			return nil
		case errors.Is(ctx.Err(), context.Canceled):
			return again("the service stopped", time.Second)
		case errors.Is(err, errBusy):
			return again("still running elsewhere", time.Second)
		}
		slog.Warn("job failed", "job", j.Name, "attempt", activity.GetInfo(ctx).Attempt, "error", err)
		return again("failed, see the log of vitalsink", 0)
	}
}

// again is the only kind of error that reaches the server. It never wraps the real one,
// which could contain health data. A delay of 0 follows the retry policy.
func again(text string, delay time.Duration) error {
	return temporal.NewApplicationErrorWithOptions(text, "job", temporal.ApplicationErrorOptions{
		NextRetryDelay: delay,
		// Stops the SDK from logging it a second time.
		Category: temporal.ApplicationErrorCategoryBenign,
	})
}

// Trigger implements Engine. A job that failed keeps its time of the next try.
func (t *Temporal) Trigger(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	c, err := client.DialContext(ctx, t.options)
	if err != nil {
		return fmt.Errorf("%w: Temporal is not usable: %w", ErrWaiting, err)
	}
	defer c.Close()
	// If it runs, once more after that, because it may have looked for work already.
	err = c.ScheduleClient().GetHandle(ctx, temporalPrefix+name).
		Trigger(ctx, client.ScheduleTriggerOptions{Overlap: enums.SCHEDULE_OVERLAP_POLICY_BUFFER_ONE})
	if err != nil {
		return fmt.Errorf("%w: start job %s: %w", ErrWaiting, name, err)
	}
	return nil
}

// Status implements Engine.
func (t *Temporal) Status(ctx context.Context) ([]Status, error) {
	rows, _ := t.pool.Query(ctx, "SELECT name, last_success_at, last_error_at, false FROM job_state ORDER BY 1")
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Status])
	if err != nil {
		return nil, fmt.Errorf("read job status: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	c, err := client.DialContext(ctx, t.options)
	if err == nil {
		defer c.Close()
		reached := false
		for i := range list {
			var known bool
			if known, list[i].Waiting, err = look(ctx, c, list[i].Name); err != nil {
				break
			}
			reached = reached || known
		}
		if err == nil && !reached && len(list) > 0 {
			err = errors.New("the service has not reached it yet")
		}
	}
	if err != nil {
		for i := range list {
			list[i].Waiting = true
		}
		return list, fmt.Errorf("%w: Temporal is not usable: %w", ErrWaiting, err)
	}
	return list, nil
}

// look asks the server about one job. It does not know removed ones.
func look(ctx context.Context, c client.Client, name string) (known, waiting bool, err error) {
	d, err := c.ScheduleClient().GetHandle(ctx, temporalPrefix+name).Describe(ctx)
	if missing(err) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	for _, r := range d.Info.RunningWorkflows {
		w, err := c.DescribeWorkflow(ctx, r.WorkflowID, "")
		if missing(err) {
			continue
		}
		if err != nil {
			return true, false, err
		}
		if w.Status != enums.WORKFLOW_EXECUTION_STATUS_RUNNING {
			continue // the schedule has not noticed the end yet
		}
		started := false
		for _, a := range w.RawResponse.GetPendingActivities() {
			started = started || a.GetState() != enums.PENDING_ACTIVITY_STATE_SCHEDULED
		}
		if !started {
			return true, true, nil
		}
	}
	return true, false, nil
}
