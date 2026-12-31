# Old data

A phone or a key brings little from the past. The years before are in a file that each maker gives you. In the web app, **Devices**, **Old data** (`/devices/import`) has the steps for each source and takes the file. This page has the same, and for people who look after vitalsink the limits and where each statement comes from.

You can upload a file twice: only what is new is added. If a phone, Garmin and a file have the same day, all are stored and one is shown, see [combined views](data-model.md#combined-views). Live sources come before files.

## How to get it

| Source | Steps | How long | The file is gone after |
|---|---|---|---|
| Google Health, Fitbit, Pixel Watch | [Google Takeout](https://takeout.google.com/), **Deselect all**, select only **Google Health** (or **Fitbit**), **Next step**, **Export once**, **.zip**, largest size, **Create export** | Minutes to days, Google sends an email | About 7 days, 5 downloads |
| Google Fit | The same with **Fit** | The same | The same |
| Samsung Health | In the app: **More options**, **Settings**, **Download personal data**, **Download**. Then in **My Files**, **Download**, **Samsung Health**: hold the folder with the date, **More**, **Compress** | Samsung does not say | Never, it is on the phone |
| Apple Health | Health app: **Summary**, your picture or initials, **Export All Health Data** | Apple does not say | Never |
| Xiaomi Mi Fitness | [Xiaomi account](https://account.xiaomi.com/), **Privacy**, **Manage your data**, **Mi Fitness**, **Download**. Open the file with the password from the email, and make a new ZIP file without one | Often minutes, others report up to 15 working days | Others report 7 days |
| Zepp Life, once Mi Fit | [Privacy page of Huami](https://user.huami.com/privacy2/index.html), **Export data**, all types and all dates. Open the file with its password, for example with 7-Zip, and make a new ZIP file without one. Or [move the data to Mi Fitness](#zepp-life) | Others report minutes | Huami does not say |
| Garmin | First [connect it](garmin.md): most of the history comes by itself. For pulse over the day before the last months: [Export Your Data](https://www.garmin.com/account/datamanagement/exportdata/), ask for the export | Usually 48 hours, up to 30 days, Garmin sends an email | Garmin does not say |
| Android phone in use | No file: [connect it](android.md) and allow **past data** | Hours | |
| Old Android phone | See [below](#an-old-android-phone) | Minutes | Never |

Upload the file as you got it. If Google makes several, upload one after the other. A single night can lose its stages if they are in another file: choose the largest size so that there is only one.

### New files later

A file ends on the day it was made, and no maker sends the next one by itself. What only the file has, such as the training readiness of Garmin, stops there. So vitalsink reminds everybody who brought in a file:

- **Today** says when a new one is due, with a link to the steps. The usual time is 3 months after the last file of that maker.
- **Devices**, **Old data**, **Remind me to get a new file** changes that for each maker: every month, 3 months, 6 months, year, or never. Choose never for an old watch that you no longer wear.
- For a message on your phone, choose **It is time for a new file** under **Settings**, [Messages](web-app.md#messages).

Files that were read with the command count too. A damaged one does not.

### Zepp Life

Zepp Life is the older app for Mi Band and Xiaomi scales. Its data is at Huami, not in the file of Mi Fitness. There are two ways, and you need only one:

1. **Get the file from Huami**, as in the table. Choose **Export data**, not the entries that clear data or delete the account.
2. **Move the data to Mi Fitness**, then get the file of Mi Fitness. Install both apps and sign in to Zepp Life. In Mi Fitness, open **Profile**, **Third-party data**, **Zepp Life**, **Transfer**. A page of huami.com opens: tap **Open** there, not **Download**.

Where people get stuck:

| What happens | What to do | How sure |
|---|---|---|
| **Manage your data** in the Xiaomi account does not list Mi Fitness. Zepp Life is only among the apps with access to the account | The data is still in Zepp Life: take one of the two ways. Do not remove the access before the move | Seen by one person. That removing it would stop the move is assumed |
| **Download** on the page of huami.com leads in circles | Install Zepp Life first, then tap **Open**. It starts Zepp Life, which passes the data to Xiaomi | Tried by one person |
| Signing in with Google on huami.com says that the account is not registered (0117) | Sign in the way you do in Zepp Life. If that is a Xiaomi account, choose Xiaomi | The message was seen by one person. That Xiaomi is the right choice then is assumed |

## What you will see

| Source | Shown | Kept, but not shown yet, for example |
|---|---|---|
| Google Health, Fitbit | Steps, distance, floors, active energy and minutes, heart rate (average per minute), resting heart rate, HRV, oxygen, breathing rate, skin temperature, weight, height, body fat, sleep with stages and score, readiness, workouts as summaries | Calories, routes, cycle, food, stress, zones, VO2 max |
| Google Fit | Steps, distance, heart rate, weight, body fat, workouts, sleep without stages | Calories, routes, heart points, the same steps in other lists |
| Samsung Health | Steps, distance, floors, energy, heart rate with curves, HRV, oxygen, breathing rate, skin temperature, stress, energy score, sleep with stages and score, workouts with route, weight, body composition, height, water, blood pressure, blood sugar, body temperature | Food, cycle, ECG |
| Apple Health | Steps, distance, floors, energy, heart rate, resting heart rate, HRV, oxygen, breathing rate, VO2 max, weight and body composition, height, blood pressure, blood sugar, body temperature, water, sleep with stages, workouts with route and curve | ECG, documents of doctors, cycle, mindfulness, food, exercise minutes |
| Xiaomi Mi Fitness | Steps, distance, heart rate, resting heart rate, oxygen, stress, weight, body fat, sleep with stages and score, workouts as summaries | Calories, VO2 max, blood pressure, training load |
| Zepp Life | Steps and distance per day, heart rate measured by hand, weight, body fat, body water, bone mass, nights with minutes of deep, light and REM sleep, workouts as summaries | Heart rate of the whole day, steps per minute, sleep per minute, calories, muscle, visceral fat, naps, body measurements |
| Garmin | Pulse, stress, breathing rate, blood oxygen and Body Battery over the day, about once a minute, HRV every five minutes at night, training readiness and recovery time after waking up, training load, endurance score, race forecasts, how used to heat you are, totals of days, nights with stages and score, also nights that are missing in Garmin's own list | Workouts and weight (they come with [the key](garmin.md)), hill score, altitude, breathing at night, drinks |

After reading, the page has two lists:

- **Kept, but not shown yet:** stored as originals, because vitalsink has no place for it or the meaning is not certain. A later version reads it with [`replay`](operating.md#messages), without the file. It is also in every [download](web-app.md#settings) and [export](operating.md#export). From a profile, only birth date, sex, height and weight are kept.
- **Left out:** not about health, such as friends, messages, purchases and settings, or damaged. This is not stored. The number of the Xiaomi account and the names of Samsung devices are not stored either.

If you delete originals under [retention](operating.md#deleting-old-data), what is kept but not shown is gone too.

## An old Android phone

Health Connect keeps its data on the phone. Another phone does not have it, unless it was moved when changing phones.

1. Old phone, Android 14 or later: **Settings**, **Health Connect**, **Manage data**, **Backup and restore**, **Scheduled export**. It saves `Health Connect.zip`, for example to Google Drive.
2. Current phone: the same page, **Import data**. Android adds what is missing and keeps what is there.
3. Only then connect the current phone. If it is connected already, uninstall HealthLog Sync and connect it again, so that it reads everything once more.

This follows from the source code of Android and HealthLog Sync. It has not been tried on phones. vitalsink cannot read `Health Connect.zip` itself: it is a database file whose form Google does not describe, and the way through a phone works without it.

## By command

For files that are too large for the browser, or when uploads are off:

```sh
just admin import anna ~/Downloads/takeout.zip
```

It prints the same result. If it is interrupted, run it again and it continues.

## For the operator

- `VITALSINK_IMPORT_DIR` is the folder for uploads. Without it, the page explains the steps but takes no files. The [container setup](install.md) sets it to a volume of its own.
- A person can have one file in it, of up to 4 GB. It is deleted after reading. Leave enough space: if it is on the same disk as the database, a full disk stops both.
- Several copies of the service need to share this folder.
- A proxy in front may limit the size of requests or their duration. nginx allows 1 MB unless `client_max_body_size` says more.
- The database grows by about the packed size of the file, more for long heart rate histories. After that it does not grow if the same file is read again. A newer export is stored again as far as it differs.
- Limits against damaged or hostile files: 150,000 entries, 100 GB unpacked, 100 times the packed size. Nothing is unpacked to disk. Files with a password, and names that are not UTF-8, are refused with a hint.

## What was checked

Checked on 2026-12-28 and 2026-12-29. Garmin on 2026-12-30. The readers for **Garmin, Samsung, Xiaomi and Zepp Life** have read real files of one person each. Google and Apple have not. All tests use invented files with the described form.

- **Google:** folders, names and columns were compared with a real but nearly empty export. It had tables for weight, height, calories, daily heart rate zones and calories per zone. It had no steps, heart rate, HRV, sleep, workouts or Google Fit. Those rest on the sources below.
- **Samsung:** the structure was compared with published files. Curves are only described, and tested as invented files. Not confirmed: the names of the tables for blood pressure, blood sugar and body temperature, and the columns for VO2 max and skin temperature.
- **Apple:** descriptions and small samples only.
- **Xiaomi:** descriptions of real exports by others. One real file was read after that.
- **Zepp Life:** descriptions of real exports by others, and programs that read them. One real file was read after that.

- **Garmin:** the form was taken from one real export with 18 months of data. Its values were compared with those of the live connection: HRV, totals of days, resting heart rate and sleep scores were the same on every finished day, and the pulse is the same without the averaging over two minutes that Garmin does for the key.

If something is missing or wrong, please report the names in the two lists, never the values.

| Statement | Source |
|---|---|
| Google: steps, duration, 7 days, 5 downloads, file types | [Google Accounts](https://support.google.com/accounts/answer/3024190), [Google Health](https://support.google.com/googlehealth/answer/14236615), [Google Fit](https://support.google.com/fit/answer/3024190) |
| Google: units of steps, heart rate, distance, weight, height, daily HRV, oxygen, breathing rate, skin temperature, sleep, workouts | The README files that Google puts into each export |
| Google: resting heart rate, active energy, body fat, floors, times in UTC, days as midnight in UTC, JSON before 2025 | At least two independent programs each, among them [allos](https://github.com/FloorLamp/allos), [OwnHealth](https://github.com/GeiserX/OwnHealth), [fitbit-port](https://github.com/KanisornPutt/fitbit-port), [deterred](https://github.com/SqrtMinusOne/deterred), [aura](https://github.com/gdorgian/aura) |
| Google: not certain, so not shown | Unit of weight and distance and the time zone of workouts in the JSON files, VO2 max, nights without stages |
| Samsung: steps on the phone | [Samsung](https://www.samsung.com/us/support/answer/ANS10001379), [compress in My Files](https://www.samsung.com/in/support/mobile-devices/how-to-compress-files-in-my-files-app-on-samsung-galaxy-devices/) |
| Samsung: files and folders | [galaxy_watch_data](https://github.com/bastide/galaxy_watch_data) |
| Samsung: meaning of columns and codes | Samsung's own pages for [daily steps](https://developer.samsung.com/health/android/data/api-reference/com/samsung/android/sdk/healthdata/HealthConstants.StepDailyTrend.html), [sleep stages](https://developer.samsung.com/health/android/data/api-reference/com/samsung/android/sdk/healthdata/HealthConstants.SleepStage.html), [weight](https://developer.samsung.com/health/android/data/api-reference/com/samsung/android/sdk/healthdata/HealthConstants.Weight.html), [workouts](https://developer.samsung.com/health/android/data/api-reference/com/samsung/android/sdk/healthdata/HealthConstants.Exercise.html) |
| Apple: steps on the iPhone | [Apple](https://support.apple.com/guide/iphone/iph5ede58c3d/ios) |
| Apple: form of the file | [health-sync](https://github.com/aslobodnik/health-sync), names in other languages: [healthkit-to-sqlite](https://github.com/dogsheep/healthkit-to-sqlite/issues/11) |
| Xiaomi: steps | [Download](https://www.mi.com/ph/support/article/KA-11566), [move from Zepp Life](https://www.mi.com/global/support/faq/details/KA-231328/) |
| Xiaomi: password, 7 days, 15 working days | One description of a real export: [openmemeband](https://github.com/TouchTechClub/openmemeband) |
| Xiaomi: tables, units, times | The same, [open-health-sync](https://github.com/soma-intelligence/open-health-sync), [MiFitness-Migrator](https://github.com/iamvady/MiFitness-Migrator), [mibandsync](https://github.com/matyasmatta/mibandsync), [newlife-dashboard](https://github.com/camphora0810/newlife-dashboard) |
| Xiaomi: codes of the sleep stages | The first two only. One compared them with the totals of a real export |
| Zepp Life: the page, all types and dates, 7-Zip | [zepp-life-takeout](https://github.com/difeid/zepp-life-takeout), [Zeitgeber](https://github.com/jimliddle/Zeitgeber). They do not agree with [others](https://github.com/ZhannaM85/turtle-steps-to-the-goal/issues/365) on whether the password is on the page or in the email |
| Zepp Life: folders and columns | [xiaomi-mi-fit-data-export](https://github.com/zoilomora/xiaomi-mi-fit-data-export), [liftlog](https://github.com/chandlereskey/liftlog), older columns: [mi-band-data-interpreter](https://github.com/ViniciosLugli/mi-band-data-interpreter), [mi-band-sleep-data-plotter](https://github.com/stephaneseng/mi-band-sleep-data-plotter) |
| Zepp Life: metres, kg, percent, minutes, days in local time, other times in UTC | At least two of [zepp-life-takeout](https://github.com/difeid/zepp-life-takeout), which compared days and nights with a second source, [healthOS](https://github.com/alexshibu1/healthOS), [maxhealth](https://github.com/pete-maxhealth/maxhealth), [health-dashboard](https://github.com/fcardia/health-dashboard), [Exploring-my-MiFit-Data](https://github.com/Emmanuelbett67/Exploring-my-MiFit-Data), [Zeitgeber](https://github.com/jimliddle/Zeitgeber) |
| Zepp Life: codes of workouts 1, 6, 9 and 14 | [open-fit-project](https://github.com/mstraa/open-fit-project), which checked the speeds, [zepp-life-takeout](https://github.com/difeid/zepp-life-takeout), [zepp-mcp](https://github.com/DhavalBhimani44/zepp-mcp), [zepp-life-mcp](https://github.com/kubulashvili/zepp-life-mcp) |
| Zepp Life: not certain, so not shown | The time zone of the heart rate of the whole day and of everything per minute, whether calories include those at rest, whether muscle is in percent or kg, naps. Other codes of workouts, on which the sources disagree, are shown with their number |
| Zepp Life: nights one day too early in some files | [health-dashboard](https://github.com/fcardia/health-dashboard) and [Zeitgeber](https://github.com/jimliddle/Zeitgeber). Both saw it, but blame different tables. [healthOS](https://github.com/alexshibu1/healthOS) had a file without it |
| Garmin: steps, 48 hours, 30 days | [Garmin](https://support.garmin.com/en-US/?faq=W1TvTPW8JZ6LfJSfK512Q8) |
| Garmin: recordings | Garmin's description of the FIT format, as in [muktihari/fit](https://github.com/muktihari/fit). For the rest see [what is in the recordings](garmin-recordings.md) |
| Health Connect: export and import | [Google](https://support.google.com/android/answer/15323271), and the source code of Android 15 and 16 (`DatabaseMerger.java`) |

Only facts about the files were taken from these programs, no code.
