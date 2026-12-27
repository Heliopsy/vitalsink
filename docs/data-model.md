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
| `dirty_period` | Days per source and metric that need new summaries |
| `metric_setting`, `source_priority` | Settings per tenant |
| `job_state` | Last success and last error of each background job |

`internal/ingest` stores messages, readings and sessions. No adapter uses it yet, so the health tables stay empty. The full design is in the [build plan](../openspec/changes/build-vitalsink/design.md).

The schema `river` belongs to the job engine and holds its queue. Jobs have no arguments, so it contains only job names, times and error messages. Lost queue entries are no problem: jobs find their work in the tables above.

## Partitions

`raw_message` is partitioned by month of arrival, `reading` by month of start, both in UTC. `db.EnsureMonths` creates missing months, from 1970 to two months ahead. Call it before the transaction that stores the rows.

The service role has rights on the parent tables only, so reading a partition directly is refused. Partitions have the same policies as their parent.

The service has to resolve a token or pairing code before it knows the tenant. It does so only through the functions `authenticate_token` and `redeem_pairing_code`. They belong to `vitalsink_identity`, a role without login that can reach nothing but these two tables.

## Rules

- **Repeats** are blocked by a unique key: tenant, source, metric, start, record id.
- **Corrections** retire the older version. A value that changed at the same start is updated in place, and its old value stays only in the original. Retired and deleted rows get `deleted_at` and are not removed.
- **Deletions** carry only a record id, so they apply to all sources of a provider. Every version up to the time of the deletion, and every version known by then, stays hidden, even if the data arrives later. A newer version brings the record back.
- **Order**: messages of one tenant are saved one at a time, so two uploads of the same record cannot mix.
- **Invalid items**, such as impossible times, values that are not numbers and unknown sleep stages, are left out and counted. The rest of the message is stored.
- **Repeated originals** are stored again. Only readings are protected from repeats.
- **Tenants**: every key and foreign key starts with `tenant_id`, so a row cannot point at another tenant. New tables call `protect()` in their migration.
- **Originals** cannot be changed by the service, only their status and parser version.
- **Overlaps** are all stored. One source is shown per day for totals and per hour for samples. Sources are never added up.
- **Days** follow the reading's local time. `offset_minutes` is empty when the source gave none, and the tenant's time zone applies.
- **Retention** is off. When it is on, summaries are frozen before readings go.
