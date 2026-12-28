package garmin

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Between two fetches that a person asks for. A watch needs minutes to send something new.
const fetchPause = 5 * time.Minute

// Why nothing is fetched now.
var (
	ErrNotConnected = errors.New("garmin is not connected")
	ErrPaused       = errors.New("the garmin key does not work")
	ErrDue          = errors.New("a fetch waits or runs already")
)

// WaitError means that fetching has to wait until then.
type WaitError struct {
	Until  time.Time
	Garmin bool // Garmin asked for it, not we
}

func (*WaitError) Error() string { return "it is too early to fetch again" }

// FetchNow makes the next sync of the tenant due, inside its transaction. The caller starts
// the job. The pace of the requests and what Garmin asked for stay in force.
func FetchNow(ctx context.Context, tx pgx.Tx) error {
	var paused, due bool
	var now, garmin, own time.Time
	// The lock makes a second click wait and then see that the sync is due.
	err := tx.QueryRow(ctx, `SELECT a.paused, a.next_sync_at <= now(), now(), (SELECT next_at FROM garmin_pace),
			coalesce((SELECT max(started_at) FROM garmin_run WHERE tenant_id = a.tenant_id), 'epoch')
		FROM garmin_account a FOR UPDATE OF a`).Scan(&paused, &due, &now, &garmin, &own)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNotConnected
	case err != nil:
		return err
	case paused:
		return ErrPaused
	case due:
		return ErrDue
	case garmin.After(now.Add(maxWait)): // less is only the distance between two requests
		return &WaitError{garmin, true}
	case own.Add(fetchPause).After(now):
		return &WaitError{own.Add(fetchPause), false}
	}
	_, err = tx.Exec(ctx, "UPDATE garmin_account SET next_sync_at = now()")
	return err
}
