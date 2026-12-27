package db_test

import (
	"testing"

	"github.com/thereisnotime/vitalsink/internal/testdb"
)

// spec: health-data/Local time
func TestLocalDay(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	app := testdb.Pool(t, d.AppURL)
	for _, c := range []struct {
		at     string
		offset *int
		want   string
	}{
		{"2026-06-01 22:30Z", new(120), "2026-06-02"},
		{"2026-06-01 02:30Z", new(-300), "2026-05-31"},
		{"2026-06-01 20:59Z", nil, "2026-06-01"}, // Sofia, UTC+3 in summer
		{"2026-06-01 21:00Z", nil, "2026-06-02"},
		{"2026-10-24 21:00Z", nil, "2026-10-25"}, // the 25-hour day starts
		{"2026-10-25 21:59Z", nil, "2026-10-25"}, // and still runs 24 hours later
		{"2026-10-25 22:00Z", nil, "2026-10-26"},
	} {
		var got string
		err := app.QueryRow(t.Context(), "SELECT local_day($1::text::timestamptz, $2::smallint, 'Europe/Sofia')::text", c.at, c.offset).Scan(&got)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v, want %s", c.at, got, err, c.want)
		}
	}
}
