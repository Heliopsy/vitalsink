# Web app

Pages for people, on the same address as the uploads: look after devices, settings and people in the browser. Everything also works without JavaScript.

**State:** tested in a browser with invented data at 360 to 1920 pixels width, in light and dark mode. The home screen icon was not yet tried on a real phone. The QR codes were read with a decoder, not with a phone. Garmin was tested with invented answers only.

## First sign-in

Each person needs a password, and somebody should be administrator:

```sh
just admin web password anna
just admin web admin anna on
```

The first command prints a password once. Open the address of vitalsink and sign in with the name `anna`. Then change the password under **Settings**.

Use the [private HTTPS address](network.md). On the server itself, `http://127.0.0.1:8080` works too, but without a link and QR code for phones.

The health pages are in the bar at the top, on phones at the bottom. All other pages are in the menu behind your name. **Choose the bar** in that menu changes which pages are where.

## On the home screen

Open the [private HTTPS address](network.md) on the phone and sign in. It then opens like an app, without the bars of the browser.

Use **Install as an app** in the menu behind your name. In Chrome, Edge and their relatives it installs at once. Elsewhere it leads to the steps:

- **iPhone:** in Safari, tap **Share**, then **Add to Home Screen**.
- **Android:** in Chrome, open the menu and tap **Add to Home screen**.

Browsers allow this only over HTTPS.

The phone keeps no health data for later. If the server cannot be reached, the page does not open.

## Devices

The first line says whether something needs attention. Below it is each phone, script and Garmin account, with the time of its last data.

- **Connect something:** choose what you have and on which system. The page then shows all steps for it: what you need, how to install the app, what to allow, how to pair, how to keep it running, what does not arrive and what to check. Each has its own address, for example `/devices/connect/garmin/key`. For a script there are commands to copy for Linux, macOS and Windows. What was tried on a real system is in [Connecting clients](connect.md).
- **The code:** shown once with a link and a QR code, and works once, for 20 minutes. Reloading does not show it again.
  - A new code replaces one that you have not used yet, also one made with `just admin pair`. So pair one device after the other.
- **Does it arrive?** The page with the code notices by itself when the device is paired and when its first data is here. `/devices/check` shows the same for the newest device, with what to check if nothing came.
- **Ways that are turned off** stay visible and say what to change, such as `VITALSINK_ADAPTERS` or a missing HTTPS address.
- **Needs a look:** a phone that sent nothing for 2 days, a device that sent nothing in the first day, a message that could not be read, or a problem with Garmin. A script can be silent as long as it wants.
- **Rename:** each phone or script has it here. For the watches and apps behind your data, open **Watches and apps behind your data** below. Their names are shown on all pages, in Grafana and in the spreadsheet files of your download. The stored data does not change. An empty name brings back the usual one. Garmin itself stays "Garmin" in the list of connections.
- **Block:** the device can never send again. Its data stays. Pair it again to undo this.
- **Stored:** about how much space the data of each connection takes on the server, and of all together. 1 MB is a million bytes.
  - **Original messages** are what the devices sent, compressed. Their size is exact. Usually the values read from them need far more, because each can be found on its own.
  - **About:** counting millions of values would be slow, so the page multiplies their number, known from the daily summaries, by the usual size of one. In tests with invented data for people with 45,000 to 3 million values it was at most a quarter off, mostly about a tenth. Insights, some percent, are left out.
  - **Two devices of one kind** share the space of their values by how many each has sent. That is a guess if one sends the same values again more often. If you let old messages be deleted, it is not known any more, and each shows only its messages.
  - **Only messages are shown** while the summaries of many days are still being made, mostly for some minutes, and always if daily summaries are off for a metric.
  - Blocked devices and a disconnected Garmin account stay in the list and in the total, because their data stays.
