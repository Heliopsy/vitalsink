package web

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/adapters/garmin"
	"github.com/heliopsy/vitalsink/internal/adapters/healthbridge"
	"github.com/heliopsy/vitalsink/internal/adapters/healthlog"
	"github.com/heliopsy/vitalsink/internal/imports/apple"
	"github.com/heliopsy/vitalsink/internal/imports/garminfile"
	"github.com/heliopsy/vitalsink/internal/imports/google"
	"github.com/heliopsy/vitalsink/internal/imports/samsung"
	"github.com/heliopsy/vitalsink/internal/imports/xiaomi"
	"github.com/heliopsy/vitalsink/internal/imports/zepp"
)

// What a row takes in its table and all indexes, in bytes, measured with invented data. They
// are fixed numbers, because the average of a table is wrong for a person whose records have
// much shorter or longer names than those of others. TestEstimate fails if they stop being true.
const (
	perReading = 280 // and perLetter for each letter in the name of its record
	perLetter  = 4.6 // it is in the table and in two indexes with room to grow
	perSummary = 193
	perStage   = 136
	perSession = 500 // and its details
	perMessage = 500 // and the original
)

// holding is what one connection has sent. device is empty for Garmin and everything else
// without a token. unknown counts messages without a number of readings.
type holding struct {
	device, adapter                    string
	bytes, messages, readings, unknown int64
	last                               *time.Time
}

// holdings lists every connection of the person that has originals.
func holdings(ctx context.Context, tx pgx.Tx, v visitor) ([]holding, error) {
	// The first half reads only the index. The second adds messages that wait to be parsed:
	// they have no size yet, and an index of its own finds these few.
	rows, err := tx.Query(ctx, `SELECT credential_id::text, adapter, sum(size)::bigint, sum(messages)::bigint, sum(readings)::bigint, sum(unknown)::bigint, max(last) FROM (
			SELECT credential_id, adapter, coalesce(sum(stored_size), 0) AS size, count(*) AS messages,
				coalesce(sum(readings), 0) AS readings, count(*) FILTER (WHERE readings IS NULL) AS unknown, max(received_at) AS last
			FROM raw_message WHERE tenant_id = $1 GROUP BY credential_id, adapter
			UNION ALL
			SELECT credential_id, adapter, sum(pg_column_size(body)), 0, 0, 0, max(received_at) FROM raw_message
			WHERE tenant_id = $1 AND status <> 'parsed' AND stored_size IS NULL GROUP BY credential_id, adapter) m
		GROUP BY credential_id, adapter ORDER BY adapter, credential_id`, v.TenantID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (h holding, err error) {
		var id *string
		err = row.Scan(&id, &h.adapter, &h.bytes, &h.messages, &h.readings, &h.unknown, &h.last)
		if id != nil {
			h.device = *id
		}
		return h, err
	})
}

// values is an estimate of the space that everything read from the messages takes. Counting
// millions of readings would be too slow, but every daily summary knows how many it was made
// from. Not in it: insights and small tables, a few percent.
type values struct {
	known     bool             // false: there is no honest estimate
	expire    bool             // originals are deleted after a time
	byAdapter map[string]int64 // by the adapter that brought them
}

