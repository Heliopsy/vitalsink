package web

import (
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/export"
)

// Each download keeps a connection to the database, and the pages need some too.
const maxDownloads = 2

// downloads knows for whom one is running.
type downloads struct {
	sync.Mutex
	people map[string]bool
}

// start returns why there cannot be another download now, or nothing.
func (d *downloads) start(tenant string) string {
	d.Lock()
	defer d.Unlock()
	switch {
	case d.people[tenant]:
		return "A download of your data is already running. Wait until it is done, or cancel it."
	case len(d.people) >= maxDownloads:
		return "Other people are downloading right now. Try again in some minutes."
	}
	d.people[tenant] = true
	return ""
}

func (d *downloads) end(tenant string) {
	d.Lock()
	defer d.Unlock()
	delete(d.people, tenant)
}

// download sends everything of one person while it is read, so nothing is stored on the way.
func (a *app) download(w http.ResponseWriter, r *http.Request, v visitor) error {
	if busy := a.downloads.start(v.TenantID); busy != "" {
		return a.settingsPage(w, r, v, http.StatusConflict, busy)
	}
	defer a.downloads.end(v.TenantID)
	out := &sending{ResponseWriter: w, control: http.NewResponseController(w),
		name: "vitalsink-" + v.Name + "-" + time.Now().In(v.location()).Format(time.DateOnly) + ".zip"}
	ctx := r.Context()
	err := db.Snapshot(ctx, a.pool, v.TenantID, func(tx pgx.Tx) error {
		return export.Archive(ctx, tx, v.TenantID, v.Name, v.location(), out)
	})
	if err == nil || !out.begun {
		return err
	}
	if ctx.Err() == nil {
		slog.Warn("download broken off", "tenant", v.TenantID, "error", db.Safe(err))
	}
	// Returning would end the answer properly, and half a file would look like a whole one.
	panic(http.ErrAbortHandler)
}

// sending is the answer with the file. It allows any duration, but no standstill.
type sending struct {
	http.ResponseWriter
	control *http.ResponseController
	name    string
	begun   bool
}

func (s *sending) Write(b []byte) (int, error) {
	if err := s.control.SetWriteDeadline(time.Now().Add(time.Minute)); err != nil {
		return 0, err
	}
	if s.begun {
		return s.ResponseWriter.Write(b)
	}
	s.begun = true
	h := s.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", `attachment; filename="`+s.name+`"`)
	// nginx would write a copy to its disk.
	h.Set("X-Accel-Buffering", "no")
	n, err := s.ResponseWriter.Write(b)
	if err != nil {
		return n, err
	}
	// The browser shows the download at once, also while the database is still sorting.
	return n, s.control.Flush()
}
