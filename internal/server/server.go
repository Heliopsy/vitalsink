// Package server is the HTTP server.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/adapters"
	"github.com/heliopsy/vitalsink/internal/adapters/garmin"
	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/imports"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/insights"
	"github.com/heliopsy/vitalsink/internal/jobs"
	"github.com/heliopsy/vitalsink/internal/readapi"
	"github.com/heliopsy/vitalsink/internal/retention"
	"github.com/heliopsy/vitalsink/internal/summary"
	"github.com/heliopsy/vitalsink/internal/web"
)

// Run serves until ctx is cancelled, then lets open requests finish and cancels running jobs.
func Run(ctx context.Context, cfg config.Config) error {
	pool, err := pgxpool.New(ctx, cfg.AppURL)
	if err != nil {
		return errors.New("the database URL is not valid")
	}
	defer pool.Close()
	if err := checkRole(ctx, pool); err != nil {
		return err
	}
	engine, err := jobs.New(pool, cfg)
	if err != nil {
		return err
	}
	in := &ingest.Ingester{Pool: pool, Parsers: adapters.Parsers}
	var box *garmin.Box
	if cfg.GarminSecret != "" {
		if box, err = garmin.NewBox(cfg.GarminSecret); err != nil {
			return err
		}
	}
	h, err := handler(pool, cfg, in, engine)
	if err != nil {
		return err
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", cfg.Listen)
	if err != nil {
		return err
	}
	// Every background job, one line each.
	list := []jobs.Job{
		{Name: "summaries", Every: 5 * time.Minute, Run: func(ctx context.Context) error { return summary.Rebuild(ctx, pool) }},
		{Name: "insights", Every: 5 * time.Minute, Run: func(ctx context.Context) error { return insights.Run(ctx, pool) }},
		{Name: "waiting-messages", Every: 5 * time.Minute, Run: in.ParseWaiting},
		{Name: "read-old-again", Every: 5 * time.Minute, Run: in.ReadOldAgain},
		{Name: "retention", Every: 24 * time.Hour, Run: func(ctx context.Context) error { return retention.Run(ctx, pool) }},
	}
	if cfg.GarminSecret != "" {
		list = append(list, garmin.New(in, box).Jobs()...)
		alerts, err := web.Alerts(pool, cfg)
		if err != nil {
			return errors.Join(err, ln.Close())
		}
		list = append(list, jobs.Job{Name: "alerts", Every: 5 * time.Minute, Run: alerts})
	}
	if cfg.ImportDir != "" {
		inbox, err := imports.NewInbox(cfg.ImportDir, in)
		if err != nil {
			return errors.Join(err, ln.Close())
		}
		list = append(list, jobs.Job{Name: imports.JobName, Every: 5 * time.Minute, Run: inbox.Run})
	}
	if err := engine.Start(ctx, list); err != nil {
		return errors.Join(err, ln.Close())
	}
	slog.Info("listening", "address", ln.Addr().String())
	return serve(ctx, ln, h, engine)
}

// Healthy asks the server on this machine whether it is ready.
func Healthy(ctx context.Context, listen string) error {
	addr, err := netip.ParseAddrPort(listen)
	if err != nil {
		return err
	}
	if addr.Addr().IsUnspecified() {
		addr = netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), addr.Port())
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr.String()+"/readyz", nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("not ready: %s", res.Status)
	}
	return nil
}

// checkRole refuses any role that row-level security would not hold back,
// including one that could switch to such a role.
func checkRole(ctx context.Context, pool *pgxpool.Pool) error {
	var bypass, owner bool
	err := pool.QueryRow(ctx, `
		SELECT bool_or(rolsuper OR rolbypassrls OR rolname = 'vitalsink_admin'),
		       EXISTS (SELECT FROM pg_class WHERE relkind IN ('r', 'p') AND pg_has_role(relowner, 'MEMBER'))
		FROM pg_roles WHERE pg_has_role(oid, 'MEMBER')`).Scan(&bypass, &owner)
	if err != nil {
		return fmt.Errorf("check database role: %w", err)
	}
	if bypass || owner {
		return errors.New("the database role is not limited to one tenant: use vitalsink_app, not an owner, administrator or superuser")
	}
	return nil
}

func handler(pool *pgxpool.Pool, cfg config.Config, in *ingest.Ingester, engine jobs.Engine) (http.Handler, error) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := pool.Ping(ctx); err != nil {
			slog.Warn("database not reachable", "error", err)
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok\n"))
	})
	if err := web.Routes(mux, pool, cfg, in, engine); err != nil {
		return nil, err
	}
	readapi.Routes(mux, pool)
	return mux, adapters.Mount(mux, cfg.Adapters, pool, in)
}

func serve(ctx context.Context, ln net.Listener, h http.Handler, engine jobs.Engine) error {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		// A phone on a slow line may send years of history.
		ReadTimeout:  5 * time.Minute,
		WriteTimeout: 5 * time.Minute,
		IdleTimeout:  time.Minute,
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	var err error
	select {
	case err = <-failed:
	case <-ctx.Done():
	}
	// Podman kills the container ten seconds after asking it to stop.
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()
	jobsStopped := make(chan error, 1)
	go func() { jobsStopped <- engine.Stop(stop) }()
	return errors.Join(err, srv.Shutdown(stop), <-jobsStopped)
}