func estimate(ctx context.Context, tx pgx.Tx, v visitor) (values, error) {
	e := values{byAdapter: map[string]int64{}}
	// A metric without daily summaries hides its readings, and so do days that wait for theirs.
	// A few waiting days are normal, because devices send all the time.
	err := tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT FROM metric_setting WHERE tenant_id = $1 AND NOT daily)
			AND 4 * (SELECT count(*) FROM (SELECT DISTINCT source_id, metric_id, day FROM dirty_period WHERE tenant_id = $1) d)
				<= (SELECT count(*) FROM summary WHERE tenant_id = $1 AND hour_at IS NULL),
			EXISTS (SELECT FROM retention WHERE tenant_id = $1 AND original_days IS NOT NULL)`, v.TenantID).Scan(&e.known, &e.expire)
	if err != nil || !e.known {
		return e, err
	}
	// Readings behind a frozen summary are deleted. Hourly summaries are not counted either:
	// a day has one for each hour with a reading, so at most 24. The names of 20 records of the
	// last days stand for all of a source and metric.
	rows, err := tx.Query(ctx, `SELECT s.provider, (coalesce(sum(r.bytes), 0) + coalesce(sum(e.bytes), 0))::float8
		FROM source s
		LEFT JOIN (SELECT d.source_id, sum(d.readings * ($2::float8 + $3::float8 * coalesce(l.letters, 40)) + d.summaries * $4::float8) AS bytes
			FROM (SELECT source_id, metric_id, coalesce(sum(count) FILTER (WHERE NOT frozen), 0) AS readings,
					sum(1 + least(count, 24)) AS summaries, max(day) AS last
				FROM summary WHERE tenant_id = $1 AND hour_at IS NULL GROUP BY source_id, metric_id) d
			CROSS JOIN LATERAL (SELECT avg(octet_length(record_id)) AS letters FROM (SELECT record_id FROM reading
				WHERE tenant_id = $1 AND source_id = d.source_id AND metric_id = d.metric_id
					AND start_at >= (d.last - 2)::timestamp AT TIME ZONE 'UTC' LIMIT 20) x) l
			GROUP BY d.source_id) r ON r.source_id = s.id
		LEFT JOIN (SELECT e.source_id, sum($5::float8 + coalesce(pg_column_size(e.details), 0) + $6::float8 * g.stages) AS bytes
			FROM session e CROSS JOIN LATERAL (SELECT count(*) AS stages FROM session_stage g WHERE g.tenant_id = $1 AND g.session_id = e.id) g
			WHERE e.tenant_id = $1 GROUP BY e.source_id) e ON e.source_id = s.id
		WHERE s.tenant_id = $1 GROUP BY s.provider`, v.TenantID, perReading, perLetter, perSummary, perSession, perStage)
	if err != nil {
		return e, err
	}
	var provider string
	var bytes float64
	_, err = pgx.ForEachRow(rows, []any{&provider, &bytes}, func() error {
		e.byAdapter[adapterOf(provider)] += int64(bytes)
		return nil
	})
	return e, err
}

// adapterOf finds who brought the data of a provider.
func adapterOf(provider string) string {
	switch provider {
	case "health-connect":
		return healthlog.Name
	case "apple_health":
		return healthbridge.Name
	case "google_takeout":
		return google.Name
	case "samsung_health":
		return samsung.Name
	case "apple_health_export":
		return apple.Name
	case "mi_fitness":
		return xiaomi.Name
	case "zepp_life":
		return zepp.Name
	case "garmin_export":
		return garminfile.Name
	}
	return provider
}

// addSizes writes the sizes on the page. What belongs to no connection any more gets a line of
// its own.
func (p *devicesPage) addSizes(all []holding, e values, v visitor) {
	devices := slices.Concat(p.Active, p.Past)
	members := map[string]int{} // connections per adapter, also those that never sent anything
	for _, d := range devices {
		members[d.Adapter]++
		if !slices.ContainsFunc(all, func(h holding) bool { return h.device == d.ID }) {
			all = append(all, holding{device: d.ID, adapter: d.Adapter})
		}
	}
	if p.Garmin != nil && !slices.ContainsFunc(all, func(h holding) bool { return h.adapter == garmin.Name }) {
		all = append(all, holding{adapter: garmin.Name})
	}
	for adapter := range e.byAdapter {
		if members[adapter] == 0 && !slices.ContainsFunc(all, func(h holding) bool { return h.adapter == adapter }) {
			all = append(all, holding{adapter: adapter}) // all its messages were deleted
		}
	}
	slices.SortStableFunc(all, func(a, b holding) int { return strings.Compare(a.adapter, b.adapter) })
	sent := map[string]holding{} // per adapter
	for _, h := range all {
		if h.device == "" {
			members[h.adapter]++
		}
		s := sent[h.adapter]
		s.messages, s.readings, s.unknown = s.messages+h.messages, s.readings+h.readings, s.unknown+h.unknown
		sent[h.adapter] = s
	}

	// A value names its source and not the connection, so two phones of one kind share theirs
	// by how many values each has sent.
	line := func(h holding) string {
		s, own := sent[h.adapter], float64(e.byAdapter[h.adapter])
		switch {
		case members[h.adapter] == 1:
		case own == 0:
		case s.readings == 0 || s.unknown*20 > s.messages || e.expire:
			return onlyMessages(h.bytes)
		default:
			own *= float64(h.readings) / float64(s.readings)
		}
		if !e.known {
			return onlyMessages(h.bytes)
		}
		return about(h.bytes + h.messages*perMessage + int64(own))
	}
	byDevice := map[string]string{}
	var messages, total int64
	for _, h := range all {
		messages += h.bytes
		total += h.bytes + h.messages*perMessage
		switch {
		case h.device != "":
			byDevice[h.device] = line(h)
		case p.Garmin != nil && h.adapter == garmin.Name:
			p.Garmin.Size = line(h)
		default:
			p.Past = append(p.Past, device{Label: kindTitle(h.adapter), State: "not connected", LastData: v.clock(h.last), Size: line(h)})
		}
	}
	for _, list := range [][]device{p.Active, p.Past} {
		for i := range list {
			if d := &list[i]; d.ID != "" {
				d.Size = byDevice[d.ID]
			}
		}
	}
	for _, bytes := range e.byAdapter {
		total += bytes
	}
	if messages > 0 {
		p.Messages = size(messages)
	}
	if e.known && total > 0 {
		p.Total = about(total)
	}
}

func onlyMessages(bytes int64) string {
	if bytes == 0 {
		return size(0)
	}
	return size(bytes) + " of messages"
}

// size writes a number of bytes, with 1 MB as a million bytes.
func size(bytes int64) string {
	b, unit := float64(bytes), " GB"
	switch {
	case bytes == 0:
		return "nothing yet"
	case b < 1e3:
		return "less than 1 KB"
	case b < 999.5e3: // from here on it would round to 1,000 KB
		b, unit = b/1e3, " KB"
	case b < 999.5e6:
		b, unit = b/1e6, " MB"
	default:
		b /= 1e9
	}
	if b < 9.95 {
		return number(b, 1) + unit
	}
	return number(b, 0) + unit
}

// about writes an estimate with two digits that count.
func about(bytes int64) string {
	if bytes < 1000 {
		return size(bytes)
	}
	step := math.Pow10(int(math.Log10(float64(bytes))) - 1)
	return "about " + size(int64(math.Round(float64(bytes)/step)*step))
}
