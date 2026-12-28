package garmin

import "net/url"

// more is a kind of data that the hourly sync does not wait for. days, once and activity say
// what one request is about.
type more struct {
	kind     string
	name     string // for people
	days     int    // how many days one request covers
	latest   bool   // the answer has only the last value up to the last of these days
	once     bool   // not about a time, such as a setting
	activity bool   // about one activity
	shown    bool   // the pages have it, so its history does not wait for the import
	path     func(from, to, today string) (string, url.Values)
}

func dates(path string) func(from, to, today string) (string, url.Values) {
	return func(from, to, _ string) (string, url.Values) { return path + from + "/" + to, nil }
}

func dateQuery(path string) func(from, to, today string) (string, url.Values) {
	return func(from, to, _ string) (string, url.Values) {
		return path, url.Values{"startDate": {from}, "endDate": {to}}
	}
}

func date(path string) func(from, to, today string) (string, url.Values) {
	return func(_, to, _ string) (string, url.Values) { return path + to, nil }
}

func fixed(path string) func(from, to, today string) (string, url.Values) {
	return func(_, _, _ string) (string, url.Values) { return path, nil }
}

// moreKinds are in the order in which their history is fetched. Together with fetch they are
// all that a personal key can read, but for the copies listed in docs/garmin.md.
var moreKinds = []more{
	{kind: kindVO2Max, name: "VO2 max", days: 28, shown: true, path: dates("/metrics-service/metrics/maxmet/daily/")},
	{kind: kindFitnessAge, name: "fitness age", days: 7, latest: true, shown: true, path: date("/fitnessage-service/fitnessage/v2/")},
	{kind: kindHydration, name: "drinks", days: 28, shown: true, path: dates("/usersummary-service/stats/hydration/daily/")},
	{kind: "activity-detail", name: "details of workouts", activity: true, path: func(id, _, _ string) (string, url.Values) {
		return "/activity-service/activity/" + id, nil
	}},
	{kind: "activity-workout", name: "planned workouts", activity: true, path: func(id, _, _ string) (string, url.Values) {
		return "/activity-service/activity/" + id + "/workouts", nil
	}},
	{kind: "body-battery", name: "Body Battery over the day", days: 28, path: dateQuery("/wellness-service/wellness/bodyBattery/reports/daily")},
	{kind: "day-overview", name: "overview of the day", days: 28, path: dateQuery("/usersummary-service/v2/dailysummaries")},
	{kind: "wellness-activity", name: "breathing exercises and similar", days: 28, path: dates("/wellnessactivity-service/activity/summary/range/")},
	{kind: "weight-goal", name: "weight goals", days: 28, path: dates("/goal-service/goal/user/effective/weightgoal/")},
	{kind: "blood-oxygen", name: "blood oxygen over the day", days: 1, path: date("/wellness-service/wellness/daily/spo2acclimation/")},
	{kind: "food", name: "food", days: 1, path: date("/nutrition-service/food/logs/")},
	{kind: "cycle", name: "cycle", days: 1, path: date("/periodichealth-service/menstrualcycle/summary/")},
	{kind: "cycle-day", name: "cycle diary", days: 1, path: func(_, to, today string) (string, url.Values) {
		return "/periodichealth-service/menstrualcycle/dayview/" + to, url.Values{"todayDate": {today}, "includeAnalysis": {"true"}}
	}},
	{kind: "profile", name: "profile", once: true, path: fixed("/userprofile-service/userprofile/settings")},
	{kind: "heart-rate-zones", name: "heart rate zones", once: true, path: fixed("/biometric-service/heartRateZones/v2")},
	{kind: "activity-types", name: "names of sports", once: true, path: fixed("/activity-service/activity/activityTypes/simple")},
}

// Kinds are all kinds of originals that this adapter stores.
func Kinds() []string {
	out := []string{kindHeartRate, kindDay, kindSleep, kindHRV, kindWeight, kindActivities, kindActivity}
	for _, m := range moreKinds {
		out = append(out, m.kind)
	}
	return out
}

func nameOf(kind string) string {
	for _, m := range moreKinds {
		if m.kind == kind {
			return m.name
		}
	}
	return kind
}

func kept(kind string) bool {
	for _, m := range moreKinds {
		if m.kind == kind {
			return !m.shown
		}
	}
	return false
}
