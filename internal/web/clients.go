package web

import (
	"html/template"

	"github.com/heliopsy/vitalsink/internal/adapters/garmin"
	"github.com/heliopsy/vitalsink/internal/adapters/healthbridge"
	"github.com/heliopsy/vitalsink/internal/adapters/healthlog"
	"github.com/heliopsy/vitalsink/internal/imports"
)

// This file holds everything the pages say about connecting something. A person chooses what
// they own (a thing) and where it runs or how it arrives (a way). A way ends at a client, the
// program that talks to us.
//
// To add a client: one entry here, and in "things" the ways that use it. Where each fact comes
// from is listed in docs/connect.md. Leave out what is not confirmed there.

const generic = "generic"

// step is one numbered point.
type step struct {
	Title string
	Text  []template.HTML
	// Choices are shown side by side. The person follows one of them.
	Choices []alternative
	// Commands are files in commands/, each shown as a block to copy.
	Commands []command
}

type alternative struct {
	Title string
	Text  []template.HTML
}

type command struct {
	Before template.HTML
	File   string
}

type client struct {
	Adapter, Title string // the title stands for the kind in the list of devices
	App            string
	Phone          bool // needs HTTPS and gets a QR code
	Guest          bool // another client is the usual one of this adapter and names its devices
	Needs          []template.HTML
	Install        []step
	// Link and Typed say how to pair, with the QR code or without it.
	Link, Typed []template.HTML
	// After is what remains to do once it is paired.
	After   []step
	Missing []template.HTML // what never arrives
	Help    []template.HTML // when nothing arrives
	Quiet   int             // days without data after which something is probably wrong, 0 for no limit
}

type way struct {
	Slug, Title, Text string
	Client            *client
	Route             []string // the stations between the thing and vitalsink
	Label             string   // suggested name
	Needs             []template.HTML
	Source            []step // how the values get to where the client reads them
	Pair              []command
	After             []step
	Missing, Help     []template.HTML
}

type thing struct {
	Slug, Title, Text, Icon string
	Group                   string
	Ask                     string // the question if there is more than one way
	Ways                    []way
}

var androidApp = &client{
	Adapter: healthlog.Name, Title: "Android phone", App: "HealthLog Sync", Phone: true, Quiet: 2,
	Needs: []template.HTML{
		"A phone with Android 9 or later.",
		"A connection from the phone to this server, at home and away. Usually that is a VPN app such as Tailscale, which the person who runs the server sets up with you.",
		"Only one phone per person. Two would overwrite each other's totals of the day.",
	},
	Install: []step{{Title: "Install HealthLog Sync", Text: []template.HTML{
		"Only on Android 9 to 13: install <b>Health Connect</b> from Google Play first. From Android 14 it is part of the phone.",
		"Choose one of the two below. Google Play does not have the app yet.",
		"Open the file on the phone. Android asks whether to allow apps from this source. Allow it.",
		"To change from one to the other later, uninstall the app and pair again. What is already on this server stays.",
	}, Choices: []alternative{
		{Title: "The official app", Text: []template.HTML{
			`<a href="https://github.com/MBombeck/healthlog-android-sync/releases/latest/download/healthlog-sync.apk" rel="noreferrer" target="_blank">Download the app</a> on the phone. It comes from its developer, who also <a href="https://github.com/MBombeck/healthlog-android-sync/releases/latest" rel="noreferrer" target="_blank">lists the versions</a>.`,
			"Ready at once. For updates, download it again.",
			"You trust the developer that the file matches the public source code.",
		}},
		{Title: "Your own build", Text: []template.HTML{
			"The person who runs this server builds <code>healthlog-sync.apk</code> once and gives it to you. How is in <code>docs/android.md</code>.",
			"Made from the exact source code that was read for vitalsink.",
			"More work, and each update must be built again.",
		}},
	}}},
	Link: []template.HTML{
		"Scan the QR code with the camera of the phone and open it in HealthLog Sync. If you read this on the phone itself, tap <b>Open in the app</b>.",
		"The app names this server. Tap <b>Connect</b>.",
	},
	Typed: []template.HTML{
		"Open HealthLog Sync. Enter the HTTPS address of this server and the code. Then tap <b>Connect</b>.",
	},
	After: []step{
		{Title: "Allow the data", Text: []template.HTML{
			"If the app lists groups of data, leave on what you want to send and tap <b>Continue to Health Connect</b>.",
			"vitalsink asks for everything that the app can send: activity, body, sleep, food and water, mindfulness, and also cycle and sexual activity. Not for screen time. <b>You decide</b>: Health Connect asks for each type, and what you do not allow is never read.",
			"In newer versions of the app, cycle and sexual activity are off until you switch them on.",
			"Also allow access <b>in the background</b> and to <b>past data</b>. Without the first, the app sends only while it is open. Without the second, you get only the last 30 days.",
			"To see the way of a run or a ride, allow the workout routes when the app shows a card for them.",
		}},
		{Title: "Keep it running", Text: []template.HTML{
			"The first transfer can take hours. Keep the phone on Wi-Fi and power.",
			"The app shows cards for everything that would stop it. Open each one and allow it: <b>Battery limits</b> and, in newer versions, <b>Unused apps</b>. The second leads to the switch <b>Pause app activity if unused</b>, which must be off. Its name differs between phones.",
			"Afterwards it sends about once an hour, when Android lets it. Opening the app always sends.",
		}},
	},
	Missing: []template.HTML{
		"Steps, distance, floors, energy and water arrive as one total per day, not per hour.",
		"If two watches write into the same phone, these totals are one number for both. To compare a Garmin watch with another one, connect Garmin with its key.",
		"Food, cycle, mindfulness, body water and wheelchair pushes are kept, but no page shows them yet. They are in the file under Settings, Download your data.",
	},
	Help: []template.HTML{
		"Open HealthLog Sync. Its first screen names the problem. Then tap <b>Sync now</b>.",
		"It says <b>Server not reachable</b>, <b>Waiting for the network</b> or <b>Address not valid</b>: turn on the VPN and open the address of this server in the browser of the phone. It must start with <code>https://</code>.",
		"It says <b>No data allowed</b> or <b>Only while open</b>: open Health Connect, <b>App permissions</b>, HealthLog Sync, and allow the types and the background.",
		"It says <b>Not all data allowed</b>: this server asks for a type that you have not allowed. Allow it in Health Connect, or leave it as it is. The rest is sent anyway.",
		"It says <b>Certificate not valid</b>: only the person who runs the server can fix this, see <code>docs/network.md</code>.",
		"Everything says <b>0 stored</b>: Health Connect on the phone is empty. HealthLog Sync only reads it. The app of your watch or phone, for example Samsung Health, must be allowed to write into it. Then tap <b>Sync now</b>. You need not pair again.",
		"It says <b>Synced</b> but values are missing: look into Health Connect under <b>Data and access</b>. What is not there cannot be sent. Then the app of your watch does not write it.",
	},
}

