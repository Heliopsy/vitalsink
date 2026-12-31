# Garmin

Every hour, vitalsink fetches what a watch sent to Garmin Connect. It uses the personal API key of each person.

**State on 2026-12-28:** one real account was connected. Heart rate, day totals, sleep, HRV, weight and activities with their files arrived and could be read. VO2 max of walking arrived too, and so did some of the other kinds. Cycling and rowing have not been seen from a real account yet. Their formats come from Garmin's documentation and are tested with synthetic data. Compare the first week with Garmin Connect.

## Connect

1. Sign in to Garmin Connect in a browser and open the [Personal API Key](https://connect.garmin.com/app/settings/personalApiToken) page.
2. Choose **Create Key**, accept the terms and choose how long it is valid: 30, 90 or 180 days, or one year.
3. Copy the key. Garmin shows it only once.
4. Enter it in the [web app](web-app.md) under **Devices**, **Connect something**, **Garmin**, or on the server:

```sh
just admin garmin connect anna
```

The command asks for the key without showing it, then for its last day, because Garmin does not tell vitalsink when a key ends. It checks the key with Garmin before storing it. A wrong key is not stored.

In scripts, use a file that holds only the key. Delete it afterwards:

```sh
just admin garmin connect anna --key-file ./key.txt --expires 2027-06-30
```

There is no option for the key itself, because it would end up in the shell history.

The key belongs to one person. Garmin's terms allow personal use only.

## Fetch at once

**Devices**, **Fetch now** in the [web app](web-app.md#sync-history) fetches without waiting for the next hour. It keeps to the same pace of requests. While Garmin asks to wait, or within 5 minutes of the last fetch, it is refused.

## Renew

`just admin status` warns from 14 days before the end. Garmin also sends an email about a week before.

Create a new key and run `garmin connect` again. It replaces the old one, and the sync goes on where it stopped. Do the same if `status` says that the key does not work any more.

Enter only a key of the same Garmin account. vitalsink does not notice a different one and would mix the data of two people.

## Disconnect

```sh
just admin garmin disconnect anna
```

This forgets the key and keeps the data. Delete the key in Garmin Connect too. After connecting again, the history is checked once more, but nothing is stored twice.

## What happens

| Job | Work |
|---|---|
| `garmin-sync` | Every hour per person: today and the last three days, because watches sync late and Garmin corrects data |
| `garmin-import` | The history, from new to old, one week per person in turn. It ends after a year without data |
| `garmin-more` | [All other kinds](#everything-else): the last days after each hourly sync, and their history. It waits while an hourly sync is due |

- All requests together keep to one per second, also with several people and several copies of the service. If Garmin asks to wait, everything waits.
- One year of history takes about half an hour. After a restart, the import continues with the week it was in.
- After a break of more than two weeks, the import fills the gap.
- Each kind of data is independent. If one is missing or fails, the others still arrive.
- If part of a week fails five times, the import leaves that part out and goes on. The log says so.
- An answer that did not change is not stored again.

## What you get

| Data | Stored as |
|---|---|
| Heart rate, about every two minutes | `heart_rate` |
| Resting heart rate | `resting_heart_rate` |
| Day totals | `steps`, `distance`, `floors`, `active_energy`, `resting_energy`, `total_energy`, `moderate_activity`, `vigorous_activity` |
| Average stress of the day | `stress` |
| Time at each stress level | `stress_rest`, `stress_low`, `stress_medium`, `stress_high` |
| Body Battery | `body_battery_highest`, `body_battery_lowest`, `body_battery_wake` |
| Sitting time and goals | `sedentary_time`, `step_goal`, `intensity_goal` (for a week) |
| Sleep need | `sleep_need`, for the night that it was calculated for |
| VO2 max | `vo2_max` for running and walking, `vo2_max_cycling`, `vo2_max_rowing` |
| Fitness age | `fitness_age`, on the day Garmin calculated it |
| Drinks | `hydration` |
| Sleep and naps | Sessions with [totals](data-model.md#session-details), `sleep_score`, averages for `oxygen_saturation` and `respiratory_rate` |
| HRV during the night, every five minutes | `hrv_rmssd` |
| HRV over 7 nights and Garmin's range | `hrv_week`, `hrv_range_low`, `hrv_range_high` |
| Scale | `weight`, `bmi`, `body_fat`, `body_water`, `bone_mass`, `muscle_mass` |
| Activities | Workouts with totals, heart rate, speed, power, cadence and route |

Garmin gives the pulse over the day and the HRV of each night only for about the last five months, seen with one account. The [file from Garmin](backfill.md) has them for all years, and also stress, breathing and blood oxygen over the day, Body Battery once a minute, when each sleep stage was, training readiness, training load, the endurance score, recovery time and race forecasts. [What is in the recordings](garmin-recordings.md) lists what was found out about them. These values stop on the day the file was made, so vitalsink [reminds you](backfill.md#new-files-later) to get a new one.

Scores such as Body Battery, stress, sleep need and fitness age are Garmin's own estimates. How they are made is not public.

Garmin does not document the unit of the sleep need. Real answers have minutes, so a value that cannot be minutes of sleep (below 2 or above 16 hours) is left out and counted as unknown.

After an update that reads more, vitalsink reads the [stored originals again](operating.md#background-jobs) by itself. Garmin is not asked for them.

The original file of each activity is kept. If it cannot be read, the workout still has its totals, and `status` counts it as an unknown type. Files that other services sent to Garmin as TCX or GPX are kept but not read.

### VO2 max

Garmin estimates it per sport, and the values differ, so each sport has its own metric and its own chart. They are never averaged. Garmin gives a date but no time. The value is stored at noon of that date.

There is a value only if the watch made one. According to the manuals of the [fenix 8](https://www8.garmin.com/manuals/webhelp/GUID-EECCAC99-90D6-4AB1-9A3A-EC433D3365E2/EN-US/GUID-3E971364-A756-4057-B22D-C41250B2A82B.html) and the [Venu 3](https://www8.garmin.com/manuals/webhelp/GUID-9CC4A873-E034-4A06-B2E0-636DCFE760EE/EN-US/GUID-544723AB-D323-480F-8A07-911E89C043A4.html), that takes a run or walk outdoors, or a ride with a power meter, of at least 15 minutes with a pulse of at least 70% of the maximum. Not every watch can do it.

### Everything else

vitalsink fetches all that a personal key can read, so that you can take your data with you. What it has no place for is kept as the original. The [sync history](web-app.md#sync-history) says "kept, not shown", and your [download](web-app.md#settings) has it with an explanation.

| Kind | Holds | Asked |
|---|---|---|
| `vo2-max`, `hydration` | See above | 28 days at once |
| `fitness-age` | The last value up to a day | For every 7th day |
| `body-battery` | Some values over the day | 28 days at once |
| `day-overview` | Sums of the day in a newer form | 28 days at once |
| `wellness-activity` | Breathing exercises and similar | 28 days at once |
| `weight-goal` | Weight goals | 28 days at once |
| `blood-oxygen` | Over the day | Each day |
| `food` | Food diary with goals | Each day |
| `cycle`, `cycle-day` | Menstrual cycle or pregnancy, and the diary | Each day |
| `activity-detail`, `activity-workout` | More about each workout and its parts, and the plan behind it | Each activity, again when it changes |
| `profile`, `heart-rate-zones`, `activity-types` | Settings and names | Once a day, stored only when changed |

- **Same protection:** food and cycle are stored, separated between people, backed up and deleted like all other originals. To keep them away from vitalsink, do not write them down in Garmin Connect.
- **Time:** each hourly sync takes about 25 seconds longer. The history takes about 1,600 requests more per year, plus two per workout. That is about half an hour, on top of the half hour for the main data. The kinds that pages show come first.
- **Own progress:** each kind has its own. So an account that was connected before gets the whole history of a new kind too.
- **Retention:** if you let vitalsink delete originals, this data goes with them, because nothing else has it.

Not fetched, because it is a copy:

| Path | Same as |
|---|---|
| `/sleep-service/sleep/dailySleepSummariesByDate` | `sleep` |
| `/hrv-service/hrv/daily/{from}/{to}` | The summary in `hrv` |
| `/weight-service/weight/all` | `weight` |
| `/usersummary-service/stats/steps/daily/{start}/{end}` | Steps, distance and goal in `daily-summary` |
| `/usersummary-service/stats/stress/daily/{start}/{end}` | The stress figures in `daily-summary` |

## What is missing

- **Sleep stages over time.** Garmin gives only how long each stage lasted, so `session_stage` stays empty. The time asleep is right. The [file from Garmin](backfill.md) has the times, and a night that is in both shows them.
- **Pulse over the day of older days.** For one account it went back about five months. Before that Garmin gave only the resting pulse. The request that brings it back in Garmin's own app answers "not found" to a personal key (tried on 2026-12-29). What vitalsink has fetched once, it keeps.
- **Stress over the day.** The API has only sums for the day.
- **Training readiness, training status, race predictions, blood pressure.** The API does not have them.
- **The watch.** The answers do not name it, so all data of a person counts as one source.
- **Deleted activities.** They stay in vitalsink, because Garmin does not report deletions. The same goes for a deleted weight if it was the only one of its day.

## State

The table `garmin_account` has one row per connected person. Dashboards may read all of it.

| Column | Meaning |
|---|---|
| `key_expires_at` | Last day of the key, as entered |
| `last_success_at` | Last complete hourly sync |
| `last_error_at`, `last_error` | Last problem. It is over if `last_success_at` is later |
| `paused` | The key does not work. Nothing is fetched until a new one is entered |
| `imported_from` | The history has been fetched back to this day |
| `import_done` | Nothing is left to import |

| `last_error` | Meaning |
|---|---|
| `key_expired`, `key_rejected` | Enter a new key |
| `key_unreadable` | `secrets/garmin_secret` changed. Enter the key again |
| `rate_limited`, `token_rate_limited` | Garmin asked to wait. It continues by itself |
| `unreachable`, `token_http_...` | Garmin or the network is down. The next try is in 15 minutes |
| `<kind>_http_4..` | Garmin refuses this kind of data. The others go on |
| `<kind>_http_5..` | Garmin failed. The next try is in 15 minutes |

`garmin_run` has one row per sync, and per failed week of the import, for 90 days: when it started, how many answers were new, and the same codes. People see it as [sync history](web-app.md#sync-history).

`garmin_kind` has one row for each kind that `garmin-more` fetches: from which to which day it was asked for, whether the history is `done`, and the last `problem`. Such a problem never counts for the account. A kind that Garmin refuses is asked again after a week, one that failed after 15 minutes.

The date alone does not pause anything. Garmin's answer decides, in case the date was entered wrong.

## Encryption

Keys are encrypted with AES-256-GCM. The secret for that is in `secrets/garmin_secret`, made by `just up`, and never in the database. Keep a copy apart from the database backups. It also protects what [messages](web-app.md#messages) need. If it is lost, enter the keys again and turn messages on again in each browser; no health data is lost.

The 24-hour tokens that Garmin gives for a key are only held in memory.

## Addresses and their origin

All are on `https://personal.connectapi.garmin.com`. Checked on 2026-12-28 in Garmin's [API description](https://developer.garmin.com/gc-developer-program/personal/swagger-docs/) (OpenAPI, version 1.0.0) and in Garmin's own [Python client](https://github.com/garmin/connect-personal-api-python) 1.1.0.

| Path | In API description | In Garmin's client |
|---|---|---|
| `POST /personalapitoken-service/personal-api/personal-api-key/token` | on the page [Personal API](https://developer.garmin.com/gc-developer-program/personal/personal-api/) | yes |
| `GET /wellness-service/wellness/dailyHeartRate?date=` | yes | yes |
| `GET /usersummary-service/usersummary/daily?calendarDate=` | yes | no |
| `GET /sleep-service/sleep/dailySleep?date=` | yes | yes |
| `GET /hrv-service/hrv/{date}` | yes | yes |
| `GET /weight-service/weight/range/{start}/{end}?includeAll=true` | yes | yes |
| `GET /metrics-service/metrics/maxmet/daily/{start}/{end}` | yes | yes |
| `GET /fitnessage-service/fitnessage/v2/{date}` | yes | yes |
| `GET /usersummary-service/stats/hydration/daily/{start}/{end}` | yes | yes |
| `GET /wellness-service/wellness/bodyBattery/reports/daily?startDate=&endDate=` | yes | yes |
| `GET /usersummary-service/v2/dailysummaries?startDate=&endDate=` | yes | yes |
| `GET /wellnessactivity-service/activity/summary/range/{from}/{to}` | yes | yes |
| `GET /goal-service/goal/user/effective/weightgoal/{start}/{end}` | yes | yes |
| `GET /wellness-service/wellness/daily/spo2acclimation/{date}` | yes | yes |
| `GET /nutrition-service/food/logs/{date}` | yes | yes |
| `GET /periodichealth-service/menstrualcycle/summary/{date}` | yes | yes |
| `GET /periodichealth-service/menstrualcycle/dayview/{date}?todayDate=&includeAnalysis=true` | yes | yes |
| `GET /activity-service/activity/{id}` and `.../workouts` | yes | yes |
| `GET /userprofile-service/userprofile/settings` | yes | yes |
| `GET /biometric-service/heartRateZones/v2` | yes | yes |
| `GET /activity-service/activity/activityTypes/simple` | yes | yes |
| `GET /activitylist-service/activities/search/activities?startDate=&endDate=&start=&limit=` | yes | yes |
| `GET /download-service/files/activity/{id}` | yes | yes |

The answer for VO2 max is described there as a list with `generic`, `cycling` and `rowing`, each with `calendarDate`, `vo2MaxPreciseValue` and `vo2MaxValue`. A [test by another project](https://github.com/cgradbad89/training-web/blob/main/audits/garmin/GARMIN_DAILY_HEALTH_VALIDATION_2026-12-03.md) with a real account found the same names, and [garmin-mcp](https://github.com/ylligashi/garmin-mcp/blob/main/docs/garmin-api.md) reads them too. Days without a value are left out by Garmin.

The fitness age is described as a list. Real accounts give a single object, according to the same test, so both are read.

Not documented by Garmin, so it is handled carefully:

- **Rate limits.** Garmin says that they exist, but gives no numbers. One request per second is what an [Open Wearables fork](https://github.com/lawlessminimalist/open-wearables) (MIT) found to work with a real account. No code was taken from it.
- **Times.** The documentation names several forms. All of them are read.
- **Weight.** It is documented in kilograms, while other Garmin interfaces send grams. Values of 500 and more count as grams.

Activity files are read with [muktihari/fit](https://github.com/muktihari/fit) 0.28.8 (BSD-3-Clause, active, checked on 2026-12-28). Its message definitions come from Garmin's FIT SDK, which has a [license of its own](https://github.com/muktihari/fit/blob/v0.28.8/LICENSE-FIT-SDK).
