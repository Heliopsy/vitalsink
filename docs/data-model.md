# Data model

| Table | Content |
|---|---|
| `tenant`, `credential` | People and their device tokens |
| `source` | One provider, device and app |
| `metric` | Name, unit and kind: sample, total or score |
| `raw_message` | Originals, compressed |
| `reading` | One value with time, source and unit |
| `session`, `session_stage` | Sleep and workouts |
| `summary` | Hourly and daily figures per source |
| `insight` | Calculated patterns with a formula version |
| `dirty_period` | Days that need new summaries |
| `metric_setting`, `source_priority` | Settings per tenant |

`raw_message` and `reading` are partitioned by month. The full design is in the [build plan](../openspec/changes/build-vitalsink/design.md).

## Rules

- **Repeats** are blocked by a unique key: tenant, source, metric, start, record id.
- **Corrections** retire the older version. Deleted rows are marked, not removed.
- **Overlaps** are all stored. One source is shown per day for totals and per hour for samples. Sources are never added up.
- **Days** follow the reading's local time.
- **Retention** is off. When it is on, summaries are frozen before readings go.
