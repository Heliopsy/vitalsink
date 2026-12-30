package web

import (
	"html/template"
	"slices"

	"github.com/heliopsy/vitalsink/internal/imports/apple"
	"github.com/heliopsy/vitalsink/internal/imports/garminfile"
	"github.com/heliopsy/vitalsink/internal/imports/google"
	"github.com/heliopsy/vitalsink/internal/imports/samsung"
	"github.com/heliopsy/vitalsink/internal/imports/xiaomi"
	"github.com/heliopsy/vitalsink/internal/imports/zepp"
)

// This file holds everything the page about old data says. Where each fact comes from is
// listed in docs/backfill.md. Leave out what is not confirmed there.

const importPath = "/devices/import"

// oldSource is one maker or app that can give back old data.
type oldSource struct {
	Slug, Title, Text, Icon string
	Format                  string // the reader of its file, empty if there is none
	// Live means that no file is needed, because connecting also brings the history.
	Live bool
	// Things are the ones in clients.go whose steps lead here.
	Things         []string
	Takes, Expires template.HTML
	Steps          []template.HTML
	Arrives        []template.HTML
	Missing        []template.HTML
}

const (
	takeout  = `<a href="https://takeout.google.com/" rel="noreferrer" target="_blank">Google Takeout</a>`
	pastData = `<b>past data</b>`
)