var iphoneApp = &client{
	Adapter: healthbridge.Name, Title: "iPhone", App: "Health Bridge", Phone: true, Quiet: 2,
	Needs: []template.HTML{
		"An iPhone with iOS 18 or later.",
		"A connection from the iPhone to this server, at home and away. Usually that is a VPN app such as Tailscale, which the person who runs the server sets up with you.",
		"Only one iPhone per person. Two with the same Apple account would send everything twice.",
	},
	Install: []step{{Title: "Install Health Bridge", Text: []template.HTML{
		`Get <a href="https://apps.apple.com/us/app/health-bridge-for-ai/id6786152806" rel="noreferrer" target="_blank">Health Bridge for AI</a> from the App Store. It is free. vitalsink uses only its sync and no AI.`,
	}}},
	Link: []template.HTML{
		"Scan the QR code with the camera of the iPhone and open it in Health Bridge. If you read this on the iPhone itself, tap <b>Open in the app</b>.",
		"Tap <b>Connect</b>.",
	},
	Typed: []template.HTML{
		"Open Health Bridge and tap <b>Use a code instead</b>. Enter the HTTPS address of this server and the code. Then tap <b>Connect</b>.",
	},
	After: []step{
		{Title: "Allow the data", Text: []template.HTML{
			"Tap <b>Allow Health Access</b> and turn on the types that you want to send. vitalsink takes everything that the app can read. <b>You decide</b> in Apple Health what that is.",
			"iOS never tells an app which types you refused. A refused type looks like one without data. To change it later: Health app, your picture, <b>Privacy</b>, <b>Apps</b>, Health Bridge.",
		}},
		{Title: "Send for the first time", Text: []template.HTML{
			"Tap <b>Sync Now</b> and leave the app open until it shows <b>Last transfer confirmed</b>.",
			"Switch on <b>Automatic Sync</b>.",
		}},
		{Title: "Keep it running", Text: []template.HTML{
			"In the iPhone settings, open <b>General</b>, <b>Background App Refresh</b>, and allow it for Health Bridge.",
			"Do not swipe the app away in the app switcher. iOS may then not start it until you open it.",
			"iOS decides when an app may work in the background. It can take hours, and nothing is sent while the iPhone is locked. Opening the app and tapping <b>Sync Now</b> is the quickest way.",
		}},
	},
	Missing: []template.HTML{
		"Workouts arrive as a summary: kind, start, end, energy and distance. No route and no heart rate curve.",
		"Energy, distance and floors arrive once the day is over.",
		"Food, exercise minutes, stand time, wrist temperature, walking heart rate and others are kept, but no page shows them yet. They are in the file under Settings, Download your data.",
		"Of food, the app sends energy, protein, carbohydrates, fat and fiber. If the iPhone was connected to an older version of vitalsink, tap <b>Sync Now</b> once to send older entries.",
		"Cycle, symptoms, mindfulness, ECG and medication are not sent, because the app does not read them.",
	},
	Help: []template.HTML{
		"Unlock the iPhone, open Health Bridge and tap <b>Sync Now</b>.",
		"The app cannot reach the server: turn on the VPN and open the address of this server in Safari. It must start with <code>https://</code>.",
		"One type is missing: open the Health app, your picture, <b>Privacy</b>, <b>Apps</b>, Health Bridge, and turn it on.",
		"Look into the Health app. What is not there cannot be sent. Then the app of your watch does not write it.",
	},
}

