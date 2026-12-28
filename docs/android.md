# Android phone

[HealthLog Sync](https://github.com/MBombeck/healthlog-android-sync) (Apache-2.0) reads Health Connect and sends it to vitalsink. Samsung Health, Google Fit, Fitbit and others write into Health Connect.

**State:** the server side is tested with synthetic messages in the app's format. The official app 0.5.1 has paired from a real phone, but no real data has arrived yet. The build script below has not been run yet.

## Reviewed version

Commit `ecdf30e161a930741e59baaf53f064c1f0ae024b` from 2026-12-25, version 0.6.1, read on 2026-12-28. Newer than the last release, see [the official app](#the-official-app). Review again before you change the commit.

| Question | Finding in the source |
|---|---|
| Where does data go? | Only to the address you pair with, over HTTPS. Redirects are not followed |
| Other connections? | None by itself. There is one HTTP client, and it knows only that address. Some buttons open a page in the browser or store: privacy policy, dontkillmyapp.com, Health Connect in Google Play |
| Trackers? | None. No analytics, crash reports, ads or Google Play services. Direct libraries: AndroidX, Kotlin and OkHttp |
| Token | Encrypted with a key in the Android Keystore, left out of backups |
| Writes to Health Connect? | No, it has only read permissions |
| Gradle wrapper | Same checksum as the official one for 9.9.4 |

This was a review of the source and the listed libraries. Nobody has recorded the traffic of a running app yet, and the libraries that those libraries bring along were not checked one by one.

## What it sends

vitalsink tells the app what it wants. The app asks only for the permissions of these types, except elevation, which it reads for workouts.

| Data | Form |
|---|---|
| Heart rate, oxygen | Every reading, for the whole history |
| Resting heart rate, HRV (RMSSD), breathing rate, blood pressure, glucose, body and skin temperature, VO2 max | Every reading |
| Weight, height, body fat, lean and bone mass | Every reading |
| Sleep | With stages |
| Workouts | Type, title, notes, totals, heart rate curve, GPS route if you allow it |
| Steps, distance, floors, active and resting energy, water | One total per day for the whole phone, also if several apps or watches write them |
| Deletions | The id of the record |

With each record come the app and device that measured it. When pairing, the app also sends the phone model, its version and a random id. vitalsink does not store these three.

Not requested, because vitalsink has no metric for it: food, cycle and sexual activity, mindfulness, body water, wheelchair pushes, screen time. Once a type is added, the app sends its history by itself.

## 1. Get the app

Choose one. Both are the same program, but they are signed with different keys. To change later, uninstall the app and pair again. Nothing is lost on the server.

| | Official app | Own build |
|---|---|---|
| Work | Download and open | Build once, and again for each update |
| Version on 2026-12-28 | 0.5.1 | 0.6.1 |
| You trust | That the developer built the file from the public source | The source, and the tools that build it |

Google Play does not have it yet. On 2026-12-28 the developer was [looking for testers](https://github.com/MBombeck/healthlog-android-sync#help-us-get-healthlog-on-google-play), which Google requires first.

### The official app

Download [healthlog-sync.apk](https://github.com/MBombeck/healthlog-android-sync/releases/latest/download/healthlog-sync.apk) on the phone and open it. Android asks whether to allow installing from this source. The [release page](https://github.com/MBombeck/healthlog-android-sync/releases/latest) has the checksum. [Obtainium](https://github.com/ImranR98/Obtainium) can install updates from there.

The parts of 0.5.1 that talk to a server were compared with 0.6.1 on 2026-12-28. It uses the same addresses and the same message format, so it should work with vitalsink. Differences:

- It follows redirects. vitalsink sends none to the app, and a proxy in front of it should not either.
- It has fewer hints on its screens, and some messages have other names.

The link always leads to the newest version, which can be newer than what was compared here.

### Your own build

Needs Podman, git and openssl. It downloads about 2 GB. The Android SDK has its own [license terms](https://developer.android.com/studio/terms), read them first.

```sh
scripts/build-android-app.sh --accept-android-licenses
```

The result is `bin/healthlog-sync.apk`, signed with a key in `secrets/android/` that is created on the first run. The key is never in the container that has network access.

The script builds one reviewed version. After an update of vitalsink that names a newer one, run it again and install the new file over the old app.

**Keep a copy of `secrets/android/`.** Android installs an update only if it has the same key. Without it you must uninstall the app and pair again. Nothing is lost on the server.

The containers are removed. To free the space of the image too, use `podman rmi` with the name in the script.

Copy the file to the phone and open it, or use `adb install bin/healthlog-sync.apk`. Android asks whether to allow installing from this source.

## 2. Turn on the adapter

Add this to `.env`, separated by commas if there are others, and run `just up`:

```sh
VITALSINK_ADAPTERS=healthlog-sync
```

The app refuses plain HTTP and certificates from a private authority, so the phone needs the [private HTTPS address](network.md). `https://<address>/api/version` must open in the phone's browser.

## 3. Pair

The [web app](web-app.md) leads through this and all later steps, under **Devices**, **Connect something**, with a QR code to scan. Or on the server:

```sh
just admin pair anna healthlog-sync "Anna's phone" --url https://health.example.org
```

This prints a code and a link. Either works once, within 20 minutes:

- **Type it:** open the app, enter the address and the code. Upper or lower case and dashes do not matter.
- **Scan it:** show the link as a QR code and scan it with the phone's camera. For example, `qrencode -t ansiutf8` reads the link from standard input. Do not use a website for that, because the link contains the code.

Leave out `--url` to get only the code. vitalsink does not guess the address.

The app then names the server, asks which groups of data to send and opens Health Connect. Allow the types, **background** access and **past data**. Without the last one you get only 30 days. Workout routes need a separate permission in Health Connect.

## 4. Keep it running

- The first import can take hours. Keep the phone on Wi-Fi and power.
- Afterwards the app syncs about once an hour, when Android lets it.
- Samsung: Settings, Battery, Background usage limits, Never sleeping apps: add HealthLog Sync. In the app info, set Battery to Unrestricted and turn off "Pause app activity if unused".
- Samsung Health: Settings, Health Connect: allow it to write each type.
- `just admin status` shows the last message, rejected items and unknown types.

## Gaps

- Totals exist per day only. Steps per hour are not available.
- Whether Samsung Health writes HRV is not confirmed. Its stress score was not found in Health Connect.
- Health Connect totals already merge the phone and other apps, so they count as one source of their own. Connect one phone per person: two would overwrite each other's day totals.
- If the last steps of a day are deleted on the phone, the app does not report it and the old total stays. For water it sends 0.
- If an app deletes a record and writes it again under the same id, and the two arrive in different uploads, the new one can stay hidden until it changes again.
- Disconnecting in the app does not end its access. Use `just admin device revoke <id>`, also for the old entry after pairing again.

## For developers

`internal/adapters/healthlog` imitates HealthLog 1.51.0. It is written from the source of the app, not of the HealthLog server, whose license does not allow that.

- Limits: 500 items, 5,000 samples and 4 MiB per batch, also after unpacking, and 60 batches per minute and device. The app is told these numbers. Every copy of the service counts for itself.
- Each item gets `inserted`, `deleted`, `skipped` or `rejected`. `inserted` also stands for updated and unchanged, which the app treats the same. A record is `rejected` if any part of it was. Readings of days that [retention](data-model.md#retention) deleted are answered as `inserted`, because sending them again does not help.
- A day total is stored from midnight to midnight UTC with offset 0, because the app names the day but no time zone. It never sends shorter readings of the same metric.
- The totals and the curve of a workout stay in `session.details`, see below.

`session.details` of a workout. What the app did not send is left out, and `t` is in seconds since the start of the session:

| Key | Content |
|---|---|
| `curve` | Array of `{"t", "hr"}`, at most 2,000 points |
| `totals` | `distance_m`, `energy_kcal`, `avg_hr`, `max_hr`, `elevation_gain_m`, and under the app's names `heartRateMin`, `steps`, `pauseSec` |
| `route` | Array of `{"t", "lat", "lon", "alt"}`, in degrees and metres, at most 2,000 points |
| `exerciseType`, `title`, `notes` | As in Health Connect |

`curve` and `totals` have the shape all sources share. The route is separate, because the app can send it days later: parts of a session are joined by key, so a route inside `curve` would replace the heart rate. Points from before the start, or without a value, are left out and stay in the original only.

| Status | Meaning | What the app does |
|---|---|---|
| 400 | Compression or key broken | Sends once more without compression |
| 401 | Token or code not valid | Asks the user to pair again |
| 409 | Key used for another batch | Tries later |
| 413, 422 | Too large, or not a batch | Sends halves to find the item |
| 429 | Too many batches | Waits as told |
| 503 | Database fault, nothing is confirmed | Tries later |
