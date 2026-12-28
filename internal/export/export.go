// Package export writes everything that is stored about one tenant.
package export

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/identity"
)

// One query per kind of line. Ids of sources and sessions stay, because lines refer to them.
// Token hashes and the Garmin key are left out: they are access, not data.
var parts = []struct{ kind, sql string }{
	{"person", "SELECT name, time_zone, created_at FROM tenant WHERE id = $1"},
	{"device", "SELECT id, adapter, label, created_at, last_used_at, revoked_at FROM credential WHERE tenant_id = $1 ORDER BY created_at"},
	{"source", "SELECT id, provider, device, app FROM source WHERE tenant_id = $1 ORDER BY id"},
	{"original", `SELECT id, received_at, adapter, kind, credential_id AS device_id, status, translate(encode(body, 'base64'), E'\n', '') AS body_base64
		FROM raw_message WHERE tenant_id = $1 ORDER BY received_at, id`},
	{"reading", `SELECT r.source_id, m.name AS metric, m.unit, r.start_at, r.end_at, r.value, r.offset_minutes, r.record_id, r.record_version, r.deleted_at
		FROM reading r JOIN metric m ON m.id = r.metric_id WHERE r.tenant_id = $1 ORDER BY r.start_at`},
	{"session", `SELECT id, source_id, kind, activity, start_at, end_at, offset_minutes, details, record_id, record_version, deleted_at
		FROM session WHERE tenant_id = $1 ORDER BY start_at`},
	{"stage", "SELECT session_id, start_at, end_at, stage, deleted_at FROM session_stage WHERE tenant_id = $1 ORDER BY session_id, start_at"},
	{"summary", `SELECT s.source_id, m.name AS metric, m.unit, s.day, s.hour_at, s.min, s.max, s.sum, s.count
		FROM summary s JOIN metric m ON m.id = s.metric_id WHERE s.tenant_id = $1 ORDER BY s.day, m.name, s.hour_at NULLS FIRST`},
	{"insight", "SELECT name, subject, day, formula_version, result FROM insight WHERE tenant_id = $1 ORDER BY day, name, subject"},
}

// Write sends one JSON object per line, {"kind": ..., "data": {...}}. The last line has the
// kind "end" and the number of lines before it, so that a cut file is noticed. It uses the
// operator role and sees one moment, also while new data arrives.
func Write(ctx context.Context, pool *pgxpool.Pool, tenant string, out io.Writer) error {
	id, err := identity.TenantID(ctx, pool, tenant)
	if err != nil {
		return err
	}
	return pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return lines(ctx, tx, id, out)
	})
}

func lines(ctx context.Context, tx pgx.Tx, id string, out io.Writer) error {
	w := bufio.NewWriterSize(out, 1<<20)
	n := 0
	for _, p := range parts {
		rows, err := tx.Query(ctx, "SELECT row_to_json(x) FROM ("+p.sql+") x", id)
		if err != nil {
			return err
		}
		var row json.RawMessage
		_, err = pgx.ForEachRow(rows, []any{&row}, func() error {
			n++
			_, err := fmt.Fprintf(w, "{\"kind\":%q,\"data\":%s}\n", p.kind, row)
			return err
		})
		if err != nil {
			return fmt.Errorf("export %s: %w", p.kind, err)
		}
	}
	if _, err := fmt.Fprintf(w, "{\"kind\":\"end\",\"data\":{\"lines\":%d}}\n", n); err != nil {
		return err
	}
	return w.Flush()
}
