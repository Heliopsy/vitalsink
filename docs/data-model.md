# Data model

| Table | Content |
|---|---|
| `tenant`, `credential` | People and their device tokens |
| `pairing_code` | One-time codes, hashed |
| `source` | One provider, device and app |
| `metric` | Name, unit and kind: sample, total or score |
| `raw_message` | Originals, compressed by PostgreSQL, with adapter, message kind and device for replay |
| `reading` | One value with time, source and unit |
| `session`, `session_stage` | Sleep and workouts. Route and workout curve are in `session.details` |
| `summary` | Hourly and daily figures per source. `hour_at` is empty for the whole day |
| `insight` | Calculated patterns with a formula version |
| `dirty_period` | Days per source and metric that need new summaries |
| `metric_setting`, `source_priority` | Settings per tenant |

The tables exist. Nothing fills the health tables yet. The full design is in the [build plan](../openspec/changes/build-vitalsink/design.md).

## Partitions

`raw_message` is partitioned by month of arrival, `reading` by month of start, both in UTC. `db.EnsureMonths` creates missing months, from 1970 to two months ahead. Call it before the transaction that stores the rows.

The service role has rights on the parent tables only, so reading a partition directly is refused. Partitions have the same policies as their parent.

The service has to resolve a token or pairing code before it knows the tenant. It does so only through the functions `authenticate_token` and `redeem_pairing_code`. They belong to `vitalsink_identity`, a role without login that can reach nothing but these two tables.

## Rules

- **Repeats** are blocked by a unique key: tenant, source, metric, start, record id.
- **Corrections** retire the older version. A value that changed at the same start is updated in place, and its old value stays only in the original. Retired and deleted rows get `deleted_at` and are not removed.
- **Tenants**: every key and foreign key starts with `tenant_id`, so a row cannot point at another tenant. New tables call `protect()` in their migration.
- **Originals** cannot be changed by the service, only their status and parser version.
- **Overlaps** are all stored. One source is shown per day for totals and per hour for samples. Sources are never added up.
- **Days** follow the reading's local time. `offset_minutes` is empty when the source gave none, and the tenant's time zone applies.
- **Retention** is off. When it is on, summaries are frozen before readings go.
