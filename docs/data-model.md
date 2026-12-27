# Data model

| Table | Content |
|---|---|
| `tenant`, `credential` | People and their device tokens |
| `pairing_code` | One-time codes, hashed |
| `source` | One provider, device and app |
| `metric` | Name, unit and kind: sample, total or score |
| `raw_message` | Originals, compressed by PostgreSQL, with adapter, message kind and device for replay. Also what the last parsing left out: unknown types and the number of rejected items |
| `reading` | One value with time, source and unit |
| `session`, `session_stage` | Sleep and workouts. Route and workout curve are in `session.details` |
| `deleted_record` | Record ids a source reported as deleted, also those never seen |
| `summary` | Hourly and daily figures per source. `hour_at` is empty for the whole day |
| `insight` | Calculated patterns with a formula version |
| `dirty_period` | Days per source and metric that need new summaries, one mark per storing transaction |
| `metric_setting`, `source_priority` | Settings per tenant |
| `combined_day`, `combined_hour` | Views that show one source |
| `job_state` | Last success and last error of each background job |

`internal/ingest` stores messages, readings and sessions. No adapter uses it yet, so the health tables stay empty. The full design is in the [build plan](../openspec/changes/build-vitalsink/design.md).

The schema `river` belongs to the job engine and holds its queue. Jobs have no arguments, so it contains only job names, times and error messages. Lost queue entries are no problem: jobs find their work in the tables above.

## Partitions

`raw_message` is partitioned by month of arrival, `reading` by month of start, both in UTC. `db.EnsureMonths` creates missing months, from 1970 to two months ahead. Call it before the transaction that stores the rows.

The service role has rights on the parent tables only, so reading a partition directly is refused. Partitions have the same policies as their parent.

The service has to resolve a token or pairing code before it knows the tenant. It does so only through the functions `authenticate_token` and `redeem_pairing_code`. They belong to `vitalsink_identity`, a role without login that can reach nothing but these two tables and the tenant ids in `dirty_period`. The function `tenants_to_summarise` returns those ids.

## Rules

- **Repeats** are blocked by a unique key: tenant, source, metric, start, record id.
- **Corrections** retire the older version. A value that changed at the same start is updated in place, and its old value stays only in the original. Retired and deleted rows get `deleted_at` and are not removed.
- **Deletions** carry only a record id, so they apply to all sources of a provider. Every version up to the time of the deletion, and every version known by then, stays hidden, even if the data arrives later. A newer version brings the record back.
- **Order**: messages of one tenant are saved one at a time, so two uploads of the same record cannot mix.
- **Invalid items**, such as impossible times, values that are not numbers and unknown sleep stages, are left out and counted. The rest of the message is stored.
- **Repeated originals** are stored again. Only readings are protected from repeats.
- **Tenants**: every key and foreign key starts with `tenant_id`, so a row cannot point at another tenant. New tables call `protect()` in their migration.
- **Originals** cannot be changed by the service, only their status and parser version.
- **Overlaps** are all stored. The combined views show one source and never add sources up.
- **Days** follow the reading's local time. `offset_minutes` is empty when the source gave none, and the tenant's time zone applies.
- **Retention** is off. When it is on, summaries are frozen before readings go.

## Summaries

`summary.Rebuild` calculates marked days again, per source, from all readings and sessions that are not deleted. A background job runs it every five minutes.

- Whoever stores or deletes data adds a mark in the same transaction, with `ON CONFLICT DO NOTHING` and no column list. Data that arrives during a rebuild keeps its own mark for the next one.
- Samples and scores have lowest, highest, sum and count, totals have sum and count. For the average of a longer period, divide the sums by the counts.
- Hours start on the full hour in the tenant's time zone. Readings longer than one hour, scores, sleep and workouts only have a day.
- `sleep_duration` is the time asleep on the day the sleep ends, naps included. Time awake is left out. A session without sleep stages counts whole. `workout_duration` counts on the day the workout starts. Overlapping sessions of one source count once per day.
- `vitalsink summary set` chooses hourly, daily, both or none and marks all days with data, so the next rebuild applies it to the past. Sleep and workouts need daily.
- A day with a frozen summary is never calculated again.

## Combined views

`combined_day` shows the best source per day. `combined_hour` does so per hour, for samples only, because totals picked per hour would mix sources within a day. Both name the source.

The order is set per metric with `vitalsink priority set`. Ranked sources come first, then the others, the one known longest (lowest id) first. So a new device changes nothing in the past until it is ranked. A new order applies at once, also to the past.

Example: the phone was added before the watch, and both count steps.

| Day | Phone | Watch | Default order | After ranking the watch first |
|---|---|---|---|---|
| Monday | 4,000 | 5,000 | 4,000, phone | 5,000, watch |
| Tuesday | 3,000 | not worn | 3,000, phone | 3,000, phone |

Monday is never 9,000. Both values stay in `summary`.

Filter the views by `metric` and by `day` or `hour_at`. These filters use the index.