- **Garmin:** enter, replace or forget a [Garmin key](garmin.md), or fetch at once with **Fetch now**. It works only if `VITALSINK_GARMIN_SECRET` is set, which `just up` does. The page shows when data was last fetched, how far the history is and whether the key ends soon.

- **Old data:** the steps for [past years](backfill.md) from each maker, and the upload of the file. A background job reads it, and the page shows how far it is and what came of it.

### Sync history

**Devices**, **Sync history** shows for each day what arrived from each source and what became of it. Messages with the same result are one entry, with the hours to open.

| Result | Meaning |
|---|---|
| Arrived | Read completely. Messages from before this page existed show only their number |
| Kept, not shown | The messages held only data that vitalsink has no metric for yet, for example food. That is no error: the originals are kept and are in your download. After an update that knows the type, a [replay](operating.md#messages) brings the values out |
| Nothing new | Garmin had nothing new, or the messages held no values |
| Partly read | Some values were left out as impossible, for example a time in the future |
| Failed | A message could not be read, or Garmin could not be asked. The entry says why and what to do |
| Waiting | Stored, but not read yet. This happens by itself |

- **Problems** shows only what failed or was read in part, also from long ago.
- **Fetch from Garmin now** does not wait for the next hour. It is refused while Garmin asks to wait, and within 5 minutes of the last fetch.
- **Read again** tries a failed message once more, which helps after an update. **Read all again** hands all of them to a background job. Nothing is stored twice.
- Originals that you chose to delete are gone from the history too. Fetches that brought nothing are listed for 90 days.

## Map

**Map**, in the menu behind your name and on **Activity**, shows the routes of all workouts that were recorded with GPS.

- **Area and year:** routes far apart are on maps of their own, named after the nearest city. The numbers say how many routes there are.
- **Timeline:** **Play** adds the routes month by month, and the slider goes to any month. Darker lines are newer, in dark mode lighter ones.
- **Zoom** with the buttons, two fingers, or Ctrl and the mouse wheel. A click on a route opens its workout, whose page has the same route coloured by speed or pulse.
- **Streets** appear if the server has a [map file](map.md) for this area. Then Ctrl and the wheel still zoom, and on a phone two fingers move the map. Without a file there are only the routes, because another map server would learn where you were. The names of cities are part of vitalsink.
- **Missing routes:** some sources send none. On Android, allow **exercise routes** for HealthLog Sync in Health Connect.
- Unlike a [shared picture](#share-a-picture), these pages show where a route begins and ends. Only you can open them.

## All time

**All time**, next to it, has sums, records with their day, milestones, and a table for each year and each sport.

- Each day and each workout counts once, also with several devices. It is the source that the other pages show.
- Days without data are missing from the sums. A wrong value of a device can be a record: the link leads to its day.
- **On foot** leaves out days with more than 1.3 m for each step, because Garmin adds bike rides to the distance of a day.
- **Heartbeats** are an estimate: the average pulse of each day with a pulse, times its minutes. **Mount Everest** counts 3 m for a floor.

## Your week

**Your week**, in the menu behind your name, shows the last full week, Monday to Sunday, beside your usual week. From Monday to Wednesday, **Today** has a link to it, once there is a usual week. `/week` always opens the last full week, and `/week?week=2026-12-21` the one with that day.

- **Usual** is the middle one of up to 8 weeks before. That needs 4 days with data in the week, and 3 such weeks before it. Otherwise the page says that nothing was compared.
- **Sleep, steps, distance on foot, active minutes and resting pulse** are averages of the days with data. Workouts are sums. A day without a workout counts as a day without training if a device was used, otherwise as unknown.
- **Notes** about these days are listed. They are not on the shared picture.
- **All-time records of this week** are those that still stand today.
- **Share** makes the same picture as [My last 7 days](#share-a-picture), for the week that is shown.

## Notes

Write what was special about a day, such as "sick", "travel" or "new watch": **Add a note** on **Today** or on any other day, or **Notes** in the menu behind your name, which lists all of them.

- A note is up to 80 characters long, about one day or several, also up to a year ahead. You can change or remove it at any time.
- **Charts** have a short bar under these days. The text is beside the values when you point at the day, and in the table. A mark for a week or month shows the notes of all its days. The pulse of the last hours and the small charts on **Today** have no marks.
- [Grafana](dashboards.md) marks the days too.
- Only you see your notes. They are never on shared pictures. They are in your download, in `complete.jsonl`.

## Goals

**Goals**, in the menu behind your name, is for what you want to reach, with any device. None is set at first.

| Goal | For | Counts |
|---|---|---|
| Sleep | Each night | Naps included. It is also the sleep target of [Insights](insights.md#sleep-target) |
| Steps | Each day | From the device that the other pages show |
| Active minutes | Each week | Moderate minutes, and vigorous ones twice |
| Workouts | Each week | Every workout, also short ones |
| Weight | Once | From the weight on the day you set the goal, up or down |

- **A card** shows where you are now, the last 28 days or 12 weeks, how often you reached the goal, and how many in a row. **Today** has the same cards.
- **Marks:** tall means reached, low means missed, a thin line means no data, and dashed means still going on.
- **A changed goal** counts from today. Earlier days keep the goal they had, and days before your first goal are measured with that one.
- **In a row:** a day or week without data ends a row, and the card says so. The one that is still going on does not.
- **The goal of your watch** stays on **Activity**, with its name.
- **Suggestions** come from your own data and say why. **Accept** sets the goal, and nothing changes before that. See [how they are calculated](insights.md#suggested-goals).
- There are no reminders and no praise. Turn off each goal at any time.

## Compare devices

**Compare**, in the menu behind your name, is for people with more than one device, for example a Garmin and a Samsung watch, or an iPhone and an Android phone. It lists every value that more than one source measured.

- **Upper chart:** one line for each source. Lines 3 and 4 are dashed. The table has all sources, also from the fifth on.
- **Difference:** how far the others are from the source that the other pages show. Which one that is can be changed under **Settings**, **Which device to show**, or right there.
- **Side by side:** averages and differences use only days on which both have data. Today is left out for values that still grow, such as steps. In the charts of a long period, one mark is the average of the days that this source has in that week or month.
- **Exactly the same values** on 9 of 10 days are reported as a probable copy. This happens when Garmin Connect writes into Health Connect and the direct Garmin connection is on too.
- **HRV** of an Apple Watch (SDNN) and of most other watches (RMSSD) are two different figures and are never compared.
- The page does not say which device is right. Nobody can know that from the numbers alone.

A device that is connected in two ways is two sources here, for example "Garmin Connect, My phone" and "Garmin".

## Settings

- **Nickname:** shown on your own pages instead of your user name, and on pictures if you tick it. Up to 40 characters in any language, also emoji. You still sign in with the user name, and administrators and commands see only that one.
- **Light or dark:** Auto follows your device. It is also in the menu under your name. The sign-in page always follows the device.
- **Pages in the bar:** one to five pages in the order you like, for example Goals first. The rest is in the menu, so nothing gets lost. It counts on every device on which you sign in.
- **Region and format:** only for you. Without a choice, dates look like 28 Dec 2026, the clock has 24 hours, weeks start on Monday and values are metric.
  - **Units:** US units are lb, miles, mph, ft and °F. Everything else, such as drinks in litres, stays the same. The database, exports and Grafana stay metric.
  - **First day of the week** changes the calendar and the weeks in the charts of a long period. The training load is stored per week from Monday to Sunday and stays so.
  - **Time zone:** decides when a day begins. After a change, all past days and insights are calculated again within some minutes. Readings that brought their own local time keep their day. See [changing a time zone](operating.md#changing-a-time-zone).
- **Password:** at least 12 characters. All other sessions end.
- **Which device to show:** for each value that more than one source measured, for example steps from one watch and sleep from another. On a day on which it has no data, the next one in the list is shown. The others stay stored. You can also choose it on the **Compare** page. Automatic means the normal order.
- **Insights:** turn each one on or off, set the maximum heart rate, see [Insights](insights.md).
- **Messages:** what your phone or computer tells you, see [Messages](#messages).
- **Download your data:** one ZIP file with all your health data. `README.txt` in it explains the files, units and times.
  - **For a spreadsheet:** `daily-summaries.csv`, `readings.csv`, `sleep.csv` and `workouts.csv`, without what a device deleted or corrected. A name that starts like a formula gets a `'` in front.
  - **Everything:** `complete.jsonl`, the same as [the export on the server](operating.md#export) but without the content of the originals, and `originals/` with each message exactly as it arrived: from every source, also those that could not be read and data that no page shows.
  - **Folders:** `originals/<source>/<kind>/<day of arrival>/`. A workout from Garmin becomes two files, its entry in the list and the recording of the watch. `README.txt` explains each source and kind that is there, with its units and times.
  - **Deleted before:** if you let vitalsink delete old data, `README.txt` says which period is missing, and `complete.jsonl` names each day whose readings are gone.
  - **Not encrypted.** Keep it in a safe place, or delete it after use.
  - **Size:** 118 MB and 22 seconds in a test with one invented year: 1 million readings and 35,000 messages.
  - If it breaks off, the browser reports an error and the file does not open. Start it again. One download per person runs at a time, and two for the whole server.
- **Connected apps:** tokens for other programs you choose, which read your data through the [read API](read-api.md). Give each a name and choose how long it works: no end, 30, 90 or 365 days. The token is shown once. The list shows when each was created, last used and ends, and **Revoke** stops it at once. A token can read all your health data but change nothing. Up to 20 can work at the same time.
- **Keep or delete data:** everything is kept forever unless you change this. The app first shows what would be deleted now and asks for confirmation. See [deleting old data](operating.md#deleting-old-data).
- **State of the server:** the last backup and background jobs that fail. It is the same for everybody. Administrators can start background work here at once, except the job that deletes old data.

## About

**About**, at the end of the menu behind your name, says what vitalsink does and how it treats your data. It shows the version that runs and links to the source code, these guides, the changes of each version and the place to report a problem. The links open GitHub in a new tab. The page itself loads nothing from there.

## Messages

Under **Settings**, **Messages**, each person chooses what vitalsink tells them. All of it is off at first. Then press **Get messages in this browser** on each phone or computer that should get them, and **Send a test**. An iPhone needs [the home screen](#on-the-home-screen) first, from iOS 16.4 on.

| Message | When |
|---|---|
| A source stopped sending | Once when it is silent for twice as long as its usual longest break of a day, but at least 12 hours. Once more when it sends again |
| Garmin needs a new key | Once when the key has ended or Garmin refuses it |
| It is time for a new file | Once when the last file of a maker is older than the time chosen on [Bring in old data](backfill.md#new-files-later). Again after the same time without a new file |
| Your week is ready | Monday from 8 in the morning, in your time zone, if the last 7 days have data |

- **Usual** comes from the last 60 days. With fewer than 3 days, phones get 2 days and scripts are not watched yet. The server waits another hour before it says anything, so that a restart causes no false alarm.
- **A watch behind a phone** is watched by day: later than twice its usual distance between days with data, and more than 2 days. If the phone itself is silent, only the phone is named.
- **Never watched:** files with old data, blocked devices, and what was silent for more than 30 days.
- **Today** always says which source is silent, without any setting and without a message.
- A message never has a health value. It names the source and when it last sent, and also appears on a locked screen.
- Messages travel through the service of the browser's maker, see [Security](security.md#messages-to-browsers). If that service refuses one, the list says so.
- They are sent about every 5 minutes, and tried again if no service can be reached. A device that is off gets them within a day, or not at all.
- After signing out, a browser still gets messages. Remove it from the list to stop that. Up to 10 browsers per person.
- The server needs the secret that also protects Garmin keys, `VITALSINK_GARMIN_SECRET`. `just up` makes it. If it changes, turn messages on again in each browser.

**State:** encryption matches the example of the standard, and the rest was tested against an invented service. No message has reached a real phone yet.

## Share a picture

The share button on a card of **Today**, on a chart and on a workout makes a picture (PNG) of it for chats and stories. **Share** at the top of **Today** has summaries:

| Summary | Shows | Needs |
|---|---|---|
| My last 7 days | Average sleep and steps, number and time of workouts | Two of the three, averages from 4 days |
| Best day of my week | The most steps in the last 7 full days | 4 days with steps |
| My sleep streak | The longest row of nights in the last year that reached your sleep target. A night without data ends it | 3 nights |
| My personal best | The most steps in one day, of all days there are | 14 days with steps |

- **Choices:** square or tall, light or dark, and ticks for your nickname, the date and the shape of a route. The preview is the picture. Nothing is ticked at first, and the ticks are forgotten when you leave the page.
- **Share** opens the share sheet of the phone. It is there only over [HTTPS](network.md) and in browsers that can share files. **Download picture** always works. The share sheet was not yet tried on a real phone.
- **The nickname** can be in Latin, Greek or Cyrillic letters. Emoji are left out. Your user name is never on a picture.
- **Private:** the picture is made on the server when you ask for it. It is not stored, there is no public link, and nothing is sent to anybody. The file has no metadata. Names of devices and the address of your server are never on it.
- **Route:** only a line, without map, place or scale. At least 400 m at each end are cut off, 12% on long routes, and other parts within about 250 m of these ends too. Somebody who knows the area could still recognise the shape. A route that is too short for this is not offered.
- Once a picture is shared, vitalsink cannot take it back.

## People

Only administrators see this page. The form suggests the time zone of the browser, and without JavaScript the one of the administrator. They add people and make new passwords, each shown once. They do not see health data of others.

These need a command on the server:

```sh
just admin tenant delete ben
just admin web admin ben on
```

A new person also needs `just admin dashboards sync` for Grafana.

## Health pages

**Any period:** Heart, Sleep, Activity, Body and Compare show the last 7, 30 or 90 days, the last year or all data. **Choose dates** takes a first and a last day, and **Earlier** and **Later** move by the length of the period.

- The period is in the address, for example `/heart?from=2026-01-01&to=2026-03-31`, and stays when you change between these pages. If one of the two dates is missing, the period ends today or has 30 days.
- Up to 92 days, one mark in the charts is a day. Up to two years it is a week, and after that a month. The first and last mark can hold fewer days, because only the days that you chose count.
- The average is compared with the same number of days before the period.
- A period that is over shows nothing about the present: no sentence at the top, no pulse of the last 24 hours and no trend. On **Sleep** the large night is the last one of the period. The sleep target in the chart is the one of today.
- The training load has the full weeks, Monday to Sunday, that ended in the period. The training days show at most the last two years.
- Dates that make no sense are corrected, and the page says how. One page shows at most 20 years. In a test with 20 invented years, the slowest page took 0.33 seconds, on a computer with the database in memory.
- The date fields look the way your browser writes dates. All else follows your [settings](#settings).

**Any day:** the arrows on **Today** lead to the day before and after, and `/?day=2026-12-20` opens a day directly. An earlier day is compared only with the 30 days before it. Trends and links are kept for the present only, so an earlier day does not show them. A date that is wrong or in the future opens today.

**Workouts of one sport:** above the list on **Activity**, choose a sport to see only its workouts, with their number and total time. It stays chosen when you change the period. The charts and training days above always count all sports.

**The week at a glance:** the last 7 full days against the 7 before, as the average of the days with data. Below 4 days with data on one side nothing is compared. A day without a workout counts as a day without training if a device was used, otherwise as unknown.

**Values that move together:** the [links](insights.md#links) with their number of days. A pattern is called weak below a correlation of 0.3, moderate below 0.5 and strong from there on. These words are a convention.

**Not measured every day:** weight and similar values are dots, with their 7-day average as a line. If they are so rare that the line would be in many pieces, such as VO2 max after a few runs, there are only the dots.

**Scores, goals and ranges of the device:** some watches judge the day themselves. vitalsink shows that as the maker's opinion and does not calculate it. A card appears only if there is data for it. So far it comes from [Garmin](garmin.md#what-you-get).

| Page | Shows |
|---|---|
| Today | Body Battery after waking up with the range of the day, and the step goal |
| Heart | The HRV over 7 nights in Garmin's range, and the fitness age |
| Activity | Training readiness, load of the last days, endurance score, recovery time, race forecasts and how used to heat you are, from a [file of Garmin](backfill.md) |
| Sleep | Time asleep beside the sleep need, for nights that have both |
| Activity | Days on which the step goal was reached, full weeks in which the goal for active minutes was reached, and sitting time |
| Body | Body Battery, time at each stress level, and BMI |

The step goal is a line in the chart only if it was the same on all days, because Garmin can move it daily. Each day counts by its own goal. For the weekly goal, vigorous minutes count twice, as Garmin does it.

**Night in lanes:** Garmin gives a key only the sum of each sleep stage. If you have uploaded a [file of Garmin](backfill.md) with the same night, its times are used.

**Training days:** each day of the period leads to that day. Larger marks mean longer training.

### The sentence at the top

Each page opens with one sentence from your own data. The rules are fixed, and with too little data there is none.

| Page | Compares | Needs |
|---|---|---|
| Today | The last night with its [normal range](insights.md#normal-range). Without a night, the steps of yesterday | A normal range |
| Heart | The middle resting pulse of the last 7 days with the normal range from before | 4 of 7 days |
| Sleep | The last 7 nights with your sleep target, or with the week before if that insight is off | 5 of 7 nights, or 4 in both weeks |
| Activity | Days with training in the last 7, and steps with the week before | 1 workout, or 4 days in both weeks |
| Your week | Sleep and steps with the usual week. Without one, only the averages | 4 days, and 3 weeks before to compare |
| Body | The [trend](insights.md#trend) of the weight, otherwise the latest weight with its normal range | A weight in the last 7 days |

Differences too small to matter count as the same: 10 minutes of sleep, 5% of the steps, 2 beats per minute, half a kilogram. These limits are our choice.

## Security

- The pages use the limited role of the service. Row-level security in the database keeps people apart, not the pages.
- Five things need a database function that checks the session itself: blocking a device, revoking an app token, changing retention, changing the time zone and everything under People. The service has no right to do them otherwise.
- Passwords are stored as PBKDF2 hashes, sessions as SHA-256 hashes. A session ends after 30 days.
- Wrong passwords are slowed down per name, up to 5 minutes, at the sign-in and when changing the password together.
- A new code, app token or password travels to the next page in an encrypted cookie. It ends after a minute, or when it is shown. The database has only the hash.
- A Garmin key goes to Garmin for the check and is then stored encrypted. The service can read it, because it fetches with it, but no page shows it.
- Nothing is loaded from other hosts, and forms of other sites are refused.
- A download contains only what row-level security shows that person. Tokens, password hashes, sessions and the Garmin key are not in it.
- Browsers are told to store no page. The only service worker shows [messages](#messages). It sees no page and has no store. The icons and the manifest for the home screen are open to everybody and hold nothing personal.

## Limits

- An administrator can make a new password for somebody and sign in with it. That person notices, because the old password stops working.
- Whoever knows a name can slow down its sign-in with wrong passwords.
- Names of people cannot be changed.
- Which summaries are kept per metric can only be changed on the server, with `just admin summary set`.
