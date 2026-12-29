package readapi

import (
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

// Metric is one metric with daily figures.
type Metric struct {
	Name     string `json:"name"`
	Unit     string `json:"unit"`
	Kind     string `json:"kind"`
	FirstDay string `json:"first_day"`
	LastDay  string `json:"last_day"`
	Days     int    `json:"days"`
}

func (a *api) metrics(r request) (any, error) {
	out := struct {
		TimeZone string   `json:"time_zone"`
		Metrics  []Metric `json:"metrics"`
	}{Metrics: []Metric{}}
	if err := r.tx.QueryRow(r.ctx, "SELECT time_zone FROM tenant").Scan(&out.TimeZone); err != nil {
		return nil, err
	}
	rows, _ := r.tx.Query(r.ctx, `SELECT m.name, m.unit, m.kind, min(s.day), max(s.day), count(DISTINCT s.day)
		FROM summary s JOIN metric m ON m.id = s.metric_id WHERE s.hour_at IS NULL
		GROUP BY m.name, m.unit, m.kind ORDER BY m.name`)
	var m Metric
	var first, last time.Time
	_, err := pgx.ForEachRow(rows, []any{&m.Name, &m.Unit, &m.Kind, &first, &last, &m.Days}, func() error {
		m.FirstDay, m.LastDay = day(first), day(last)
		out.Metrics = append(out.Metrics, m)
		return nil
	})
	return out, err
}

// Day is the figure of one metric on one local day, from the source the web app shows.
type Day struct {
	ID        string   `json:"id"`
	Metric    string   `json:"metric"`
	Day       string   `json:"day"`
	Unit      string   `json:"unit"`
	Kind      string   `json:"kind"`
	Value     float64  `json:"value"`
	Aggregate string   `json:"aggregate"` // sum or mean
	Min       *float64 `json:"min"`
	Max       *float64 `json:"max"`
	Count     int      `json:"count"`
	Source    Source   `json:"source"`
}

func (a *api) days(r request) (any, error) {
	from, to, err := r.period(maxDays)
	if err != nil {
		return nil, err
	}
	_, names, err := r.metricIDs()
	if err != nil {
		return nil, err
	}
	rows, _ := r.tx.Query(r.ctx, `SELECT metric, unit, kind, day, sum, avg, min, max, count, source_id, provider, device, app
		FROM combined_day WHERE metric = ANY($1) AND day BETWEEN $2 AND $3 ORDER BY day, metric`, names, from, to)
	out := struct {
		Days []Day `json:"days"`
	}{[]Day{}}
	var d Day
	var at time.Time
	var sum float64
	var avg *float64
	_, err = pgx.ForEachRow(rows, []any{&d.Metric, &d.Unit, &d.Kind, &at, &sum, &avg, &d.Min, &d.Max, &d.Count,
		&d.Source.ID, &d.Source.Provider, &d.Source.Device, &d.Source.App}, func() error {
		d.Day = day(at)
		d.ID = d.Metric + ":" + d.Day
		// A total adds up over the day. A sample or score is an average of its moments.
		d.Value, d.Aggregate = sum, "sum"
		if d.Kind != "total" && avg != nil {
			d.Value, d.Aggregate = *avg, "mean"
		}
		out.Days = append(out.Days, d)
		return nil
	})
	return out, err
}

// Insight is one result of a formula, as described in docs/insights.md.
type Insight struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Subject        string          `json:"subject"`
	Day            string          `json:"day"`
	FormulaVersion int             `json:"formula_version"`
	Result         json.RawMessage `json:"result"`
}

func (a *api) insights(r request) (any, error) {
	from, to, err := r.period(maxDays)
	if err != nil {
		return nil, err
	}
	names, err := r.list("names")
	if err != nil {
		return nil, err
	}
	rows, _ := r.tx.Query(r.ctx, `SELECT name, subject, day, formula_version, result FROM insight
		WHERE day BETWEEN $1 AND $2 AND ($3::text[] IS NULL OR name = ANY($3)) ORDER BY day, name, subject`, from, to, names)
	out := struct {
		Insights []Insight `json:"insights"`
	}{[]Insight{}}
	var i Insight
	var at time.Time
	_, err = pgx.ForEachRow(rows, []any{&i.Name, &i.Subject, &at, &i.FormulaVersion, &i.Result}, func() error {
		i.Day = day(at)
		i.ID = i.Name + ":" + i.Subject + ":" + i.Day
		i.Result = append(json.RawMessage(nil), i.Result...)
		out.Insights = append(out.Insights, i)
		return nil
	})
	return out, err
}
