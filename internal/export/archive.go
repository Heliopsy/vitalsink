package export

import (
	"archive/zip"
	"context"
	_ "embed"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

//go:embed archive.txt
var readme string

// Archive writes a ZIP file with all health data of one tenant: spreadsheets,
// the lines of Write, and the originals. Without an error the file is complete. After an error
// it lacks the table of contents at its end, and no program opens it. tx must be a snapshot.
func Archive(ctx context.Context, tx pgx.Tx, tenantID, name string, zone *time.Location, out io.Writer) error {
	a := archive{ctx: ctx, tx: tx, tenant: tenantID, zone: zone, now: time.Now(), zip: zip.NewWriter(out)}
	w, err := a.file("README.txt", a.now)
	if err != nil {
		return err
	}
	made := a.now.In(zone).Format("2006-01-02 15:04")
	if _, err := io.WriteString(w, strings.NewReplacer("{name}", name, "{made}", made, "{zone}", zone.String()).Replace(readme)); err != nil {
		return err
	}
	for _, write := range []func() error{a.days, a.readings, a.sleep, a.workouts, a.complete, a.originals} {
		if err := write(); err != nil {
			return err
		}
	}
	return a.zip.Close()
}

type archive struct {
	ctx    context.Context
	tx     pgx.Tx
	tenant string
	zone   *time.Location
	now    time.Time
	zip    *zip.Writer
}

// file starts a file and sends what was written before, so that the browser is never left
// waiting while the database looks for the first row.
func (a archive) file(name string, changed time.Time) (io.Writer, error) {
	w, err := a.zip.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: changed.UTC()})
	if err != nil {
		return nil, err
	}
	return w, a.zip.Flush()
}

// table writes one spreadsheet. The query gets the tenant as $1, and row reads one of its rows.
func (a archive) table(name, header, sql string, row func(pgx.Rows) ([]string, error)) error {
	f, err := a.file(name, a.now)
	if err != nil {
		return err
	}
	// Without this mark, Excel does not read the file as UTF-8.
	if _, err := io.WriteString(f, "\ufeff"); err != nil {
		return err
	}
	w := csv.NewWriter(f)
	if err := w.Write(strings.Split(header, ",")); err != nil {
		return err
	}
	rows, err := a.tx.Query(a.ctx, sql, a.tenant)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		cells, err := row(rows)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if err := w.Write(cells); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	w.Flush()
	return w.Error()
}

// sourceName names the source o as a person knows it.
const sourceName = "coalesce(nullif(concat_ws(' / ', nullif(o.device, ''), nullif(o.app, '')), ''), o.provider)"

func (a archive) days() error {
	return a.table("daily-summaries.csv", "day,metric,unit,average,lowest,highest,total,count,source",
		`SELECT s.day::text, m.name, m.unit, CASE WHEN m.kind <> 'total' THEN s.avg END, s.min, s.max,
			CASE WHEN m.kind = 'total' THEN s.sum END, s.count, `+sourceName+`
		FROM summary s JOIN metric m ON m.id = s.metric_id JOIN source o ON o.tenant_id = s.tenant_id AND o.id = s.source_id
		WHERE s.tenant_id = $1 AND s.hour_at IS NULL ORDER BY s.day, m.name, s.source_id`,
		func(r pgx.Rows) ([]string, error) {
			var day, metric, unit, source string
			var avg, low, high, sum *float64
			var count int
			err := r.Scan(&day, &metric, &unit, &avg, &low, &high, &sum, &count, &source)
			return []string{day, metric, unit, rounded(avg), number(low), number(high), number(sum), strconv.Itoa(count), text(source)}, err
		})
}

func (a archive) readings() error {
	return a.table("readings.csv", "start,end,start_utc,metric,value,unit,source",
		`SELECT r.start_at, r.end_at, r.offset_minutes, m.name, r.value, m.unit, `+sourceName+`
		FROM reading r JOIN metric m ON m.id = r.metric_id JOIN source o ON o.tenant_id = r.tenant_id AND o.id = r.source_id
		WHERE r.tenant_id = $1 AND r.deleted_at IS NULL ORDER BY r.start_at`,
		func(r pgx.Rows) ([]string, error) {
			var start, end time.Time
			var offset *int
			var metric, unit, source string
			var value float64
			err := r.Scan(&start, &end, &offset, &metric, &value, &unit, &source)
			return append(a.times(start, end, offset), metric, number(&value), unit, text(source)), err
		})
}

