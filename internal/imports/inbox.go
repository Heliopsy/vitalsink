package imports

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// JobName is the background job that reads uploaded files.
const JobName = "imports"

// Reasons why a file cannot be taken now. Their texts are for the person.
var (
	ErrBusy   = errors.New("another file of yours is being read, wait until it is done")
	ErrTooBig = errors.New("this file is larger than 4 GB, ask the person who runs this server to import it with a command")
	ErrFull   = errors.New("this server has no space left for the file")
	// ErrLost is shown when a restart has emptied the directory.
	ErrLost = errors.New("the server lost the file before it was read, upload it again")
)

// Inbox is the directory in which uploads wait. A file is named <tenant>.<import>.zip once it
// is complete, and .part before.
type Inbox struct {
	Dir      string
	Ingester *ingest.Ingester
}

// NewInbox checks that the directory can be used.
func NewInbox(dir string, in *ingest.Ingester) (*Inbox, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("VITALSINK_IMPORT_DIR: %w", err)
	}
	f, err := os.CreateTemp(dir, "*.part")
	if err != nil {
		return nil, fmt.Errorf("VITALSINK_IMPORT_DIR: %w", err)
	}
	return &Inbox{dir, in}, errors.Join(f.Close(), os.Remove(f.Name()))
}

func (b *Inbox) path(tenantID, id string) string {
	return filepath.Join(b.Dir, tenantID+"."+id+".zip")
}

// Import is one file as its owner sees it.
type Import struct {
	ID, Format string
	Created    time.Time
	Finished   *time.Time
	Size       int64
	Status     string // waiting, running, done or failed
	Problem    string
	Result     Result
}

// Open reports whether the file still waits or is read.
func (i Import) Open() bool { return i.Status == "waiting" || i.Status == "running" }

// List returns the newest imports of the tenant of tx.
func (b *Inbox) List(ctx context.Context, tx pgx.Tx, tenantID string, limit int) ([]Import, error) {
	rows, err := tx.Query(ctx, `SELECT id::text, format, created_at, finished_at, size, status, coalesce(problem, ''), result
		FROM import WHERE tenant_id = $1 ORDER BY created_at DESC LIMIT $2`, tenantID, limit)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Import])
	for i := range all {
		if all[i].Open() && !b.has(tenantID, all[i].ID) {
			all[i].Status, all[i].Problem = "failed", ErrLost.Error()
		}
	}
	return all, err
}

func (b *Inbox) has(tenantID, id string) bool {
	_, err := os.Stat(b.path(tenantID, id))
	return err == nil
}

// Add takes a file from r for a tenant. The job reads it later.
func (b *Inbox) Add(ctx context.Context, tenantID string, r io.Reader) error {
	if err := b.free(ctx, tenantID); err != nil {
		return err
	}
	f, size, err := Spool(b.Dir, r, MaxUpload)
	if err != nil {
		return err
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(f.Name()) // gone already if it was taken
	}()
	format, _, err := Detect(f, size)
	if err != nil {
		return err
	}
	return db.InTenant(ctx, b.Ingester.Pool, tenantID, func(tx pgx.Tx) error {
		var id string
		err := tx.QueryRow(ctx, "INSERT INTO import (tenant_id, format, size) VALUES ($1, $2, $3) RETURNING id::text", tenantID, format.Name, size).Scan(&id)
		if pg, ok := errors.AsType[*pgconn.PgError](err); ok && pg.ConstraintName == "import_open" {
			return ErrBusy
		}
		if err != nil {
			return err
		}
		// Before the commit, so that nobody sees a row without its file. A file whose commit
		// fails is removed by the job.
		return os.Rename(f.Name(), b.path(tenantID, id))
	})
}

// free gives up lost files and refuses if there is still one to read.
func (b *Inbox) free(ctx context.Context, tenantID string) error {
	return db.InTenant(ctx, b.Ingester.Pool, tenantID, func(tx pgx.Tx) error {
		var id string
		err := tx.QueryRow(ctx, "SELECT id::text FROM import WHERE tenant_id = $1 AND status IN ('waiting', 'running')", tenantID).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if b.has(tenantID, id) {
			return ErrBusy
		}
		return finish(ctx, tx, tenantID, id, nil, ErrLost)
	})
}

