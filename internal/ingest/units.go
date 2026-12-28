package ingest

import (
	"maps"
	"slices"
)

// scale converts with (value - minus) * mul / div. Dividing by a round number is exact
// where multiplying by its inverse is not.
type scale struct{ minus, mul, div float64 }

var same = scale{0, 1, 1}

// units maps each unit of the metric table to the units that can be converted into it.
// Adapters translate their own spelling into these names. "cal" is missing on purpose:
// some sources mean kilocalories by it.
var units = map[string]map[string]scale{
	"bpm":         {"bpm": same},
	"breaths/min": {"breaths/min": same},
	"count":       {"count": same},
	"points":      {"points": same},
	"mL/kg/min":   {"mL/kg/min": same},
	"years":       {"years": same},
	"kg/m2":       {"kg/m2": same},
	"ms":          {"ms": same, "s": {0, 1000, 1}},
	"min":         {"min": same, "ms": {0, 1, 60_000}, "s": {0, 1, 60}, "h": {0, 60, 1}},
	"%":           {"%": same, "fraction": {0, 100, 1}},
	"degC":        {"degC": same, "degF": {32, 5, 9}, "K": {273.15, 1, 1}},
	"mmHg":        {"mmHg": same, "kPa": {0, 760, 101.325}},
	// Only right for glucose, with 180.156 g/mol.
	"mmol/L": {"mmol/L": same, "mg/dL": {0, 1, 18.0156}},
	"kg":     {"kg": same, "g": {0, 1, 1000}, "lb": {0, 0.45359237, 1}, "st": {0, 6.35029318, 1}},
	"m": {
		"m": same, "km": {0, 1000, 1}, "cm": {0, 1, 100}, "mm": {0, 1, 1000},
		"mi": {0, 1609.344, 1}, "yd": {0, 0.9144, 1}, "ft": {0, 0.3048, 1}, "in": {0, 0.0254, 1},
	},
	"kcal": {"kcal": same, "kJ": {0, 1, 4.184}, "J": {0, 1, 4184}},
	"mL":   {"mL": same, "L": {0, 1000, 1}, "fl_oz_us": {0, 29.5735295625, 1}},
}

// UnitsFor lists the units that can be converted into a unit of the metric table.
func UnitsFor(unit string) []string { return slices.Sorted(maps.Keys(units[unit])) }

const temperatureChange = "skin_temperature_change"

// convert returns false when it does not know the unit. It never guesses.
func convert(metric string, value float64, from, to string) (float64, bool) {
	s, ok := units[to][from]
	if !ok {
		return 0, false
	}
	if metric == temperatureChange {
		s.minus = 0 // a difference has no zero point: 1.8 degF warmer is 1 degC warmer
	}
	return (value - s.minus) * s.mul / s.div, true
}