var scriptClient = &client{
	Adapter: generic, Title: "Script or tool", App: "your script",
	Missing: []template.HTML{
		"Only what your script sends arrives. Which values, units and times are possible is in <code>docs/generic-format.md</code>, also for sleep, workouts and corrections.",
		"The script on this page sends values measured now. Totals such as the steps of a day need a start and an end, see the same document.",
	},
	Help: []template.HTML{
		"The script says <b>the token is missing, wrong or revoked</b>: the device was blocked here, or the script was never paired. Get a new code and pair again.",
		"It says <b>is not a known metric</b> or <b>unit</b>: the names are in <code>docs/generic-format.md</code>.",
		"It says <b>Could not resolve host</b> or <b>Failed to connect</b>: this computer cannot reach the server. Turn on the VPN, and check the address at the top of the script.",
		"It says <b>404</b>: the way for scripts was turned off on this server.",
	},
}

const integration = "https://github.com/Heliopsy/vitalsink-homeassistant"

var homeAssistant = &client{
	Adapter: generic, Title: "Home Assistant", App: "Home Assistant", Guest: true,
	Needs: []template.HTML{
		"Home Assistant 2026.10 or later, and an account there that may add integrations.",
		"A connection from Home Assistant to this server. It must accept the certificate of this server.",
		"The sensors must already be in Home Assistant. If your walking pad or scale is not there yet, add its own integration first.",
	},
	Install: []step{{Title: "Install the integration", Text: []template.HTML{
		"In Home Assistant, open <b>Settings</b>, <b>Marketplace</b> and choose <b>Add from link</b>.",
		"Paste <code>" + integration + "</code>, download it and restart Home Assistant.",
		`With Home Assistant 2026.10, use HACS instead: add the same address under <b>Custom repositories</b> as an <b>Integration</b>. <a href="` + integration + `#install" rel="noreferrer" target="_blank">More about it</a>`,
	}}},
	Typed: []template.HTML{
		"In Home Assistant, open <b>Settings</b>, <b>Devices &amp; services</b>, <b>Add integration</b> and search for <b>vitalsink</b>.",
		"Enter a name, for example yours, the address of this server and the code.",
	},
	After: []step{
		{Title: "Choose what to send", Text: []template.HTML{
			"The next form opens by itself. If Home Assistant knows your walking pad, it asks about that first. To add more later, open <b>Settings</b>, <b>Devices &amp; services</b>, <b>vitalsink</b>.",
			"<b>Add a machine for workouts</b> is for a walking pad, treadmill, bike or rower. A machine that it knows is offered with its sensors filled in.",
			"<b>Add values</b> is for weight, blood pressure, pulse, steps and other sensors.",
			"If other people use the machine too, choose <b>Yes, ask who it was</b>. Then each workout waits in Home Assistant until you say that it was yours. Without an answer it is deleted after 48 hours and never sent.",
		}},
		{Title: "Send older data", Text: []template.HTML{
			"On the page of vitalsink there, click the gear next to the name of your connection, choose a day and look at the preview. Then send it. Doing it twice does no harm.",
			"For a machine that others use too, switch on <b>All workouts in this time were mine</b>. Otherwise its workouts are left out.",
			"Home Assistant remembers 10 days, unless you changed that.",
		}},
	},
	Missing: []template.HTML{
		"Only what you choose there is sent.",
		"A workout arrives about 10 minutes after its end, so that a short break does not split it. After a lost connection it can take 30 minutes.",
		"Sleep is not sent.",
		"Steps of a walking pad and of a watch are never added up. One of them is shown for each day.",
	},
	Help: []template.HTML{
		"In Home Assistant, open the device page of vitalsink. It shows what waits, when it last sent something and the last problem.",
		"Look under <b>Settings</b>, <b>Repairs</b>. If something needs you, it is there.",
		"It says <b>No answer from this address</b>: Home Assistant cannot reach this server. A VPN on your phone does not help it, it needs a connection of its own.",
		"It says that it <b>does not trust the certificate</b>: only the person who runs this server can fix this, see <code>docs/network.md</code>.",
		"It says that <b>the code is wrong</b>: it works once, for 20 minutes. Get a new one here.",
	},
}

