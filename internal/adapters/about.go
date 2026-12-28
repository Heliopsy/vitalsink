package adapters

import (
	"github.com/heliopsy/vitalsink/internal/adapters/garmin"
	"github.com/heliopsy/vitalsink/internal/adapters/healthbridge"
	"github.com/heliopsy/vitalsink/internal/adapters/healthlog"
)

// Original explains the messages of an adapter to somebody who opens them years later,
// perhaps without vitalsink. It goes into the README of a download.
type Original struct {
	Title string
	Text  string            // the form, the times and the units
	Kinds map[string]string // what a kind holds, where its name does not say enough
}

// Originals needs one entry per adapter.
var Originals = map[string]Original{
	"generic": {
		Title: "Your own scripts and tools",
		Text: `JSON in the format "vitalsink-generic-1". Every value has its unit next to it, and every
time its offset from UTC.`,
		Kinds: map[string]string{"upload": "readings, sleep, workouts and deletions, as the script sent them"},
	},
	healthlog.Name: {
		Title: "Android phone: Health Connect through the app HealthLog Sync",
		Text: `JSON. "records" are single items of Health Connect, with its names, its codes and the app
and device they come from. "aggregates" are totals of a day. "deletes" are ids of items that
were deleted on the phone. Times are in UTC, with the offset in seconds next to them.
Masses are in grams, lengths in metres, water in litres, temperatures in degrees Celsius,
blood glucose in mmol/L, blood pressure in mmHg. Energy is in small calories: divide by
1000 for kcal. Only the "totals" of a workout have kcal, as the name "energyKcal" says.`,
		Kinds: map[string]string{"batch": "whatever was new on the phone, all types mixed, also food, cycle and mindfulness"},
	},
	healthbridge.Name: {
		Title: "iPhone: Apple Health through the app Health Bridge",
		Text: `JSON in the published format "health_bridge.batch.v1". "health_types" explains the types of
the message, and every sample has its unit. Times are in UTC. "metadata" says which device
and app measured something, and whether it is the total of a day ("daily_sum").`,
		Kinds: map[string]string{"batch.v1": "whatever was new on the phone, all types mixed, also food"},
	},
	garmin.Name: {
		Title: "Garmin Connect",
		Text: `The answers of Garmin as they came, mostly JSON with the names of Garmin. Names that end in
"GMT" are in UTC, those with "Local" in the time of the watch. Durations are in seconds,
distances in metres, weights in grams.`,
		Kinds: map[string]string{
			"activities": "lists of workouts",
			"":           "VO2 max per day and kind of sport, in mL/kg/min",
			"activity": "one workout: a .json file from the list, and next to it, with the same name, the recording of the watch " +
				"(.zip or .fit). FIT is the format of Garmin that most sports programs open",
		},
	},
}
