package readapi

import (
	"time"

	"github.com/jackc/pgx/v5"
)

// daysAtOnce is how many changed days are read in one query. A page may need several.
const daysAtOnce = 100

type dayKey struct {
	Metric int16
	Day    time.Time
}

// dayRef is a dayKey that can be compared, since times carry a location.
type dayRef struct {
	Metric int16
	Day    string
}

// changes returns, for every metric and day whose combined view changed since the mark,
// all readings it shows now and the ids of all others. Days are never split, so a page can
// hold more than limit readings when a single day has more.
func (a *api) changes(r request, c pageCursor, since changeMark, ids []int16, unit map[int16][2]string, limit int) (any, error) {
	out := readingsPage{Readings: []Reading{}, Days: []changedDay{}, Deleted: []string{}, ChangeCursor: encode(c.Change)}
	after := dayKey{Metric: c.Metric}
	if c.Day != "" {
		var err error
		if after.Day, err = time.Parse(time.DateOnly, c.Day); err != nil {
			return nil, badRequest("the cursor does not belong to this question, start again without it")
		}
	}
	first := c.Day == ""
	for {
		rows, _ := r.tx.Query(r.ctx, `SELECT metric_id, day FROM changed_day
			WHERE NOT pg_visible_in_snapshot(changed_xid, $1::text::pg_snapshot) AND metric_id = ANY($2) AND ($3 OR (metric_id, day) > ($4, $5))
			ORDER BY metric_id, day LIMIT $6`, since.Snapshot, ids, first, after.Metric, after.Day, daysAtOnce)
		days, err := pgx.CollectRows(rows, pgx.RowToStructByPos[dayKey])
		if err != nil {
			return nil, err
		}
		if len(days) == 0 {
			return out, nil
		}
		shown, hidden, err := a.dayReadings(r, days, unit)
		if err != nil {
			return nil, err
		}
		for _, d := range days {
			k := dayRef{d.Metric, day(d.Day)}
			if len(out.Days) > 0 && len(out.Readings)+len(shown[k]) > limit {
				next := c
				next.Metric, next.Day = after.Metric, day(after.Day)
				s := encode(next)
				out.Next = &s
				return out, nil
			}
			out.Days = append(out.Days, changedDay{unit[d.Metric][0], day(d.Day)})
			out.Readings = append(out.Readings, shown[k]...)
			out.Deleted = append(out.Deleted, hidden[k]...)
			after, first = d, false
		}
		if len(days) < daysAtOnce {
			return out, nil
		}
	}
}

// dayReadings reads every reading of the days, of all sources and deleted ones too, and
// sorts them into those the combined view shows and the ids of the others.
func (a *api) dayReadings(r request, days []dayKey, unit map[int16][2]string) (shown map[dayRef][]Reading, hidden map[dayRef][]string, err error) {
	metrics := make([]int16, len(days))
	dates := make([]time.Time, len(days))
	for i, d := range days {
		metrics[i], dates[i] = d.Metric, d.Day
	}
	// The view is asked per day, so its choice of source can use the index.
	rows, _ := r.tx.Query(r.ctx, `WITH d AS (
			SELECT d.metric_id, d.day, c.source_id FROM unnest($1::smallint[], $2::date[]) d (metric_id, day)
			JOIN metric m ON m.id = d.metric_id
			LEFT JOIN LATERAL (SELECT c.source_id FROM combined_day c WHERE c.metric = m.name AND c.day = d.day) c ON true)
		SELECT r.source_id, r.metric_id, r.start_at, r.end_at, r.value, r.offset_minutes, r.record_id, d.day,
			r.deleted_at IS NULL AND r.source_id IS NOT DISTINCT FROM d.source_id
		FROM d CROSS JOIN tenant t
		JOIN reading r ON r.metric_id = d.metric_id
			AND r.start_at >= (d.day - 1)::timestamp AT TIME ZONE 'UTC' AND r.start_at < (d.day + 2)::timestamp AT TIME ZONE 'UTC'
			AND local_day(r.start_at, r.offset_minutes, t.time_zone) = d.day
		ORDER BY r.start_at, r.metric_id, r.source_id, r.record_id COLLATE "C"`, metrics, dates)
	shown, hidden = map[dayRef][]Reading{}, map[dayRef][]string{}
	var x Reading
	var k key
	var metric int16
	var end, at time.Time
	var visible bool
	_, err = pgx.ForEachRow(rows, []any{&x.SourceID, &metric, &k.At, &end, &x.Value, &x.OffsetMinutes, &k.Record, &at, &visible}, func() error {
		d := dayRef{metric, day(at)}
		if visible {
			shown[d] = append(shown[d], reading(x, metric, k, end, at, unit))
		} else {
			hidden[d] = append(hidden[d], readingID(x.SourceID, metric, k.At, k.Record))
		}
		return nil
	})
	return shown, hidden, err
}