var garminKey = &client{Adapter: garmin.Name, Title: "Garmin Connect", App: "Garmin Connect",
	Needs: []template.HTML{
		"A Garmin account, and a watch that already sends to the Garmin Connect app.",
		"A browser. The phone needs no other app, and it does not matter which phone you have.",
	},
	After: []step{{Title: "Keep it running", Text: []template.HTML{
		"vitalsink asks Garmin every hour. The last days arrive first, then the history. One year takes about an hour, and what the pages show comes first.",
		"It fetches everything that a key may read, not only what the pages show: also food, drinks, cycle, blood oxygen, goals, your profile settings and the details of each workout. All of it is protected like the rest, and it is in the file under Settings, Download your data.",
		"New values come only after your watch has sent them to the Garmin Connect app.",
		"Garmin ends the key on the day that you chose. The page Devices warns you 14 days before. Then create a new key and enter it above.",
	}}},
	Missing: []template.HTML{
		"When you were in which sleep stage. Garmin gives only how long each one lasted.",
		"Stress during the day. Garmin gives only sums for the day. <a href=\"/devices/import#garmin\">A file from Garmin</a> has it, and also the pulse of the time before the last months.",
		"Food, cycle, blood oxygen over the day and some others are kept, but no page shows them yet.",
		"Training readiness, training status, race predictions and blood pressure. Garmin does not give them to a personal key. The file has readiness and training load.",
		"What you delete at Garmin stays here.",
	},
	Help: []template.HTML{
		"Open the Garmin Connect app and look whether the watch has synced.",
		"The key was refused: copy it again without spaces, or create a new one. Garmin shows a key only once.",
		"After connecting, wait 5 minutes for the first values.",
		"Garmin sometimes asks to wait or does not answer. vitalsink then tries again by itself.",
	},
}

// Sharing steps that several things need.
var (
	checkHealthConnect = template.HTML("To check it, open Health Connect: on Android 14 and later under <b>Settings</b>, <b>Security and privacy</b>, <b>Privacy controls</b>, before that under <b>Settings</b>, <b>Apps</b>. Your app must be allowed under <b>App permissions</b>.")
	checkAppleHealth   = template.HTML("To check it, open the Health app, your picture, <b>Privacy</b>, <b>Apps</b>, and choose the app. It must be allowed to write.")

	bothGarmin = template.HTML("If you also use a Garmin key, the same data arrives twice. vitalsink keeps both and never adds them up. For each value it shows one source, the one it has known longer. You can change that under <a href=\"/settings\">Settings</a>. With the key, you do not need this way.")
)

// onAndroid and onIPhone fill in what is the same for everything that passes the phone.
func onAndroid(w way) way {
	w.Slug, w.Title, w.Client = "android", "Android phone", androidApp
	w.Text = "Through Health Connect and the app HealthLog Sync"
	w.Route = append(w.Route, "Health Connect", "HealthLog Sync")
	return w
}

func onIPhone(w way) way {
	w.Slug, w.Title, w.Client = "iphone", "iPhone", iphoneApp
	w.Text = "Through Apple Health and the app Health Bridge"
	w.Route = append(w.Route, "Apple Health", "Health Bridge")
	return w
}

const whichPhone = "Which phone do you use with it?"

