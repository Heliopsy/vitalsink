package web

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/adapters/garmin"
)

// holding is what one connection has stored: its originals, compressed. The values read from
// them name a source and not the connection, so nobody can say exactly whose they are.
type holding struct {
	device, adapter string // device is empty for Garmin and everything else without a token
	bytes           int64
	last            *time.Time
}

// holdings lists every connection of the person that has originals.
func holdings(ctx context.Context, tx pgx.Tx, v visitor) ([]holding, error) {
	// The first half reads only the index. The second adds messages that wait to be parsed:
	// they have no size yet, and an index of its own finds these few.
	rows, err := tx.Query(ctx, `SELECT credential_id::text, adapter, sum(size)::bigint, max(last) FROM (
			SELECT credential_id, adapter, coalesce(sum(stored_size), 0) AS size, max(received_at) AS last FROM raw_message
			WHERE tenant_id = $1 GROUP BY credential_id, adapter
			UNION ALL
			SELECT credential_id, adapter, sum(pg_column_size(body)), max(received_at) FROM raw_message
			WHERE tenant_id = $1 AND status <> 'parsed' AND stored_size IS NULL GROUP BY credential_id, adapter) m
		GROUP BY credential_id, adapter ORDER BY adapter, credential_id`, v.TenantID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (h holding, err error) {
		var id *string
		err = row.Scan(&id, &h.adapter, &h.bytes, &h.last)
		if id != nil {
			h.device = *id
		}
		return h, err
	})
}

// addSizes writes the sizes on the page. What belongs to no connection any more gets a line of
// its own, so that the lines add up to the total.
func (p *devicesPage) addSizes(all []holding, v visitor) {
	byDevice := map[string]int64{}
	var garminBytes, total int64
	for _, h := range all {
		total += h.bytes
		switch {
		case h.device != "":
			byDevice[h.device] += h.bytes
		case p.Garmin != nil && h.adapter == garmin.Name:
			garminBytes = h.bytes
		default:
			p.Past = append(p.Past, device{Label: kindTitle(h.adapter), State: "not connected", LastData: v.clock(h.last), Size: size(h.bytes)})
		}
	}
	for _, list := range [][]device{p.Active, p.Past} {
		for i := range list {
			if d := &list[i]; d.ID != "" {
				d.Size = size(byDevice[d.ID])
			}
		}
	}
	if p.Garmin != nil {
		p.Garmin.Size = size(garminBytes)
	}
	p.Total = size(total)
}

// size writes a number of bytes, with 1 MB as a million bytes.
func size(bytes int64) string {
	b := float64(bytes)
	switch {
	case bytes == 0:
		return "nothing yet"
	case b < 1e3:
		return "less than 1 KB"
	case b < 999.5e3: // from here on it would round to 1,000 KB
		return number(b/1e3, 0) + " KB"
	case b < 999.95e6:
		return number(b/1e6, 1) + " MB"
	default:
		return number(b/1e9, 1) + " GB"
	}
}
