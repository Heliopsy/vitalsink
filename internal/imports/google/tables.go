package google

import "strings"

// column is one value of a row.
type column struct {
	names        []string // Google has used more than one for some
	metric, unit string
}

// table is a CSV file with the columns timestamp and "data source".
type table struct {
	columns []column
	daily   bool // midnight in UTC stands for the calendar day, wherever the person was
	naive   bool // the same, written without a zone
	total   bool // the amount since the timestamp, one row per minute
	average bool // a row every few seconds, stored as one average per minute
}

func one(metric, unit string, names ...string) []column { return []column{{names, metric, unit}} }

var knownTables = map[string]table{
	"steps":                {columns: one("steps", "count", "steps"), total: true},
	"distance":             {columns: one("distance", "m", "distance"), total: true},
	"floors":               {columns: one("floors", "count", "floors"), total: true},
	"active_energy_burned": {columns: one("active_energy", "kcal", "kilocalories"), total: true},
	"active_minutes": {columns: []column{{[]string{"moderate"}, "moderate_activity", "min"},
		{[]string{"very"}, "vigorous_activity", "min"}}, total: true},
	"heart_rate":       {columns: one("heart_rate", "bpm", "beats per minute"), average: true},
	"weight":           {columns: one("weight", "g", "weight grams")},
	"height":           {columns: one("height", "mm", "height millimeters")},
	"body_fat":         {columns: one("body_fat", "%", "body fat percentage", "fat percentage")},
	"body_temperature": {columns: one("body_temperature", "degC", "temperature celsius")},

	"daily_resting_heart_rate":     {columns: one("resting_heart_rate", "bpm", "beats per minute"), daily: true},
	"daily_heart_rate_variability": {columns: one("hrv_rmssd", "ms", "average heart rate variability milliseconds"), daily: true},
	"daily_oxygen_saturation":      {columns: one("oxygen_saturation", "%", "average percentage"), daily: true},
	"daily_respiratory_rate":       {columns: one("respiratory_rate", "breaths/min", "breaths per minute"), daily: true},
	"daily_readiness":              {columns: one("readiness_score", "points", "score"), daily: true},
	kindSkin:                       {columns: one("skin_temperature_change", "degC", "nightly temperature celsius"), daily: true},

	"old/hrv":       {columns: one("hrv_rmssd", "ms", "rmssd"), daily: true, naive: true},
	"old/breathing": {columns: one("respiratory_rate", "breaths/min", "daily_respiratory_rate"), daily: true, naive: true},
	"old/spo2":      {columns: one("oxygen_saturation", "%", "average_value"), daily: true, naive: true},
}

const (
	kindSkin      = "daily_sleep_temperature_derivations" // minus the column with the usual value
	kindExercises = "userexercises"
	kindScores    = "usersleepscores"
)

// oldSeries are the JSON files with one value per time in UTC.
var oldSeries = map[string]column{
	oldJSON + "steps":              {metric: "steps", unit: "count"},
	oldJSON + "heart_rate":         {metric: "heart_rate", unit: "bpm"},
	oldJSON + "resting_heart_rate": {metric: "resting_heart_rate", unit: "bpm"},
}

// fitTypes are the types of Google Fit with one value per point.
var fitTypes = map[string]struct {
	metric, unit string
	total        bool
}{
	"com.google.step_count.delta":    {"steps", "count", true},
	"com.google.distance.delta":      {"distance", "m", true},
	"com.google.heart_rate.bpm":      {"heart_rate", "bpm", false},
	"com.google.weight":              {"weight", "kg", false},
	"com.google.body.fat.percentage": {"body_fat", "%", false},
}

const (
	estimate = "an estimate of Google, not measured"
	details  = "only the value of the day is read"
	other    = "not health data that fits here"
)

// leftOut says why something is not read on purpose. Everything else is not known.
var leftOut = map[string]string{
	"calories":                             estimate,
	"calories_in_heart_rate_zone":          estimate,
	"time_in_heart_rate_zone":              "follows from the heart rate",
	"daily_heart_rate_zones":               "follows from the heart rate",
	"active_zone_minutes":                  "follows from the heart rate",
	"heart_rate_variability":               details,
	"oxygen_saturation":                    details,
	"respiratory_rate_sleep_summary":       details,
	"activity_level":                       other,
	"sedentary_period":                     other,
	"cardio_load":                          other,
	"cardio_load_observed_interval":        other,
	"live_pace":                            other,
	"swim_lengths_data":                    other,
	"gps_location":                         "routes, not read yet",
	oldJSON + "calories":                   estimate,
	oldJSON + "weight":                     "the file does not name the unit",
	oldJSON + "exercise":                   "the file does not name the time zone",
	oldJSON + "distance":                   "the file does not name the unit",
	oldJSON + "time_in_heart_rate_zones":   "follows from the heart rate",
	oldJSON + "sedentary_minutes":          other,
	oldJSON + "lightly_active_minutes":     other,
	oldJSON + "estimated_oxygen_variation": details,
	"heart rate variability":               details,
	"oxygen saturation (spo2)":             details,
	"active zone minutes (azm)":            "follows from the heart rate",
	"fit/calories.expended":                estimate,
	"fit/calories.bmr":                     estimate,
	"fit/sleep.segment":                    "only the whole night is read",
}

// personal folders are never read or stored, except for the time zone in the profile.
var personal = map[string]bool{
	"social": true, "your profile": true, "user profile": true, "commerce": true, "notification settings": true,
	"email notifications settings": true, "inappnotifications": true, "device events": true, "userdemographicdata": true,
	"account changes": true, "fitbit premium": true, "paired devices": true, "user security data": true, "discover": true,
	"guided programs": true, "email notifications": true,
}

func isPersonal(folder string) bool {
	return personal[strings.TrimSuffix(strings.ToLower(folder), tables)]
}

var personalTables = map[string]bool{
	"userdemographicdata": true, "userprofiledata": true, "userlocationcountry": true, "userappsettingdata": true,
	"userlegacysettingdata": true, "userprofile": true,
}