// What a Samsung phone and a Galaxy Watch have in common.
var (
	shareSamsung = step{Title: "Let Samsung Health share its data", Text: []template.HTML{
		"Open Samsung Health, <b>Settings</b>, <b>Health Connect</b>. If the phone offers to install Health Connect, do it.",
		"Allow Samsung Health to write every type that you want to send.",
		"In the settings of Samsung Health, turn on <b>Sync with Samsung Cloud</b>. Older versions call it Samsung account.",
		"A Galaxy Watch needs nothing of its own. It sends to Samsung Health on the phone.",
	}}
	samsungSleep = step{Title: "Take HealthLog Sync off Samsung's sleep list", Text: []template.HTML{
		"Only on a Samsung phone. It stops apps that you do not open for a while. In the phone settings, open <b>Battery</b> (or <b>Battery and device care</b>, <b>Battery</b>), then <b>Background usage limits</b>, <b>Never sleeping apps</b>, and add HealthLog Sync.",
		"In the app info of HealthLog Sync, open <b>Battery</b> and choose <b>Unrestricted</b>.",
	}}
	notFromSamsung = []template.HTML{
		"Stress, heart rate variability and skin temperature: they are not in Samsung's list of what it shares.",
		`Do not count on your old years. For them, <a href="/devices/import#samsung">download a file from Samsung Health</a> once.`,
	}
)

const syncSamsung template.HTML = "In Samsung Health, open <b>Settings</b>, <b>Sync with Samsung Cloud</b> and tap <b>Sync now</b>."

