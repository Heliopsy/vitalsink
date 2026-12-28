package cli

import (
	"context"
	"io"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// backupMaxAge allows one night to fail before the operator is warned.
const backupMaxAge = 48 * time.Hour

func printBackup(ctx context.Context, pool *pgxpool.Pool, out io.Writer) error {
	var success, failure, copied *time.Time
	var bytes *int64
	err := pool.QueryRow(ctx, "SELECT last_success_at, last_error_at, last_copy_at, size_bytes FROM backup_state").
		Scan(&success, &failure, &copied, &bytes)
	if err != nil {
		return err
	}
	shown := "-"
	if bytes != nil {
		shown = size(*bytes)
	}
	if err := printTable(out, [][]string{
		{"LAST BACKUP", "SIZE", "LAST COPY", "LAST ERROR"},
		{moment(success), shown, moment(copied), moment(failure)},
	}); err != nil {
		return err
	}
	if success == nil || time.Since(*success) > backupMaxAge {
		if err := printf(out, "WARNING: no backup succeeded in the last 48 hours, see docs/backup.md\n"); err != nil {
			return err
		}
	}
	// A failed copy comes after the success of its backup.
	if failure != nil && (success == nil || failure.After(*success)) {
		return printf(out, "WARNING: the last backup or its copy failed, run: just backup\n")
	}
	return nil
}
