package ingest

import (
	"math"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/thereisnotime/vitalsink/internal/testdb"
)

// spec: health-data/One format
func TestConvert(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		metric   string
		value    float64
		from, to string
		want     float64
	}{
		{"weight", 72500, "g", "kg", 72.5},
		{"weight", 72.5, "kg", "kg", 72.5},
		{"weight", 100, "lb", "kg", 45.359237},
		{"weight", 10, "st", "kg", 63.5029318},
		{"height", 180, "cm", "m", 1.8},
		{"height", 6, "ft", "m", 1.8288},
		{"height", 70, "in", "m", 1.778},
		{"distance", 1.5, "km", "m", 1500},
		{"distance", 2, "mi", "m", 3218.688},
		{"distance", 100, "yd", "m", 91.44},
		{"distance", 2500, "mm", "m", 2.5},
		{"active_energy", 418.4, "kJ", "kcal", 100},
		{"active_energy", 4184, "J", "kcal", 1},
		{"blood_glucose", 90.078, "mg/dL", "mmol/L", 5},
		{"blood_pressure_systolic", 16, "kPa", "mmHg", 120.00986},
		{"body_temperature", 98.6, "degF", "degC", 37},
		{"body_temperature", 310.15, "K", "degC", 37},
		{"skin_temperature_change", 1.8, "degF", "degC", 1},
		{"skin_temperature_change", 0.5, "K", "degC", 0.5},
		{"oxygen_saturation", 0.97, "fraction", "%", 97},
		{"moderate_activity", 90, "s", "min", 1.5},
		{"moderate_activity", 1.5, "h", "min", 90},
		{"moderate_activity", 90_000, "ms", "min", 1.5},
		{"hrv_rmssd", 0.042, "s", "ms", 42},
		{"hydration", 1.5, "L", "mL", 1500},
		{"hydration", 10, "fl_oz_us", "mL", 295.735295625},
	} {
		got, ok := convert(c.metric, c.value, c.from, c.to)
		if !ok || math.Abs(got-c.want) > 1e-5 {
			t.Errorf("%s: %v %s is %v %s, %v, want %v", c.metric, c.value, c.from, got, c.to, ok, c.want)
		}
	}
	for _, unit := range []string{"", "KG", "cal", "stones"} {
		if _, ok := convert("weight", 1, unit, "kg"); ok {
			t.Errorf("unit %q was guessed", unit)
		}
	}
}

// The metric table and the Go side must not drift apart.
func TestUnitsMatchTheCatalogue(t *testing.T) {
	t.Parallel()
	app := testdb.Pool(t, testdb.New(t).AppURL)
	rows, err := app.Query(t.Context(), "SELECT name, unit FROM metric")
	if err != nil {
		t.Fatal(err)
	}
	used, names := map[string][]string{}, map[string]bool{}
	var name, unit string
	if _, err := pgx.ForEachRow(rows, []any{&name, &unit}, func() error {
		used[unit] = append(used[unit], name)
		names[name] = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for unit, metrics := range used {
		if units[unit][unit] != same {
			t.Errorf("%v use the unit %q, which Go does not know", metrics, unit)
		}
	}
	for unit := range units {
		if used[unit] == nil {
			t.Errorf("no metric uses the unit %q", unit)
		}
	}
	// Names with special treatment.
	for _, name := range []string{temperatureChange, Sleep + "_duration", Workout + "_duration"} {
		if !names[name] {
			t.Errorf("%s is not in the catalogue", name)
		}
	}
	if m := used["mmol/L"]; len(m) != 1 || m[0] != "blood_glucose" {
		t.Errorf("mg/dL is only converted right for glucose, but %v use mmol/L", m)
	}
}
