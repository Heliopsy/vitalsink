package adapters

import (
	"github.com/heliopsy/vitalsink/internal/adapters/garmin"
	"github.com/heliopsy/vitalsink/internal/adapters/healthbridge"
	"github.com/heliopsy/vitalsink/internal/adapters/healthlog"
	"github.com/heliopsy/vitalsink/internal/imports/apple"
	"github.com/heliopsy/vitalsink/internal/imports/garminfile"
	"github.com/heliopsy/vitalsink/internal/imports/google"
	"github.com/heliopsy/vitalsink/internal/imports/keep"
	"github.com/heliopsy/vitalsink/internal/imports/samsung"
	"github.com/heliopsy/vitalsink/internal/imports/xiaomi"
	"github.com/heliopsy/vitalsink/internal/imports/zepp"
)

// Original explains the messages of an adapter to somebody who opens them years later,
// perhaps without vitalsink. It goes into the README of a download.
type Original struct {
	Title string
	Text  string            // the form, the times and the units
	Kinds map[string]string // what a kind holds, where its name does not say enough
}

const (
	keptFiles = `whole files that vitalsink does not show yet. "files" is a list. "name" is where
    the file was, "text" what is in it, or "data" in base64 if it is not text. A large file
    is cut: put the pieces with the same "name" together in the order of "part"`
	leftFiles = "no health data, only the names of what was not stored and how often it was there"
)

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
			"activity": "one workout: a .json file from the list, and next to it, with the same name, the recording of the watch " +
				"(.zip or .fit). FIT is the format of Garmin that most sports programs open",
			"vo2-max":           `the VO2 max in mL/kg/min of each day that has one. "generic" is running and walking`,
			"fitness-age":       "the fitness age in years, as Garmin saw it on the day in \"subject\"",
			"hydration":         "what you wrote down as drunk per day, in mL",
			"activity-detail":   "more about a workout than the list has. \"subject\" is its number, the \"activityId\"",
			"activity-workout":  "the planned workout behind a workout. \"subject\" is the number of the workout that was done",
			"body-battery":      "the Body Battery over the day, a few values from 0 to 100",
			"day-overview":      "sums and extremes of each day, in a newer form than daily-summary",
			"wellness-activity": "breathing exercises, meditation and similar",
			"weight-goal":       "your weight goals, in grams",
			"blood-oxygen":      "the blood oxygen of a day in %, with the time of each value",
			"food":              "the food that you wrote down, with your goals",
			"cycle":             "the menstrual cycle or pregnancy, as Garmin saw it on that day",
			"cycle-day":         "what you wrote down about the cycle on that day",
			"profile":           "your settings in Garmin Connect, such as units and language",
			"heart-rate-zones":  "your heart rate zones, in beats per minute",
			"activity-types":    "the names that Garmin has for kinds of sport",
		},
	},
	google.Name: {
		Title: "A file from Google Takeout: Google Health, Fitbit and Google Fit",
		Text: `Tables (CSV) and JSON as Google wrote them, cut into pieces. Each piece of a table starts
with the names of its columns, which mostly say the unit. A folder has the name of the
table. "json_" are files of Fitbit from before 2025, "fit_" those of Google Fit, "old_"
older tables. Times that end in Z are in UTC. Midnight in UTC in a table that starts with
"daily_" stands for the day, wherever you were.`,
		Kinds: map[string]string{"sleep": "nights with their stages, as rows of two tables", "json/sleep": `nights in the local time of "zone"`,
			"fit/points": "single values. Times are in nanoseconds since 1970, in UTC", keep.Kind: keptFiles, "left-out": leftFiles},
	},
	samsung.Name: {
		Title: "A file from Samsung Health: Download personal data",
		Text: `JSON. "tables" has rows of the tables of Samsung with their names and columns, and "files"
the curves that belong to these rows. Times are in UTC, either as text or in milliseconds
since 1970, and "time_offset" is the offset of the place. Distances are in metres,
durations in milliseconds, weights in kg.`,
		Kinds: map[string]string{"rows": `rows of all tables. "unread" has only names of what was not stored`, keep.Kind: keptFiles},
	},
	apple.Name: {
		Title: "A file from Apple Health: Export All Health Data",
		Text: `Elements of Apple's export.xml as they were, a piece in each file. "unit" is next to each
value, and every time has its offset from UTC. Added by vitalsink: "Night" around the
parts of one sleep, and "Session" around a workout with its heart rate and route (GPX).`,
		Kinds: map[string]string{"xml": "all types mixed, also those that vitalsink does not show", keep.Kind: keptFiles + ", such as electrocardiograms"},
	},
	xiaomi.Name: {
		Title: "A file from Xiaomi: the copy of Mi Fitness",
		Text: `JSON lists with a row of Xiaomi's tables in each item. "value" is as Xiaomi wrote it.
"time" and "updated" are in seconds since 1970, in UTC. In "value", "timezone" is the
offset from UTC in quarters of an hour. Distances are in metres, weights in kg, the parts
of a sleep in minutes.`,
		Kinds: map[string]string{"hlth_center_fitness_data": "single values and nights", "hlth_center_sport_record": "workouts",
			"hlth_center_aggregated_fitness_data": "totals of days", keep.Kind: keptFiles, "left": leftFiles},
	},
	zepp.Name: {
		Title: "A file from Huami: Zepp Life, Mi Fit or Zepp",
		Text: `Tables (CSV) as Huami wrote them, cut into pieces. Each piece of a table that is read starts
with the names of its columns. Times that end in +0000 are in UTC, and so are numbers with
ten digits, in seconds since 1970. Times without an offset are in the local time of the
band. Distances are in metres, weights in kg, heights in cm, the parts of a sleep in
minutes, energy in kcal.`,
		Kinds: map[string]string{"activity": "totals of days", "body": "values of a scale", "heartrate": "heart rate that somebody measured by hand",
			"sleep": "one row per night", "sport": "workouts", keep.Kind: keptFiles + ", such as the heart rate of the whole day (heartrate_auto)", "left": leftFiles},
	},
	garminfile.Name: {
		Title: "A file from Garmin: Export Your Data",
		Text: `Recordings of the watch as they were, in the FIT format of Garmin, and JSON lists with the
names of Garmin. Times in FIT files are in UTC. In the lists, names that end in "GMT" are in
UTC too, and numbers with 13 digits are milliseconds since 1970. Durations are in seconds,
distances in metres.`,
		Kinds: map[string]string{"monitoring": "FIT: pulse, stress, breathing and blood oxygen of about a day, about once a minute",
			"hrv": "FIT: heart rate variability of one night, every five minutes", "days": "totals of days", "sleep": "nights and naps",
			"readiness": "training readiness", "training-load": "training load", "endurance": "endurance score",
			keep.Kind: keptFiles + ", such as the other recordings and the list of workouts", "left": leftFiles},
	},
}
