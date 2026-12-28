# iPhone

Apple Health reaches vitalsink through the free app [Health Bridge](https://github.com/roian6/apple-health-ai-bridge). vitalsink takes the place of the app's own receiver, the app stays unchanged.

So far this is tested with synthetic data only, against the published format, the sample files and the source code of the app. No real iPhone has been paired yet.

## What you need

- An iPhone with iOS 18 or later.
- The app, from the [App Store](https://apps.apple.com/us/app/health-bridge-for-ai/id6786152806) or [built yourself](https://github.com/roian6/apple-health-ai-bridge/blob/main/docs/self-build.md) with a Mac and Xcode. Version 1.2.4 is the one compared with this server.
- A private HTTPS address for vitalsink that the phone can reach, at home and away. See [private network](network.md). A proxy must pass on the paths `/health`, `/v1/capabilities`, `/v1/pairing/redeem` and `/v1/batches`, must not redirect them, and must allow bodies of 5 MB.
- The adapter switched on: `VITALSINK_ADAPTERS=health-bridge`, with commas between several names.

Use one iPhone per person. Two phones with the same Apple account would send the same data twice.

## Pair

The [web app](web-app.md) leads through all steps, under **Devices**, **Connect something**. Or on the server:

```sh
just admin pair --url https://vitalsink.example anna health-bridge "Anna's iPhone"
```

1. Scan the QR code with the iPhone camera and open it in Health Bridge. The terminal must be at least 87 columns wide. You can also paste the link in the app.
2. Choose what to share. iOS never tells an app which types you refused, so a missing type looks like one without data.
3. Tap **Sync Now**, then switch on **Automatic Sync**.
4. Check `just admin status`.

Without `--url` you get only the code. Enter it in the app together with the address. The proxy must then pass on the original host name, in `Host` or `X-Forwarded-Host`.

The QR code and the link contain the pairing code. It works once, for 20 minutes. They are printed to your terminal only, not to the container log.

Pairing again adds a device and leaves the old one active. Revoke the old one with `just admin device revoke <id>`.

## When it syncs

iOS decides when an app may work in the background. A sync can take hours, and Apple Health cannot be read while the phone is locked. That is not a server error: `status` shows when the last message arrived. Opening the app and tapping **Sync Now** is the quickest way to get everything.

What could not be sent stays on the phone. If the server has a problem, the app tries again by itself. If the server refuses a batch as invalid, the app holds it until you retry, and the original is kept here as `failed`.

## What arrives

| In Apple Health | In vitalsink |
|---|---|
| Steps | Single readings per device, and day totals |
| Active and resting energy, walking and running distance, flights climbed | Day totals of completed days only |
| Heart rate, resting heart rate, HRV (SDNN), breathing rate, blood oxygen, body temperature, blood pressure, blood glucose, VO2 max | Single readings |
| Weight, height, body fat, lean mass, water | Single readings |
| Sleep | Sessions with stages |
| Workouts | Summaries: kind, start, end, duration, energy, distance |

| Everything else the app reads, such as food (energy, protein, carbohydrates, fat, fiber), exercise and stand time, walking heart rate, wrist temperature, distances of cycling, swimming and snow sports, running and walking form, noise, BMI | Kept, not shown |

"Kept, not shown" means that no metric matches yet. The originals stay, the [download](web-app.md#settings) has them, and `status` counts them by name. Once a version knows such a type, a [replay](operating.md#messages) brings the values out. Wrist temperature is among them because Apple gives an absolute value.

**People choose in Apple Health** which types the app may read. vitalsink takes all of them.

### An iPhone that is already paired

Earlier versions told the app to keep food on the phone. Now they accept it, and nothing needs to be paired again. Automatic sync starts with the food of the last day. Tap **Sync Now** once to send the older entries, as far back as the history chosen in the app.

### Known gaps

- **Workouts are summaries only.** No route, no heart rate curve, no laps, and not which device recorded them.
- **Not in the app at all:** cycle, symptoms, mindfulness, ECG, medication, and vitamins and minerals of food. vitalsink cannot ask for them, because the app can only be told whether to send food.
- The format has no local time for single readings. Days follow the time zone of the tenant, also when travelling. Day totals keep the day of the phone.
- The app's Cloud sync through iCloud is not supported.

### Steps and energy

iPhone and Watch count the same walk, so their readings are separate sources and never added up. Apple removes the overlap in its day totals. These are a source of their own, `daily totals`, which is shown first unless you [choose another order](operating.md).

Today comes from the single readings until its total arrives.

### Sleep

- The app groups the pieces from Apple Health into sessions. A gap of more than 30 minutes starts a new one. vitalsink keeps these sessions.
- When a piece arrives late, the app sends the night again under a new id and deletes the old one in the same batch.
- iPhone and Watch can describe the same minute differently. Then one stage counts: awake, then deep, REM, light and last in bed.
- Sleep without a known stage is sent by the app as light sleep.
- A night with only "in bed" counts with its full length as sleep.
- After a new installation the app sends all nights again under new ids. The old ones in that period are then replaced.

## What the app sends, and where

Reviewed in the source code at commit [`4bcc49c`](https://github.com/roian6/apple-health-ai-bridge/tree/4bcc49c0d63afebbce14a5ad9c875d3e6b63e3a7), 12 commits after the tag of App Store version 1.2.4. The batch format is the same in both. The App Store build itself cannot be compared with the source.

- With the direct connection, health data goes only to the paired address. The review found no analytics, advertising or other upload.
- The app only reads Apple Health.
- Each batch contains the values, their times and ids, and for single readings the name and model of the device and the name of the app they come from. **These names can contain your own name**, for example "Anna's Apple Watch". They stay in the stored originals. As source, vitalsink uses the model and the id of the app, and the device name only if there is no model.
- The phone makes its own access token and keeps it in the keychain. vitalsink stores only a hash.
- The app also has links to its own website for help and privacy. They open only when tapped.

## Differences from the app's receiver

- A batch with impossible values, such as a negative weight, is confirmed. The values are left out and counted in `status`.
- After a new installation, a delayed batch of the old one is accepted instead of refused.
- There is no limit on pairing attempts per address. A code locks after five wrong attempts.
