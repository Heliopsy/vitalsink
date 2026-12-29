package readapi

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Reading is one value of the source that the combined view shows for its metric and day.
type Reading struct {
	ID            string  `json:"id"`
	Metric        string  `json:"metric"`
	Unit          string  `json:"unit"`
	Start         string  `json:"start"`
	End           string  `json:"end"`
	OffsetMinutes *int16  `json:"offset_minutes"`
	Day           string  `json:"day"`
	Value         float64 `json:"value"`
	SourceID      int64   `json:"source_id"`
}

// key orders readings and is all a page cursor needs to go on.
type key struct {
	At     time.Time `json:"t"`
	Metric int16     `json:"m"`
	Source int64     `json:"o"`
	Record string    `json:"r"`
}

// readingID stays the same when a source corrects a value in place, which keeps this key.
func readingID(source int64, metric int16, start time.Time, record string) string {
	h := sha256.Sum256(fmt.Appendf(nil, "%d\x00%d\x00%d\x00%s", source, metric, start.UnixMicro(), record))
	return hex.EncodeToString(h[:16])
}

// pageCursor continues a pull. Query is a hash of the parameters, so that a cursor is not
// used for another question. Change is the change cursor of the first page.
type pageCursor struct {
	Query  string     `json:"q"`
	Change changeMark `json:"c"`
	After  *key       `json:"k,omitempty"` // range: the last reading sent
	Metric int16      `json:"m,omitempty"` // changes: the last day sent
	Day    string     `json:"d,omitempty"`
}

// changeMark is a change cursor: the snapshot of the pull that made it, which says which
// transactions it saw. System tells databases apart, since a restored one counts its
// transactions again.
type changeMark struct {
	System   string `json:"s"`
	Snapshot string `json:"x"`
}