func (a archive) sleep() error {
	return a.table("sleep.csv", "start,end,start_utc,minutes,asleep_minutes,light_minutes,deep_minutes,rem_minutes,awake_minutes,source",
		`SELECT s.start_at, s.end_at, s.offset_minutes, s.details->'totals', g.asleep, g.light, g.deep, g.rem, g.awake, `+sourceName+`
		FROM session s JOIN source o ON o.tenant_id = s.tenant_id AND o.id = s.source_id
		CROSS JOIN LATERAL (
			SELECT sum(m) FILTER (WHERE stage IN ('sleeping', 'light', 'deep', 'rem')) AS asleep, sum(m) FILTER (WHERE stage = 'light') AS light,
				sum(m) FILTER (WHERE stage = 'deep') AS deep, sum(m) FILTER (WHERE stage = 'rem') AS rem,
				sum(m) FILTER (WHERE stage IN ('awake', 'awake_in_bed', 'out_of_bed')) AS awake
			FROM (SELECT stage, extract(epoch FROM end_at - start_at)::float8 / 60 AS m FROM session_stage
				WHERE tenant_id = s.tenant_id AND session_id = s.id AND deleted_at IS NULL) x) g
		WHERE s.tenant_id = $1 AND s.kind = 'sleep' AND s.deleted_at IS NULL ORDER BY s.start_at`,
		func(r pgx.Rows) ([]string, error) {
			var start, end time.Time
			var offset *int
			var totals []byte
			var stages [5]*float64
			var source string
			err := r.Scan(&start, &end, &offset, &totals, &stages[0], &stages[1], &stages[2], &stages[3], &stages[4], &source)
			if stages == [5]*float64{} {
				// Some sources give the sum of each stage but not when it was.
				given := numbers(totals)
				for i, name := range []string{"asleep_s", "light_s", "deep_s", "rem_s", "awake_s"} {
					if v := given[name]; v != nil {
						minutes := *v / 60
						stages[i] = &minutes
					}
				}
			}
			cells := append(a.times(start, end, offset), minutes(start, end))
			for _, s := range stages {
				cells = append(cells, rounded(s))
			}
			return append(cells, text(source)), err
		})
}

func (a archive) workouts() error {
	return a.table("workouts.csv", "start,end,start_utc,activity,minutes,distance_m,energy_kcal,average_pulse,highest_pulse,climbed_m,source",
		`SELECT s.start_at, s.end_at, s.offset_minutes, coalesce(s.activity, ''), s.details->'totals', `+sourceName+`
		FROM session s JOIN source o ON o.tenant_id = s.tenant_id AND o.id = s.source_id
		WHERE s.tenant_id = $1 AND s.kind = 'workout' AND s.deleted_at IS NULL ORDER BY s.start_at`,
		func(r pgx.Rows) ([]string, error) {
			var start, end time.Time
			var offset *int
			var activity, source string
			var totals []byte
			err := r.Scan(&start, &end, &offset, &activity, &totals, &source)
			cells := append(a.times(start, end, offset), text(activity), minutes(start, end))
			given := numbers(totals)
			for _, name := range []string{"distance_m", "energy_kcal", "avg_hr", "max_hr", "elevation_gain_m"} {
				cells = append(cells, number(given[name]))
			}
			return append(cells, text(source)), err
		})
}

func (a archive) complete() error {
	w, err := a.file("complete.jsonl", a.now)
	if err != nil {
		return err
	}
	return lines(a.ctx, a.tx, a.tenant, w)
}

// originals writes one file per message. Its name comes from us, never from the device.
func (a archive) originals() error {
	rows, err := a.tx.Query(a.ctx, "SELECT id::text, received_at, body FROM raw_message WHERE tenant_id = $1 ORDER BY received_at, id", a.tenant)
	if err != nil {
		return err
	}
	var id string
	var at time.Time
	var body pgtype.DriverBytes
	_, err = pgx.ForEachRow(rows, []any{&id, &at, &body}, func() error {
		ending := ".bin"
		if json.Valid(body) {
			ending = ".json"
		}
		w, err := a.file("originals/"+at.UTC().Format(time.DateOnly)+"/"+id+ending, at)
		if err != nil {
			return err
		}
		_, err = w.Write(body)
		return err
	})
	if err != nil {
		return fmt.Errorf("originals: %w", err)
	}
	return nil
}

// times returns start and end in local time, and the start in UTC because an hour in autumn
// has the same local time twice.
func (a archive) times(start, end time.Time, offset *int) []string {
	zone := a.zone
	if offset != nil {
		zone = time.FixedZone("", *offset*60)
	}
	return []string{start.In(zone).Format(time.DateTime), end.In(zone).Format(time.DateTime), start.UTC().Format(time.DateTime)}
}

func minutes(start, end time.Time) string {
	m := end.Sub(start).Minutes()
	return rounded(&m)
}

func number(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}

// rounded is for what we calculated ourselves.
func rounded(v *float64) string {
	if v == nil {
		return ""
	}
	r := math.Round(*v*1000) / 1000
	return number(&r)
}

// numbers reads the totals of a session. A source could send anything, so all but numbers is left out.
func numbers(body []byte) map[string]*float64 {
	var all map[string]any
	out := map[string]*float64{}
	if json.Unmarshal(body, &all) != nil {
		return out
	}
	for k, v := range all {
		if f, ok := v.(float64); ok {
			out[k] = &f
		}
	}
	return out
}

// text makes what a device sent safe for a spreadsheet, which would run a cell that starts
// like a formula. In some countries a semicolon starts a new cell, so it cannot stay either.
func text(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == ';' || unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if s != "" && strings.ContainsRune("=+-@＝＋－＠", []rune(s)[0]) {
		return "'" + s
	}
	return s
}