var things = []thing{
	{Slug: "iphone", Title: "iPhone", Text: "Steps and everything in Apple Health", Icon: "phone", Group: "Phones",
		Ways: []way{onIPhone(way{Label: "My iPhone"})}},
	{Slug: "samsung", Title: "Samsung phone", Text: "Also with a Galaxy Watch", Icon: "phone", Group: "Phones",
		Ways: []way{onAndroid(way{Label: "My Samsung phone", Route: []string{"Samsung Health"},
			Source:  []step{shareSamsung},
			After:   []step{samsungSleep},
			Missing: notFromSamsung,
			Help:    []template.HTML{syncSamsung},
		})}},
	{Slug: "android", Title: "Other Android phone", Text: "Pixel, Xiaomi, Motorola and others", Icon: "phone", Group: "Phones",
		Ways: []way{onAndroid(way{Label: "My Android phone", Route: []string{"Your health app"},
			Source: []step{{Title: "Let your health app share its data", Text: []template.HTML{
				"HealthLog Sync reads what other apps write into Health Connect. So you need an app that writes there, for example the app of your watch or scale.",
				"In the settings of that app, look for <b>Health Connect</b> and turn on what it may write.",
				checkHealthConnect,
			}}},
			After: []step{{Title: "Only on phones of Xiaomi", Text: []template.HTML{
				"Xiaomi starts an app by itself only if <b>Autostart</b> is on. HealthLog Sync leads you to that switch.",
			}}},
		})}},

	{Slug: "galaxy-watch", Title: "Galaxy Watch", Text: "With Samsung Health on its phone", Icon: "watch", Group: "Watches and rings",
		Ways: []way{onAndroid(way{Label: "My phone with the Galaxy Watch", Route: []string{"Samsung Health"},
			Source: []step{
				{Title: "Look whether the watch reaches its phone", Text: []template.HTML{
					"Do all of this on the phone that the watch is connected to. The watch can be connected to one phone only, and that phone must often be near it.",
					"Open <b>Galaxy Wearable</b>. It must say that the watch is connected. If the app is missing, install it from Google Play. Samsung Health alone stays empty.",
					"Open Samsung Health and pull down on its first page. Then compare: the steps of today and your last night or workout must be the same on the watch and on the phone.",
				}},
				{Title: "Only if you want to use another phone", Text: []template.HTML{
					`Save your old data first: <a href="/devices/import#samsung">download it from Samsung Health</a> on the old phone.`,
					"On the watch, open <b>Settings</b>, <b>General</b>, <b>Transfer watch to new phone</b>. Then go on in Galaxy Wearable on the other phone.",
					"Samsung says that some watches are reset by this and lose what is on them. Do not confirm a reset before your data is saved.",
				}},
				shareSamsung,
			},
			After:   []step{samsungSleep},
			Missing: notFromSamsung,
			Help: []template.HTML{
				"Samsung Health is empty: the watch is not connected to this phone, or Samsung Health is signed in to another Samsung account.",
				syncSamsung,
			},
		})}},
	{Slug: "apple-watch", Title: "Apple Watch", Text: "Sends through your iPhone", Icon: "watch", Group: "Watches and rings",
		Ways: []way{onIPhone(way{Label: "My iPhone and Watch",
			Source: []step{{Title: "Nothing to do on the watch", Text: []template.HTML{
				"The Apple Watch writes into Apple Health on its iPhone by itself. You connect the iPhone.",
			}}},
			Missing: []template.HTML{"Steps that both the iPhone and the watch counted are not added up. Apple's own total of the day is shown first."},
		})}},
	{Slug: "garmin", Title: "Garmin", Text: "Watch, bike computer or scale", Icon: "watch", Group: "Watches and rings",
		Ask: "How should the data arrive?",
		Ways: []way{
			{Slug: "key", Title: "With a key from Garmin", Text: "The best way, for every phone. vitalsink fetches the data itself, with routes, heart rate variability and your history.",
				Client: garminKey, Route: []string{"Garmin Connect"},
				Missing: []template.HTML{"If Garmin Connect also shares with Health Connect or Apple Health and that phone is connected here, the same data arrives twice. vitalsink keeps both and never adds them up. For each value it shows one source, the one it has known longer, and you can change that under <a href=\"/settings\">Settings</a>. It is simpler to use only the key and not to let Garmin Connect share with the phone."},
			},
			onAndroid(way{Label: "My phone with Garmin", Route: []string{"Garmin Connect"},
				Needs: []template.HTML{"For Garmin, the phone needs Android 14 or later."},
				Source: []step{{Title: "Let Garmin Connect share its data", Text: []template.HTML{
					"In the Garmin Connect app, turn on sharing with <b>Health Connect</b> and allow the types.",
					"Garmin Connect passes new data on each time the watch has synced.",
					checkHealthConnect,
				}}},
				Missing: []template.HTML{"Heart rate variability, stress and Body Battery are not in Garmin's list of what it shares. With the key, heart rate variability and the stress of the day arrive.", bothGarmin},
			}),
			onIPhone(way{Label: "My iPhone with Garmin", Route: []string{"Garmin Connect"},
				Source: []step{{Title: "Let Garmin Connect share its data", Text: []template.HTML{
					"In the Garmin Connect app, open <b>More</b>, <b>Settings</b>, <b>Connect Apps</b>, <b>Apple Health</b> and allow the types.",
					"Garmin Connect must be open on the screen while it passes data on. Open it after a workout.",
					checkAppleHealth,
				}}},
				Missing: []template.HTML{"Garmin does not write routes into Apple Health, and heart rate variability and stress are not in its list. With the key, all three arrive, the stress as an average of the day.", bothGarmin},
			}),
		}},
	{Slug: "fitbit", Title: "Fitbit or Pixel Watch", Text: "With the Google Health app, which was called Fitbit", Icon: "watch", Group: "Watches and rings", Ask: whichPhone,
		Ways: []way{
			onAndroid(way{Label: "My phone with Fitbit", Route: []string{"Google Health"},
				Source: []step{{Title: "Let Google Health share its data", Text: []template.HTML{
					"In the Google Health app, tap <b>Connections</b>, <b>Partner apps</b>, <b>Sync your favorite health apps</b> and <b>Set up</b>.",
					"Choose the data that it may write and allow it. Google asks a second time for past data and the background.",
					"You need a Google account of an adult.",
					checkHealthConnect,
				}}},
				Missing: []template.HTML{"Oxygen, stress and Google's own scores are not in Google's list of what it writes into Health Connect."},
			}),
			onIPhone(way{Label: "My iPhone with Fitbit", Route: []string{"Google Health"},
				Source: []step{{Title: "Let Google Health share its data", Text: []template.HTML{
					"In the Google Health app, tap <b>Connections</b>, <b>Apps and services</b>, <b>Apple Health</b> and <b>Get started</b>.",
					"Choose <b>Turn All Categories On</b>, or only what you want, and <b>Allow</b>.",
					"You need a Google account of an adult.",
					checkAppleHealth,
				}}},
				Missing: []template.HTML{"Google Health does not write heart rate variability and skin temperature into Apple Health."},
			}),
		}},
	{Slug: "xiaomi", Title: "Xiaomi band or watch", Text: "With the Mi Fitness app", Icon: "watch", Group: "Watches and rings", Ask: whichPhone,
		Ways: []way{
			onAndroid(way{Label: "My phone with Mi Fitness", Route: []string{"Mi Fitness"},
				Source: []step{{Title: "Let Mi Fitness share its data", Text: []template.HTML{
					"In Mi Fitness, open <b>Profile</b>, <b>App settings</b>, <b>Sync with the cloud</b> and turn it on. Xiaomi requires this, so your data also goes to Xiaomi.",
					"Open <b>Profile</b>, <b>Third-party data</b>, <b>Health Connect</b> and tap <b>Connect</b>.",
					checkHealthConnect,
				}}},
				Missing: []template.HTML{"Xiaomi does not say which types it writes into Health Connect. Some older models offer other services only, not Health Connect."},
			}),
			onIPhone(way{Label: "My iPhone with Mi Fitness", Route: []string{"Mi Fitness"},
				Source: []step{{Title: "Let Mi Fitness share its data", Text: []template.HTML{
					"In Mi Fitness, open <b>Profile</b>, <b>Third-party data</b>, <b>Health</b> and choose what it may write.",
					checkAppleHealth,
				}}},
				Missing: []template.HTML{"Xiaomi does not say which types it writes into Apple Health."},
			}),
		}},
	{Slug: "other-watch", Title: "Other watch or ring", Text: "Oura, WHOOP, Polar, Withings and others", Icon: "ring", Group: "Watches and rings", Ask: whichPhone,
		Ways: []way{
			onAndroid(way{Label: "My phone and watch", Route: []string{"The app of your watch"},
				Source: []step{{Title: "Let the app of your watch share its data", Text: []template.HTML{
					"<b>Oura:</b> menu at the top left, <b>Settings</b>, <b>Health Connect</b>. Rings from the third generation need a paid membership for this.",
					"<b>WHOOP:</b> <b>More</b>, <b>Account &amp; Settings</b>, <b>Integrations</b>, <b>Health Connect</b>, <b>Set Up</b>.",
					"<b>Polar Flow:</b> <b>General settings</b>, <b>Health Connect</b>.",
					"<b>Withings:</b> <b>Profile</b>, <b>Settings</b>, <b>Export health data to Health Connect</b>. Accounts made after 13 October 2026 need a paid Withings+ for this.",
					"<b>Any other:</b> look for Health Connect in the settings of its app. If it is not there, there is no way to vitalsink yet.",
					checkHealthConnect,
				}}},
				Missing: []template.HTML{"Each maker decides what it shares. WHOOP, for example, passes on neither its scores nor heart rate variability."},
			}),
			onIPhone(way{Label: "My iPhone and watch", Route: []string{"The app of your watch"},
				Source: []step{{Title: "Let the app of your watch share its data", Text: []template.HTML{
					"<b>Oura:</b> menu at the top left, <b>Settings</b>, <b>Apple Health</b>. Rings from the third generation need a paid membership for this.",
					"<b>WHOOP:</b> <b>More</b>, <b>App Settings</b>, <b>Integrations</b>, <b>Apple Health</b>, <b>Connect</b>.",
					"<b>Polar Flow:</b> <b>More</b>, <b>General settings</b>, <b>Apple Health</b>.",
					"<b>Withings:</b> <b>Profile</b>, <b>Settings</b>, <b>Export health data to Apple Health</b>. Accounts made after 13 October 2026 need a paid Withings+ for this.",
					"<b>Any other:</b> look for Apple Health in the settings of its app. If it is not there, there is no way to vitalsink yet.",
					checkAppleHealth,
				}}},
				Missing: []template.HTML{"Each maker decides what it shares. WHOOP, for example, passes on neither its scores nor heart rate variability. Polar passes on heart rate only for workouts."},
			}),
		}},

	{Slug: "scale", Title: "Smart scale", Text: "Withings and others with an app", Icon: "scale", Group: "Everything else", Ask: whichPhone,
		Ways: []way{
			onAndroid(way{Label: "My phone and scale", Route: []string{"The app of your scale"},
				Source: []step{{Title: "Let the app of your scale share its data", Text: []template.HTML{
					"<b>Withings:</b> <b>Profile</b>, <b>Settings</b>, <b>Export health data to Health Connect</b>, and allow weight and body fat. Accounts made after 13 October 2026 need a paid Withings+ for this.",
					`<b>Garmin or Fitbit:</b> follow the steps for <a href="/devices/connect/garmin">Garmin</a> or <a href="/devices/connect/fitbit">Fitbit</a>. The weight comes with them.`,
					"<b>Any other:</b> look for Health Connect in the settings of its app. If it is not there, there is no way to vitalsink yet.",
					checkHealthConnect,
				}}},
			}),
			onIPhone(way{Label: "My iPhone and scale", Route: []string{"The app of your scale"},
				Source: []step{{Title: "Let the app of your scale share its data", Text: []template.HTML{
					"<b>Withings:</b> <b>Profile</b>, <b>Settings</b>, <b>Export health data to Apple Health</b>, and allow weight and body fat. Accounts made after 13 October 2026 need a paid Withings+ for this.",
					"Withings does not pass new values on by itself. Open Withings, then the Health app, then Withings again, and pull down on its <b>Home</b> tab.",
					`<b>Garmin or Fitbit:</b> follow the steps for <a href="/devices/connect/garmin">Garmin</a> or <a href="/devices/connect/fitbit">Fitbit</a>. The weight comes with them.`,
					"<b>Any other:</b> look for Apple Health in the settings of its app. If it is not there, there is no way to vitalsink yet.",
					checkAppleHealth,
				}}},
			}),
		}},
	{Slug: "home-assistant", Title: "Home Assistant", Text: "Walking pads, treadmills, scales and other sensors", Icon: "home", Group: "Everything else",
		Ways: []way{{Client: homeAssistant, Label: "Home Assistant"}}},
	{Slug: "script", Title: "Your own script", Text: "For people who write their own tools", Icon: "script", Group: "Everything else",
		Ask: "On which system does it run?",
		Ways: []way{
			{Slug: "linux", Title: "Linux", Text: "Shell with a systemd timer or cron", Client: scriptClient, Label: "Script on Linux", Route: []string{"Your script"},
				Needs: []template.HTML{"A terminal and <code>curl</code> 7.76 or later."},
				Source: []step{{Title: "Save the script", Text: []template.HTML{
					"Paste this into a terminal. It writes one small file and starts nothing.",
				}, Commands: []command{{File: "unix-save.sh"}}}},
				Pair: []command{{File: "unix-pair.sh"}},
				After: []step{
					{Title: "Send a first value", Text: []template.HTML{"This really stores a weight of 71.4 kg with the time of now. Use a value of yours."},
						Commands: []command{{File: "unix-first.sh"}}},
					{Title: "Send regularly", Text: []template.HTML{"Make a file that prints your values. Until you put a command into it, nothing is sent."},
						Commands: []command{
							{File: "unix-measure.sh"},
							{Before: "Then let systemd run it every hour:", File: "linux-systemd.sh"},
							{Before: "On a server, let it also run while you are not signed in:", File: "linux-linger.sh"},
							{Before: "Without systemd, use cron instead:", File: "linux-cron.sh"},
							{Before: "What the timer did:", File: "linux-log.sh"},
						}},
				}},
			{Slug: "macos", Title: "macOS", Text: "Shell with launchd", Client: scriptClient, Label: "Script on the Mac", Route: []string{"Your script"},
				Needs: []template.HTML{"The Terminal app. <code>curl</code> is part of macOS and must be 7.76 or later."},
				Source: []step{{Title: "Save the script", Text: []template.HTML{
					"Paste this into the Terminal. It writes one small file and starts nothing.",
				}, Commands: []command{{File: "unix-save.sh"}}}},
				Pair: []command{{File: "unix-pair.sh"}},
				After: []step{
					{Title: "Send a first value", Text: []template.HTML{"This really stores a weight of 71.4 kg with the time of now. Use a value of yours."},
						Commands: []command{{File: "unix-first.sh"}}},
					{Title: "Send regularly", Text: []template.HTML{"Make a file that prints your values. Until you put a command into it, nothing is sent."},
						Commands: []command{
							{File: "unix-measure.sh"},
							{Before: "Then let macOS run it every hour while you are signed in. If the Mac sleeps, it runs after waking up:", File: "macos-launchd.sh"},
							{Before: "What it did:", File: "macos-log.sh"},
						}},
				}},
			{Slug: "windows", Title: "Windows", Text: "PowerShell with the Task Scheduler", Client: scriptClient, Label: "Script on Windows", Route: []string{"Your script"},
				Needs: []template.HTML{"Windows PowerShell 5.1, which is part of Windows 10 and 11."},
				Source: []step{{Title: "Save the script", Text: []template.HTML{
					"Open <b>PowerShell</b> from the start menu, not as administrator, and paste this. It writes one small file and starts nothing.",
				}, Commands: []command{{File: "windows-save.ps1"}}}},
				Pair: []command{{File: "windows-pair.ps1"}},
				After: []step{
					{Title: "Send a first value", Text: []template.HTML{"This really stores a weight of 71.4 kg with the time of now. Use a value of yours."},
						Commands: []command{{File: "windows-first.ps1"}}},
					{Title: "Send regularly", Text: []template.HTML{"Make a file that prints your values. Until you put a command into it, nothing is sent."},
						Commands: []command{
							{File: "windows-measure.ps1"},
							{Before: "Then let the Task Scheduler run it every hour while you are signed in:", File: "windows-task.ps1"},
							{Before: "When it ran last. The result 0 means that all went well:", File: "windows-log.ps1"},
						}},
				}},
		}},
}

// clientOf returns nil for adapters that no page knows.
func clientOf(adapter string) *client {
	for _, t := range things {
		for _, w := range t.Ways {
			if w.Client.Adapter == adapter && !w.Client.Guest {
				return w.Client
			}
		}
	}
	return nil
}

func kindTitle(adapter string) string {
	if c := clientOf(adapter); c != nil {
		return c.Title
	}
	if title := imports.Title(adapter); title != "" {
		return title + " file"
	}
	return adapter
}