func encode(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // only possible with a type that JSON does not have
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func decode(s string, v any) bool {
	b, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil && len(b) < 1<<16 && json.Unmarshal(b, v) == nil
}

var errGone = &problem{http.StatusGone, "cursor_expired", "this change cursor is from another database, pull everything again"}

// mark makes a change cursor at the moment of the transaction.
func (a *api) mark(r request) (changeMark, error) {
	var m changeMark
	err := r.tx.QueryRow(r.ctx, "SELECT system_identifier::text, pg_current_snapshot()::text FROM pg_control_system()").
		Scan(&m.System, &m.Snapshot)
	return m, err
}

// check refuses a change cursor of another database, or one from the future of this one,
// which a restore from an older backup would make.
func (a *api) check(r request, m changeMark) error {
	var system string
	var future bool
	err := r.tx.QueryRow(r.ctx, `SELECT system_identifier::text,
			pg_snapshot_xmax($1::text::pg_snapshot) > pg_snapshot_xmax(pg_current_snapshot())
		FROM pg_control_system()`, m.Snapshot).Scan(&system, &future)
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok && strings.HasPrefix(pg.Code, "22") {
		return badRequest("changed_since must be a change_cursor of an earlier answer")
	}
	if err != nil {
		return err
	}
	if m.System != system || future {
		return errGone
	}
	return nil
}

func (r request) limit() (int, error) {
	v := r.query.Get("limit")
	if v == "" {
		return DefaultLimit, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > MaxLimit {
		return 0, badRequest("limit must be 1 to %d", MaxLimit)
	}
	return n, nil
}

type readingsPage struct {
	Readings     []Reading    `json:"readings"`
	Days         []changedDay `json:"days,omitempty"`    // changes only
	Deleted      []string     `json:"deleted,omitempty"` // changes only
	Next         *string      `json:"next_cursor"`
	ChangeCursor string       `json:"change_cursor"`
}

type changedDay struct {
	Metric string `json:"metric"`
	Day    string `json:"day"`
}

func (a *api) readings(r request) (any, error) {
	limit, err := r.limit()
	if err != nil {
		return nil, err
	}
	ids, names, err := r.metricIDs()
	if err != nil {
		return nil, err
	}
	since := r.query.Get("changed_since")
	// The hash leaves out the cursor and the limit, which may change between pages.
	question := sha256.Sum256(fmt.Appendf(nil, "%s|%s|%s|%s", r.query.Get("from"), r.query.Get("to"), strings.Join(names, ","), since))
	c := pageCursor{Query: hex.EncodeToString(question[:8])}
	if v := r.query.Get("cursor"); v != "" {
		var got pageCursor
		if !decode(v, &got) || got.Query != c.Query {
			return nil, badRequest("the cursor does not belong to this question, start again without it")
		}
		c = got
	} else if c.Change, err = a.mark(r); err != nil {
		return nil, err
	}
	unit := map[int16][2]string{}
	rows, _ := r.tx.Query(r.ctx, "SELECT id, name, unit FROM metric WHERE id = ANY($1)", ids)
	var id int16
	var name, u string
	if _, err := pgx.ForEachRow(rows, []any{&id, &name, &u}, func() error {
		unit[id] = [2]string{name, u}
		return nil
	}); err != nil {
		return nil, err
	}
	if since != "" {
		if r.query.Has("from") || r.query.Has("to") {
			return nil, badRequest("changed_since replaces from and to")
		}
		var m changeMark
		if !decode(since, &m) {
			return nil, badRequest("changed_since must be a change_cursor of an earlier answer")
		}
		if err := a.check(r, m); err != nil {
			return nil, err
		}
		return a.changes(r, c, m, ids, unit, limit)
	}
	from, to, err := r.period(1 << 30)
	if err != nil {
		return nil, err
	}
	first := c.After == nil
	after := key{}
	if !first {
		after = *c.After
	}
	rows, _ = r.tx.Query(r.ctx, `WITH shown AS MATERIALIZED (
			SELECT m.id AS metric_id, c.day, c.source_id
			FROM combined_day c JOIN metric m ON m.name = c.metric
			WHERE c.metric = ANY($1) AND c.day BETWEEN $2 AND $3)
		SELECT r.source_id, r.metric_id, r.start_at, r.end_at, r.value, r.offset_minutes, r.record_id, x.day
		FROM reading r JOIN tenant t ON t.id = r.tenant_id
		JOIN shown x ON x.metric_id = r.metric_id AND x.source_id = r.source_id
			AND x.day = local_day(r.start_at, r.offset_minutes, t.time_zone)
		WHERE r.deleted_at IS NULL AND r.metric_id = ANY($4)
			AND r.start_at >= ($2::date - 1)::timestamp AT TIME ZONE 'UTC' AND r.start_at < ($3::date + 2)::timestamp AT TIME ZONE 'UTC'
			AND ($5 OR (r.start_at, r.metric_id, r.source_id, r.record_id COLLATE "C") > ($6, $7, $8, $9 COLLATE "C"))
		ORDER BY r.start_at, r.metric_id, r.source_id, r.record_id COLLATE "C"
		LIMIT $10`, names, from, to, ids, first, after.At, after.Metric, after.Source, after.Record, limit+1)
	out := readingsPage{Readings: []Reading{}, ChangeCursor: encode(c.Change)}
	var last, sent key
	var x Reading
	var end, at time.Time
	_, err = pgx.ForEachRow(rows, []any{&x.SourceID, &id, &last.At, &end, &x.Value, &x.OffsetMinutes, &last.Record, &at}, func() error {
		if len(out.Readings) == limit {
			next := c
			next.After = &sent
			s := encode(next)
			out.Next = &s
			return nil
		}
		last.Metric, last.Source = id, x.SourceID
		sent = last
		out.Readings = append(out.Readings, reading(x, id, last, end, at, unit))
		return nil
	})
	return out, err
}

// reading fills in what the row does not say itself. The offset is copied, because the
// next row is scanned into the same place.
func reading(x Reading, metric int16, k key, end, at time.Time, unit map[int16][2]string) Reading {
	if x.OffsetMinutes != nil {
		v := *x.OffsetMinutes
		x.OffsetMinutes = &v
	}
	x.ID = readingID(x.SourceID, metric, k.At, k.Record)
	x.Metric, x.Unit = unit[metric][0], unit[metric][1]
	x.Start, x.End, x.Day = utc(k.At), utc(end), day(at)
	return x
}