// Spool writes r to a new file in dir, because a ZIP is read from its end. The caller removes it.
func Spool(dir string, r io.Reader, limit int64) (*os.File, int64, error) {
	f, err := os.CreateTemp(dir, "*.part")
	if err != nil {
		return nil, 0, err
	}
	n, err := io.Copy(f, io.LimitReader(r, limit+1))
	switch {
	case errors.Is(err, syscall.ENOSPC):
		err = ErrFull
	case err == nil && n > limit:
		err = ErrTooBig
	}
	if err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return nil, 0, err
	}
	return f, n, nil
}

func finish(ctx context.Context, tx pgx.Tx, tenantID, id string, res *Result, problem error) error {
	status, text := "done", new(string)
	if problem != nil {
		status, *text = "failed", problem.Error()
	} else {
		text = nil
	}
	_, err := tx.Exec(ctx, `UPDATE import SET status = $3, problem = $4, finished_at = now(), result = coalesce($5::jsonb, result)
		WHERE tenant_id = $1 AND id = $2::uuid`, tenantID, id, status, text, res)
	return err
}

// Record notes a file that was read without the inbox, so that its owner sees it too.
func Record(ctx context.Context, pool *pgxpool.Pool, tenantID string, f Format, size int64, began time.Time, res Result, problem error) error {
	return db.InTenant(ctx, pool, tenantID, func(tx pgx.Tx) error {
		var id string
		err := tx.QueryRow(ctx, `INSERT INTO import (tenant_id, format, size, created_at, status) VALUES ($1, $2, $3, $4, 'done')
			RETURNING id::text`, tenantID, f.Name, size, began).Scan(&id)
		if err != nil {
			return err
		}
		return finish(ctx, tx, tenantID, id, &res, problem)
	})
}

// Run is the job. It reads every file that waits, and removes leftovers.
func (b *Inbox) Run(ctx context.Context) error {
	entries, err := os.ReadDir(b.Dir)
	if err != nil {
		return err
	}
	var failed error
	for _, e := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		tenantID, rest, _ := strings.Cut(e.Name(), ".")
		id, zip := strings.CutSuffix(rest, ".zip")
		if zip {
			// One broken file must not keep the others waiting.
			failed = errors.Join(failed, b.read(ctx, tenantID, id))
			continue
		}
		if info, err := e.Info(); err == nil && strings.HasSuffix(e.Name(), ".part") && time.Since(info.ModTime()) > 24*time.Hour {
			failed = errors.Join(failed, os.Remove(filepath.Join(b.Dir, e.Name())))
		}
	}
	return failed
}

func (b *Inbox) read(ctx context.Context, tenantID, id string) error {
	path := b.path(tenantID, id)
	pool := b.Ingester.Pool
	var format string
	var began time.Time
	var before Result
	err := db.InTenant(ctx, pool, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `UPDATE import SET status = 'running' WHERE tenant_id = $1 AND id = $2::uuid AND status IN ('waiting', 'running')
			RETURNING format, created_at, result`, tenantID, id).Scan(&format, &began, &before)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// Finished, or never committed. A commit can be on its way, so the file gets some time.
		if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) > time.Hour {
			return os.Remove(path)
		}
		return nil
	}
	if err != nil {
		return err
	}
	res, problem := b.importFile(ctx, path, tenantID, id, format, began, before.New)
	if problem != nil && !errors.Is(problem, ErrDamaged) && !errors.Is(problem, ErrFormat) {
		return fmt.Errorf("import %s: %w", id, problem) // continues in the next run
	}
	if err := db.InTenant(ctx, pool, tenantID, func(tx pgx.Tx) error { return finish(ctx, tx, tenantID, id, &res, problem) }); err != nil {
		return err
	}
	slog.Info("import finished", "tenant", tenantID, "format", format, "complete", problem == nil)
	return os.Remove(path)
}

func (b *Inbox) importFile(ctx context.Context, path, tenantID, id, format string, began time.Time, added int) (Result, error) {
	file, err := os.Open(path) //nolint:gosec // the directory holds only files that we named
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return Result{}, err
	}
	f, fsys, err := Detect(file, info.Size())
	if err != nil || f.Name != format {
		return Result{}, ErrFormat // an update of the server changed what it accepts
	}
	return Run(ctx, b.Ingester, tenantID, f, fsys, began, added, func(r Result) error {
		body, err := json.Marshal(r)
		if err != nil {
			return err
		}
		return db.InTenant(ctx, b.Ingester.Pool, tenantID, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE import SET result = $3 WHERE tenant_id = $1 AND id = $2::uuid", tenantID, id, body)
			return err
		})
	})
}
