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
	{"nickname", "SELECT name FROM nickname WHERE tenant_id = $1"},
	{"note", "SELECT first_day, last_day, text FROM day_note WHERE tenant_id = $1 ORDER BY first_day, id"},
	{"goal", "SELECT kind, first_day, value FROM goal WHERE tenant_id = $1 ORDER BY kind, first_day"},
	{"device", "SELECT id, adapter, label, created_at, last_used_at, revoked_at FROM credential WHERE tenant_id = $1 ORDER BY created_at"},
	{"app", "SELECT id, name, scope, created_at, last_used_at, expires_at, revoked_at FROM app_token WHERE tenant_id = $1 ORDER BY created_at"},
	{"source", "SELECT id, provider, device, app, own_name FROM source WHERE tenant_id = $1 ORDER BY id"},
	{"original", originals(", translate(encode(body, 'base64'), E'\\n', '') AS body_base64")},
	{"reading", `SELECT r.source_id, m.name AS metric, m.unit, r.start_at, r.end_at, r.value, r.offset_minutes, r.record_id, r.record_version, r.deleted_at
		FROM reading r JOIN metric m ON m.id = r.metric_id WHERE r.tenant_id = $1 ORDER BY r.start_at`},
	{"session", `SELECT id, source_id, kind, activity, start_at, end_at, offset_minutes, details, record_id, record_version, deleted_at
		FROM session WHERE tenant_id = $1 ORDER BY start_at`},
	{"stage", "SELECT session_id, start_at, end_at, stage, deleted_at FROM session_stage WHERE tenant_id = $1 ORDER BY session_id, start_at"},
	{"summary", `SELECT s.source_id, m.name AS metric, m.unit, s.day, s.hour_at, s.min, s.max, s.sum, s.count
		FROM summary s JOIN metric m ON m.id = s.metric_id WHERE s.tenant_id = $1 ORDER BY s.day, m.name, s.hour_at NULLS FIRST`},
	{"insight", "SELECT name, subject, day, formula_version, result FROM insight WHERE tenant_id = $1 ORDER BY day, name, subject"},
	{"deleted-day", `SELECT e.source_id, m.name AS metric, e.day
		FROM expired_day e JOIN metric m ON m.id = e.metric_id WHERE e.tenant_id = $1 AND NOT e.has_readings ORDER BY e.day, m.name, e.source_id`},
	{"retention", "SELECT original_days, reading_days FROM retention WHERE tenant_id = $1"},
	{"summary-setting", "SELECT m.name AS metric, s.hourly, s.daily FROM metric_setting s JOIN metric m ON m.id = s.metric_id WHERE s.tenant_id = $1 ORDER BY m.name"},
	{"source-order", "SELECT m.name AS metric, p.rank, p.source_id FROM source_priority p JOIN metric m ON m.id = p.metric_id WHERE p.tenant_id = $1 ORDER BY m.name, p.rank"},
	{"import", "SELECT id, created_at, finished_at, format, size AS bytes, status, problem, result FROM import WHERE tenant_id = $1 ORDER BY created_at"},
	{"insight-setting", "SELECT turned_off, sleep_target_minutes, max_heart_rate FROM insight_setting WHERE tenant_id = $1"},
}

// originals selects the messages. body can add a column with their content.
func originals(body string) string {
	return `SELECT id, received_at, adapter, kind, subject, credential_id AS device_id, status, octet_length(body) AS bytes, encode(sha256, 'hex') AS sha256, unknown` +
		body + ` FROM raw_message WHERE tenant_id = $1 ORDER BY received_at, id`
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
		return lines(ctx, tx, id, out, true)
	})
}

// lines leaves out the content of the originals where they are files of their own.
func lines(ctx context.Context, tx pgx.Tx, id string, out io.Writer, bodies bool) error {
	w := bufio.NewWriterSize(out, 1<<20)
	n := 0
	for _, p := range parts {
		sql := p.sql
		if p.kind == "original" && !bodies {
			sql = originals("")
		}
		rows, err := tx.Query(ctx, "SELECT row_to_json(x) FROM ("+sql+") x", id)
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