var oldSources = []oldSource{
	{Slug: "google-health", Title: "Google Health and Fitbit", Text: "A file from Google, for Fitbit and Pixel Watch", Things: []string{"fitbit"}, Icon: "watch", Format: google.Name,
		Takes:   "Minutes to a few days. Google sends an email.",
		Expires: "About 7 days after it is ready. After that, ask for a new one.",
		Steps: []template.HTML{
			"Open " + takeout + " and sign in with the Google account of your Fitbit or Pixel Watch.",
			"Tap <b>Deselect all</b>. Then scroll down to <b>Google Health</b> and select only that. It can still be called <b>Fitbit</b>. A period cannot be chosen, you always get everything.",
			"Tap <b>Next step</b>. Choose <b>Export once</b>, the file type <b>.zip</b> and the largest size, so that you get one file. Tap <b>Create export</b>.",
			"Wait for the email and download the file. Do not unpack it. If there are several files, upload one after the other.",
		},
		Arrives: []template.HTML{
			"Steps, distance, floors, active energy and active minutes.",
			"Heart rate as one average per minute, resting heart rate, heart rate variability, oxygen, breathing rate and skin temperature.",
			"Sleep with its stages, sleep score, readiness, workouts as summaries, weight, height and body fat.",
		},
		Missing: []template.HTML{
			"Kept, but not shown yet: routes, cycle, food, stress, all kinds of details, and calories, which Google estimates from your profile also without a watch.",
			"The same for weight from before 2025, if it is only in the older files. They do not say whether it is in pounds or kilograms.",
			"A weight or height that you typed in when you set up the app arrives like a measured one. Nothing in the file tells them apart.",
			"Friends, messages and purchases in the file are not stored. Of your profile, only birth date, sex, height and weight are.",
		}},
	{Slug: "google-fit", Title: "Google Fit", Text: "A file from Google, for the older app", Icon: "phone", Format: google.Name,
		Takes:   "Minutes to a few days. Google sends an email.",
		Expires: "About 7 days after it is ready. After that, ask for a new one.",
		Steps: []template.HTML{
			"Open " + takeout + " and sign in with the Google account that you used in Google Fit.",
			"Tap <b>Deselect all</b>, scroll down to <b>Fit</b> and select it. You can select Google Health in the same export.",
			"Tap <b>Next step</b>. Choose <b>Export once</b>, the file type <b>.zip</b> and the largest size. Tap <b>Create export</b>.",
			"Wait for the email and download the file. Do not unpack it.",
		},
		Arrives: []template.HTML{
			"Steps, distance, heart rate, weight and body fat.",
			"Workouts as summaries, and when you slept.",
		},
		Missing: []template.HTML{
			"Sleep stages, routes, heart points, calories and everything else is kept, but not shown yet.",
			"Google keeps the same steps in several lists. vitalsink shows the one that Google has cleaned up.",
		}},
	{Slug: "samsung", Title: "Samsung Health", Text: "A folder that the app saves on the phone", Things: []string{"samsung", "galaxy-watch"}, Icon: "phone", Format: samsung.Name,
		Takes:   "Samsung does not say. Leave the app open until it is done.",
		Expires: "Never, the files are on your phone.",
		Steps: []template.HTML{
			"With a Galaxy Watch, use the phone that it is connected to. Pull down on the first page of Samsung Health, then compare the steps of today with the watch. Look also whether your old months are there. What the app does not show is not in the file.",
			"Open Samsung Health on the phone, tap <b>More options</b> (the three dots), then <b>Settings</b>.",
			"Tap <b>Download personal data</b>, then <b>Download</b>. Allow what it asks for and sign in to your Samsung account if needed. Wait, then tap <b>OK</b>.",
			"Open the app <b>My Files</b>, then <b>Internal storage</b>, <b>Download</b>, <b>Samsung Health</b>. There is a folder with a date in its name.",
			"Hold your finger on this folder, tap <b>More</b>, then <b>Compress</b>. That makes one ZIP file next to it.",
		},
		Arrives: []template.HTML{
			"Steps, distance, floors, energy, heart rate and its curves, heart rate variability, oxygen, breathing rate, skin temperature and stress.",
			"Sleep with its stages and score, workouts with route and curve, weight, body fat, height and water.",
			"Blood pressure, blood sugar and body temperature, if they are written down as expected. We have not seen a real file with them.",
		},
		Missing: []template.HTML{
			"Food, cycle, ECG and everything else about health is kept, but not shown yet.",
			`The file is a copy of today. To get new data by itself, <a href="/devices/connect/samsung">connect the phone</a> as well.`,
		}},
	{Slug: "apple", Title: "Apple Health", Text: "A file that the iPhone makes", Things: []string{"iphone", "apple-watch"}, Icon: "phone", Format: apple.Name,
		Takes:   "Apple does not say. With many years, leave the iPhone on for a while.",
		Expires: "Never, the file is where you saved it.",
		Steps: []template.HTML{
			"Open the <b>Health</b> app and tap <b>Summary</b>, then your picture or initials. Without Summary, tap <b>Browse</b> first.",
			"Tap <b>Export All Health Data</b>.",
			"Choose where it goes, for example <b>Save to Files</b>. You get one ZIP file. Do not unpack it.",
		},
		Arrives: []template.HTML{
			"Steps, distance, floors, energy, heart rate, heart rate variability, oxygen, breathing rate, fitness (VO2 max), weight, height, body fat, blood pressure, blood sugar, body temperature and water.",
			"Sleep with its stages, and workouts with route and curve.",
			"Also what other apps have written into Apple Health.",
		},
		Missing: []template.HTML{
			"Electrocardiograms, documents of doctors, cycle, mindfulness, food and everything else is kept, but not shown yet.",
			"The name of a device in the file often has your own name in it, and is shown as its source.",
			`To get new data by itself, <a href="/devices/connect/iphone">connect the iPhone</a> as well.`,
		}},
	{Slug: "xiaomi", Title: "Xiaomi Mi Fitness", Text: "A file from Xiaomi, for the app Mi Fitness", Things: []string{"xiaomi"}, Icon: "watch", Format: xiaomi.Name,
		Takes:   "Often minutes. Others report that Xiaomi allows itself up to 15 working days.",
		Expires: "Others report 7 days after the email. Download it soon.",
		Steps: []template.HTML{
			`Open <a href="https://account.xiaomi.com/" rel="noreferrer" target="_blank">your Xiaomi account</a> in the browser and sign in.`,
			"Open <b>Privacy</b>, <b>Manage your data</b>, <b>Mi Fitness</b> and tap <b>Download</b>. Enter an email address if it asks for one. If Mi Fitness is not in this list, your data is probably still in the older app: see <a href=\"#zepp-life\">Zepp Life</a>.",
			"Download the file from the link in the email. If there are several files, do the next step for each.",
			"The file usually has a password, which is in the same email. Open it on a computer with this password, and make a new ZIP file of the folder without one. vitalsink cannot open files with a password.",
		},
		Arrives: []template.HTML{
			"Steps, distance, heart rate, resting heart rate, oxygen, stress, weight and body fat.",
			"Sleep with its stages and score, and workouts as summaries.",
		},
		Missing: []template.HTML{
			"Calories, VO2 max, blood pressure and everything else about health is kept, but not shown yet.",
			"The file has only links to the routes of workouts, and they stop working after a while. vitalsink does not open them.",
			"How long Xiaomi keeps your data is not in its help pages. If it matters to you, download it now.",
			`New data comes through the phone: <a href="/devices/connect/xiaomi">connect Mi Fitness</a>.`,
		}},
	{Slug: "zepp-life", Title: "Zepp Life", Text: "The older app for Mi Band and scales, once called Mi Fit", Icon: "watch", Format: zepp.Name,
		Takes:   "Others report minutes. Huami does not say.",
		Expires: "Huami does not say. Download it soon.",
		Steps: []template.HTML{
			`Open <a href="https://user.huami.com/privacy2/index.html" rel="noreferrer" target="_blank">the privacy page of Huami</a>, the company behind Zepp Life, and choose <b>Export data</b>. Do not choose to clear data or to delete the account.`,
			"Sign in the same way as in the app Zepp Life. If you used it with a Xiaomi account, that is probably <b>Xiaomi</b> and not Google. With Google, one person got the message that the account is not registered (0117).",
			"Select all types of data and all dates, from your first day with the band until today, and ask for the export.",
			"Download the ZIP file and note its password. It is on the page or in the email.",
			"Open the file on a computer with this password, and make a new ZIP file of the folder without one. Windows alone may not be able to open it, the free program 7-Zip can. vitalsink cannot open files with a password.",
		},
		Arrives: []template.HTML{
			"Steps and distance of each day.",
			"Nights with how long you slept deeply, lightly and in REM sleep. The file does not say when in the night.",
			"Weight, body fat, body water and bone mass from a scale, heart rate that you measured by hand, and workouts as summaries.",
		},
		Missing: []template.HTML{
			"The reader follows the descriptions of others, and one real file was read with it.",
			"The heart rate of the whole day is kept, but not shown yet. Its times are local, and the file does not say in which time zone.",
			"Steps per minute, calories, muscle, visceral fat and everything else about health is kept, but not shown yet. Of your profile, only birth date, sex, height and weight are.",
			"Others report files with all nights one day too early. vitalsink notices this only if the file also has the minutes of each night. Then it keeps the nights and does not show them. Compare one night that you remember.",
			"If several people use your scale, their weight may be in the file too. Nothing there tells them apart.",
			"<b>Another way: move the data to Mi Fitness.</b> Install both apps and sign in to Zepp Life. In Mi Fitness, open <b>Profile</b>, <b>Third-party data</b>, <b>Zepp Life</b>, <b>Transfer</b>, and choose what to move. Xiaomi says that this takes about 10 minutes. Then <a href=\"#xiaomi\">get the file of Mi Fitness</a>.",
			"On the way you land on a page of huami.com. Tap <b>Open</b> there, not <b>Download</b>. One person has tried it: Download led in circles, Open started Zepp Life, which then passed the data on.",
			"Until the move is done, the page <b>Manage your data</b> of Xiaomi may not list Mi Fitness, and shows Zepp Life only among the apps with access to your account. Do not remove that access before the move: we assume that it needs it.",
		}},
	{Slug: "garmin", Title: "Garmin", Text: "A file from Garmin, for the pulse of past years", Things: []string{"garmin"}, Icon: "watch", Format: garminfile.Name,
		Takes:   "Garmin says usually 48 hours, and up to 30 days. It sends an email.",
		Expires: "Garmin does not say. Download it soon.",
		Steps: []template.HTML{
			`<b>First <a href="/devices/connect/garmin/key">connect Garmin with a key</a>.</b> It brings new data every hour, and most of the past by itself. The file adds what Garmin does not give to a key.`,
			`Open <a href="https://www.garmin.com/account/datamanagement/exportdata/" rel="noreferrer" target="_blank">Export Your Data</a> at Garmin, sign in and ask for the export.`,
			"Wait for the email, download the ZIP file and do not unpack it.",
		},
		Arrives: []template.HTML{
			"Pulse about once a minute, also for the time before the last months, and heart rate variability of each night every five minutes.",
			"Stress, breathing rate and blood oxygen over the day.",
			"Body Battery once a minute, and when each sleep stage was. Nights that are missing in Garmin's own list come too.",
			"Training readiness and recovery time after waking up, training load, endurance score, possible race times and how used to heat you are.",
			"Totals of each day, and how long you slept. If the key has brought the same day, its values are shown and nothing is added up.",
		},
		Missing: []template.HTML{
			"Workouts, weight, hill score, altitude, breathing at night and everything else about sports and health is kept, but not shown yet. Workouts and weight come with the key.",
			"The file is a copy of one day. Training readiness, load, race times and the like stop there, because Garmin does not give them to a key. Get a new file now and then if you want them.",
			"Your name, email address, friends, devices and purchases are not stored. Of your profile, only birth date and sex are.",
		}},
	{Slug: "health-connect", Title: "Android phone in use", Text: "Needs no file, Health Connect sends its past", Icon: "phone", Live: true,
		Takes: "Hours for the first time. Leave the phone on Wi-Fi and power.",
		Steps: []template.HTML{
			`<a href="/devices/connect/android">Connect the phone</a> with HealthLog Sync.`,
			"When Health Connect asks, allow " + pastData + ". Without it, only the last 30 days arrive.",
		},
		Arrives: []template.HTML{"Everything that is in Health Connect on this phone, as far back as it goes."},
		Missing: []template.HTML{"Health Connect has only what your apps have written into it since they were connected. For the years before, use the file of the app."}},
	{Slug: "old-android", Title: "Old Android phone in a drawer", Text: "Move its Health Connect data to your phone", Things: []string{"android"}, Icon: "phone",
		Takes:   "Minutes, plus the first sending of HealthLog Sync.",
		Expires: "Never, the file is where you saved it.",
		Steps: []template.HTML{
			"Health Connect keeps its data on the phone itself. Data on an old phone is not on your new one, unless you moved it when you changed phones.",
			"On the old phone, with Android 14 or later, open <b>Settings</b> and search for <b>Health Connect</b>. Open <b>Manage data</b>, <b>Backup and restore</b>, <b>Scheduled export</b> and turn it on. Choose a place such as Google Drive. The file is called <code>Health Connect.zip</code>.",
			"On your current phone, open the same page and tap <b>Import data</b>. Choose the file. Android adds what is missing and keeps what is there.",
			"Only now <a href=\"/devices/connect/android\">connect the current phone</a>. If it is connected already, uninstall HealthLog Sync and connect it again. It then sends everything once more, and nothing is counted twice.",
		},
		Arrives: []template.HTML{"What the old phone had in Health Connect."},
		Missing: []template.HTML{
			"This follows from the source code of Android and HealthLog Sync. We have not tried it on phones yet.",
			"vitalsink cannot read <code>Health Connect.zip</code> itself. It needs the way through a phone.",
			"Health Connect does not export medical records.",
			"If the old phone still works, it is often easier to get the file of its health app, see above.",
		}},
}

func oldSourceFor(thing string) *oldSource {
	for i, s := range oldSources {
		if slices.Contains(s.Things, thing) {
			return &oldSources[i]
		}
	}
	return nil
}
