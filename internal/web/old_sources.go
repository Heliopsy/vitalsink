package web

import (
	"html/template"
	"slices"

	"github.com/heliopsy/vitalsink/internal/imports"
	"github.com/heliopsy/vitalsink/internal/imports/google"
)

// This file holds everything the page about old data says. Where each fact comes from is
// listed in docs/backfill.md. Leave out what is not confirmed there.

const importPath = "/devices/import"

// oldSource is one maker or app that can give back old data.
type oldSource struct {
	Slug, Title, Text, Icon string
	// Format reads the file. Until the server has it, the page says that it cannot be read.
	Format string
	// Live means that no file is needed, because connecting also brings the history.
	Live bool
	// Things are the ones in clients.go whose steps lead here.
	Things         []string
	Takes, Expires template.HTML
	Steps          []template.HTML
	Arrives        []template.HTML
	Missing        []template.HTML
}

// Readable reports whether this server can read the file.
func (s oldSource) Readable() bool { return s.Format != "" && imports.Title(s.Format) != "" }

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
			"Calories: Google estimates them from your profile, also without a watch.",
			"The way of a workout.",
			"Weight from before 2025, if it is only in the older files. They do not say whether it is in pounds or kilograms.",
			"A weight or height that you typed in when you set up the app arrives like a measured one. Nothing in the file tells them apart.",
			"Friends, profile and purchases in the file are not stored.",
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
			"Sleep stages, routes, heart points and calories.",
			"Google keeps the same steps in several lists. vitalsink reads the one that Google has cleaned up.",
		}},
	{Slug: "samsung", Title: "Samsung Health", Text: "A folder that the app saves on the phone", Things: []string{"samsung"}, Icon: "phone", Format: "samsung-export",
		Takes:   "Usually minutes. Leave the app open until it is done.",
		Expires: "Never, the files are on your phone.",
		Steps: []template.HTML{
			"Open Samsung Health on the phone, tap the three dots, then <b>Settings</b>.",
			"Scroll to <b>Download personal data</b> and tap <b>Download</b>. Allow what it asks for and sign in to your Samsung account.",
			"Open the app <b>My Files</b>, <b>Downloads</b>, <b>Samsung Health</b>. There is a folder with the date.",
			"Hold your finger on this folder and choose to compress it. That makes one ZIP file.",
		},
		Arrives: []template.HTML{"What vitalsink understands in the file. After reading, this page lists what it did not."},
		Missing: []template.HTML{"To get new data by itself, <a href=\"/devices/connect/samsung\">connect the phone</a> as well."}},
	{Slug: "apple", Title: "Apple Health", Text: "A file that the iPhone makes", Things: []string{"iphone", "apple-watch"}, Icon: "phone", Format: "apple-export",
		Takes:   "Minutes, and longer with many years. Leave the iPhone on until it is done.",
		Expires: "Never, the file is on your iPhone.",
		Steps: []template.HTML{
			"Open the <b>Health</b> app and tap <b>Summary</b>, then your picture or initials at the top.",
			"Scroll down and tap <b>Export All Health Data</b>.",
			"Choose <b>Save to Files</b>, or send it to a computer. You get one ZIP file. Do not unpack it.",
		},
		Arrives: []template.HTML{"What vitalsink understands in the file. After reading, this page lists what it did not."},
		Missing: []template.HTML{"To get new data by itself, <a href=\"/devices/connect/iphone\">connect the iPhone</a> as well."}},
	{Slug: "xiaomi", Title: "Xiaomi, Mi Fitness and Zepp Life", Text: "A file from Xiaomi", Things: []string{"xiaomi"}, Icon: "watch", Format: "xiaomi-export",
		Takes:   "Xiaomi does not say. You enter an email address for it.",
		Expires: "Xiaomi does not say. Download it soon.",
		Steps: []template.HTML{
			"Only if your data is in the older app Zepp Life: open Mi Fitness, <b>Profile</b>, <b>Third-party data</b>, <b>Zepp Life</b>, <b>Transfer</b>, and choose what to move. Xiaomi says that this takes about 10 minutes.",
			`Open <a href="https://account.xiaomi.com/" rel="noreferrer" target="_blank">your Xiaomi account</a> in the browser and sign in.`,
			"Open <b>Privacy</b>, <b>Manage your data</b>, <b>Mi Fitness</b> and tap <b>Download</b>. Enter an email address if it asks for one.",
			"Download the file as soon as Xiaomi tells you that it is ready.",
		},
		Arrives: []template.HTML{"New data comes through the phone: <a href=\"/devices/connect/xiaomi\">connect Mi Fitness</a>. HealthLog Sync also sends what Health Connect already has."},
		Missing: []template.HTML{"How long Xiaomi keeps your data is not in its help pages. If it matters to you, download it now."}},
	{Slug: "garmin", Title: "Garmin", Text: "Needs no file", Icon: "watch", Live: true,
		Takes: "About half an hour for each year.",
		Steps: []template.HTML{
			`<a href="/devices/connect/garmin/key">Connect Garmin with a key</a>. The last days arrive first. Then vitalsink fetches the years before by itself.`,
			"<a href=\"/devices\">Devices</a> shows how far back it is.",
		},
		Arrives: []template.HTML{"The same as every day: steps, heart rate, sleep, heart rate variability, weight, and workouts with their route."},
		Missing: []template.HTML{"The file from Garmin's own data export cannot be read here, and you do not need it."}},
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
