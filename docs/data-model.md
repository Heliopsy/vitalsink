# Data model

| Table | Content |
|---|---|
| `tenant`, `credential` | People and their device tokens |
| `pairing_code` | One-time codes, hashed |
| `app_token` | Tokens of programs that [read](read-api.md) a person's data: name, scope `read`, hash, end, last use, revocation |
| `changed_day` | Per metric and local day, the id of the transaction (`xid8`) that last changed its combined view. The summary job and a new order of sources write it, the [read API](read-api.md#staying-in-sync) reads it |
| `source` | One provider, device and app. `own_name` is what the person calls it |
| `metric` | Name, unit and kind: sample, total or score |
| `raw_message` | Originals, compressed by PostgreSQL, with adapter, message kind and device for replay, and with the day or activity that was asked for (`subject`) if we fetched them. Also what the last parsing found: how many readings, sleeps and workouts, unknown types, the number of rejected items and the readings that came too late. `stored_size` is the size of the compressed original, empty until the message is parsed or has failed |
| `import` | Files with [old data](backfill.md) and what came of them: numbers and names of types, never values. The file itself is deleted |
| `reading` | One value with time, source and unit |
| `session`, `session_stage` | Sleep and workouts. Totals, route and workout curve are in [`session.details`](#session-details) |
| `deleted_record` | Record ids a source reported as deleted, also those never seen |
| `summary` | Hourly and daily figures per source. `hour_at` is empty for the whole day |
| `insight` | Calculated patterns with a formula version, see [insights](insights.md) |
| `insight_setting` | Insights a tenant turned off, sleep target and maximum heart rate |
| `insight_part` | Hash of what each month of insights was calculated from |
| `workout_heart_rate` | Seconds per heart rate of each workout, read once from its curve. `source_id` names the source whose readings stand in if it has none |
| `dirty_period` | Days per source and metric that need new summaries, one mark per storing transaction |
| `metric_setting`, `source_priority` | Settings per tenant |
| `region_setting` | How a person reads dates, times, weeks and units in the web app, light or dark pages, and which pages are in the bar. No row means the defaults. Stored values stay metric |
| `nickname` | What a person is called on their own pages and shared pictures. No row means the user name |
| `goal` | What a person wants to reach, with the day from which it counts. Without a value it was turned off. For sleep, `insight_setting` has the present one |
| `day_note` | What a person wrote about one or more of their days, up to 80 characters |
| `combined_day`, `combined_hour` | Views that show one source |
| `import_reminder` | After how many days a new file of a format is due, 0 for never. No row means 90 |
| `alert_setting` | Which [messages](web-app.md#messages) a person wants. No row means none |
| `alert_state` | What was noticed and told already, so that nothing is told twice |
| `push_device` | Browsers that get messages. Their address and keys are encrypted |
| `push_key` | The encrypted key pair with which messages of a person are signed |
| `retention` | How many days a tenant keeps originals and readings. No row means forever |
| `expired_day` | Days per source and metric whose readings were deleted. With `has_readings`, a day that a new time zone would have mixed with one of these |
| `expired_record` | Newest version of a deleted record, if an older one is still hidden on another day |
| `kept_day` | Days that are old enough but could not be deleted in the last run |
| `job_state` | Last success and last error of each background job |
| `garmin_account` | State of a person's [Garmin connection](garmin.md#state): end of the key, last success, last error, progress of the history. Holds no secret |
| `garmin_key` | The encrypted key. Only the service can read it |
| `garmin_answer` | Hash of the last answer per question, so that unchanged ones are not stored again |
| `garmin_run` | When Garmin was asked, how many answers were new and what failed. Kept for 90 days, without health data |
| `garmin_kind` | How far each other kind of Garmin data, such as VO2 max, has been fetched |
| `garmin_pace` | When the next request to Garmin may start, for all tenants together |
| `backup_state` | One row: last backup, its size, last copy, last error |

`internal/ingest` stores messages, readings and sessions. The full design is in the [build plan](../openspec/changes/build-vitalsink/design.md).

The schema `river` belongs to the job engine and holds its queue. Jobs have no arguments, so it contains only job names, times and error messages. Lost queue entries are no problem: jobs find their work in the tables above.

## Partitions

`raw_message` is partitioned by month of arrival, `reading` by month of start, both in UTC. `db.EnsureMonths` creates missing months, from 1970 to two months ahead. Call it before the transaction that stores the rows.

The service role has rights on the parent tables only, so reading a partition directly is refused. Partitions have the same policies as their parent.

The service has to resolve a token or pairing code before it knows the tenant. It does so only through the functions `authenticate_token`, `redeem_pairing_code` and, for apps, `authenticate_app`. They belong to `vitalsink_identity`, a role without login that can reach nothing but these tables and the ids of tenants. `web_person` turns the exact name of one tenant into its id, for people whom an identity provider has signed in. The functions `tenants_to_summarise`, `tenants_with_retention`, `tenants_with_waiting_messages`, `tenants_with_garmin` and `tenants_for_insights` return those ids.

## Dashboards

Each tenant has a read-only login for Grafana, see [how tenants are kept apart](dashboards.md#how-tenants-are-kept-apart). It sees what is granted to `vitalsink_dashboard`, and a new table is not until its migration says so. The [views for charts](dashboards.md#for-developers) follow the same rules.

`protect()` also leaves numbers (`float8`), JSON, activities and sleep stages out of the planner statistics. A granted table that keeps health values in a column of another type needs `SET STATISTICS 0` for it.

## Rules

- **Repeats** are blocked by a unique key: tenant, source, metric, start, record id.
- **Corrections** retire the older version. A value that changed at the same start is updated in place, and its old value stays only in the original. Retired and deleted rows get `deleted_at` and are not removed. Parts with the same version add to each other, also the keys of `session.details`.
- **Deletions** carry only a record id, so they apply to all sources of a provider. Every version up to the time of the deletion, and every version known by then, stays hidden, even if the data arrives later. A newer version brings the record back.
- **Order**: messages of one tenant are saved one at a time, so two uploads of the same record cannot mix.
- **Invalid items**, such as impossible times, values that are not numbers and unknown sleep stages, are left out and counted. The rest of the message is stored.
- **Types without a metric** are counted in `raw_message.unknown`. Nothing else is stored of them but the original, until a replay with a version that knows them.
- **Repeated originals** are stored again. Only readings are protected from repeats. An [import](backfill.md) looks itself for parts that are there already.
- **Tenants**: every key and foreign key starts with `tenant_id`, so a row cannot point at another tenant. New tables call `protect()` in their migration.
- **Originals** cannot be changed by the service, only their status and parser version.
- **Overlaps** are all stored. The combined views show one source and never add sources up.
- **Days** follow the reading's local time. `offset_minutes` is empty when the source gave none, and the tenant's time zone applies.
- **Retention** is off by default, see [below](#retention).

## Session details

`session.details` is one JSON object. Every field is optional, and a source leaves out what it does not know.

| Field | Content |
|---|---|
| `totals` | Workout: `distance_m`, `energy_kcal`, `avg_hr`, `max_hr`, `elevation_gain_m`. Sleep: `asleep_s`, `deep_s`, `light_s`, `rem_s`, `awake_s` |
| `curve` | Workout: a list of points in the order they were recorded |

A point has `t`, the seconds since the start of the session, and what was measured then:

| Field | Unit |
|---|---|
| `hr` | beats per minute |
| `speed` | m/s |
| `power` | W |
| `cadence` | per minute. Steps of both feet when running, walking or hiking, turns when cycling |
| `lat`, `lon` | degrees, always both or none |
| `alt` | m |

```json
{"totals": {"distance_m": 5000, "avg_hr": 140}, "curve": [{"t": 0, "hr": 120, "speed": 2.5}, {"t": 1, "hr": 121}]}
```

Points are not evenly spaced: some watches record only changes, and pauses leave gaps.

## Summaries

`summary.Rebuild` calculates marked days again, per source, from all readings and sessions that are not deleted. A background job runs it every five minutes.

- Whoever stores or deletes data adds a mark in the same transaction, with `ON CONFLICT DO NOTHING` and no column list. Data that arrives during a rebuild keeps its own mark for the next one.
- Samples and scores have lowest, highest, sum and count, totals have sum and count. For the average of a longer period, divide the sums by the counts.
- Hours start on the full hour in the tenant's time zone. Readings longer than one hour, scores, sleep and workouts only have a day.
- `sleep_duration` is the time asleep on the day the sleep ends, naps included. Time awake is left out. A session without sleep stages counts whole, or with `totals.asleep_s` if the source gives it. `workout_duration` counts on the day the workout starts. Overlapping sessions of one source count once per day.
- `vitalsink summary set` chooses hourly, daily, both or none and marks all days with data, so the next rebuild applies it to the past. Sleep and workouts need daily.
- A day in `expired_day` is never calculated again, and its summaries are frozen.

### A new time zone

`summary.SetTimeZone` changes `tenant.time_zone`. The service has no right to do it any other way. It holds the locks of ingest and of the summaries and does all of this in one transaction:

- Marks every day with figures, and two days before and after it, for the next rebuild. Readings and sessions with `offset_minutes` land on the same day again. Hours follow the new zone for all.
- Closes a day that would reach into a day whose readings were deleted. Calculated from what is left, its figures would be too low. So they are brought up to date in the old zone, frozen, and the day is added to `expired_day` with `has_readings`. Only days with readings without a local time are affected.

Insights notice changed figures by themselves.

## Retention

Only parsed originals and readings are ever deleted, and only for tenants with a row in `retention`. Sessions, summaries, deletion records and insights always stay.

`retention.Run` deletes readings per source, metric and local day, one day per transaction. The database function `expire_readings` checks and deletes:

- The day is older than the period everywhere, also with an offset of 18 hours.
- No mark waits for it. Count and sum of every enabled summary match the readings. If they do not, the day is marked again.
- Nothing about the day changed for 7 days, because an import can bring one day in several messages.
- Every reading is part of a summary. Readings of a metric set to `none` therefore stay, and so do readings longer than an hour if only hourly summaries are on. Otherwise nothing would be left of them.

Then it adds the day to `expired_day`, freezes the summaries and deletes the readings, hidden ones included. It holds the locks of ingest and of the summaries, so nobody can add to the day meanwhile.

`expired_day` stays, even after retention is turned off. Ingest leaves out readings for these days and counts them in `raw_message.expired`. Rebuilds skip them. So late data, corrections, deletions, replays and changed settings do not touch the frozen figures.

Limits:

- A correction or deletion for such a day does not change its figures. If a correction moves a reading to another day, both days count it.
- After a change of the time zone, readings next to a deleted day can fall into it. They stay and are reported. Around a deleted or closed day, some hours can be missing from the daily figures or count on two days.
- A closed day stays closed, also after changing back. Its readings are not deleted by retention.
- If an older version of a record arrives for the first time after its newest version was deleted, and it belongs to another day, it counts as new.

## Changed days

`summary.Rebuild` upserts `(metric, day)` into `changed_day` for every day it calculates, in the same transaction, and `summary.SetOrder` does so for every day of the metric. The column holds `pg_current_xact_id()`. The change cursor of the [read API](read-api.md#staying-in-sync) holds `pg_current_snapshot()` of a pull. The days whose transaction that snapshot did not see, `NOT pg_visible_in_snapshot(changed_xid, snapshot)`, are all that changed since.

Retention deleting readings does not mark a day: its figures stay as they were.

## Combined views

`combined_day` shows the best source per day. `combined_hour` does so per hour, for samples only, because totals picked per hour would mix sources within a day. Both name the source.

The order is set per metric with `vitalsink priority set`. Ranked sources come first. The others follow in this order: live sources before [files with old data](backfill.md), in each group the total that a maker formed over all its devices before single devices, and then the one known longest (lowest id). So a new device or a file changes nothing in the past until it is ranked, unless it brings such a total. A new order applies at once, also to the past.

Example: the phone was added before the watch, and both count steps.

| Day | Phone | Watch | Default order | After ranking the watch first |
|---|---|---|---|---|
| Monday | 4,000 | 5,000 | 4,000, phone | 5,000, watch |
| Tuesday | 3,000 | not worn | 3,000, phone | 3,000, phone |

Monday is never 9,000. Both values stay in `summary`.

Filter the views by `metric` and by `day` or `hour_at`. These filters use the index.
