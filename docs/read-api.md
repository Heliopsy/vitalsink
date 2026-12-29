# Read API

Another program that a person chooses can read that person's data: a health records app, a spreadsheet script, a home dashboard. It only reads. Tested with synthetic data only.

Any program can use it. vitalsink never calls the program, the program asks.

## Tokens

The person creates a token in the [web app](web-app.md#settings): **Settings**, **Connected apps**, **Create a token**. It needs a name, so the person knows later whom it was given to, and an end: none, 30, 90 or 365 days.

- The token is shown once, as `vsr_` and 26 characters. vitalsink stores only its SHA-256 hash.
- The list in Settings shows when each token was created, last used (to the minute) and ends. **Revoke** stops it at once, and nothing brings it back.
- Scope `read`: everything of this one person, nothing of anybody else. It cannot upload, change settings or delete. A token of a phone or script cannot read.
- Up to 20 tokens of one person can work at the same time.

Send it as a bearer token:

```sh
curl -H "Authorization: Bearer $TOKEN" https://health.example.net/api/v1/read/metrics
```

Use HTTPS when the program runs on another machine, see [Private network](network.md). Whoever holds the token can read all health data of the person until it ends or is revoked.

## Conventions

- All addresses start with `/api/v1/read/` and answer `GET` with JSON.
- Times are UTC in RFC 3339, such as `2026-11-02T06:00:00Z`. `offset_minutes` is the local time the source gave, in minutes east of UTC, or `null` if it gave none. Then the person's time zone applies, which `metrics` names.
- Days are local days of the person, `YYYY-MM-DD`. A night belongs to the day it ends, a workout to the day it starts. `from` and `to` both count.
- Values are in the unit of their metric, which is always given. The units are metric: see the list in [Generic format](generic-format.md#readings).
- Every item has an `id` that stays the same, so a program can store items by it and replace them when they come again.
- Unknown parameters are refused, so that a typing error is noticed.
- Answers are never cached (`Cache-Control: no-store`).

### Errors

```json
{"error": "bad_request", "message": "from must not be after to"}
```

| Status | `error` | Meaning | Try again? |
|---|---|---|---|
| 400 | `bad_request` | A parameter is missing or wrong. `message` says which | After fixing it |
| 401 | `unauthorized` | Token missing, wrong, ended or revoked, or a device token | With a new token |
| 404 | `not_found` | No such address | No |
| 405 | `method_not_allowed` | Only `GET` | No |
| 410 | `cursor_expired` | The change cursor comes from another database or a later state of it, for example after a restore | Pull everything again |
| 429 | `rate_limited` | Too many requests | After `Retry-After` seconds |
| 503 | `unavailable` | Temporary fault | After `Retry-After` seconds |

### Rate limit

Per token: 60 requests at once, then one per second. Each copy of the service counts on its own. Pages of 1,000 to 5,000 readings keep a full pull well within this.

## Metrics

`GET /api/v1/read/metrics`

The metrics that have daily figures, with the first and last day and the number of days.

```json
{
  "time_zone": "Europe/Berlin",
  "metrics": [
    {"name": "heart_rate", "unit": "bpm", "kind": "sample", "first_day": "2025-03-01", "last_day": "2026-12-28", "days": 668},
    {"name": "steps", "unit": "count", "kind": "total", "first_day": "2025-03-01", "last_day": "2026-12-28", "days": 670}
  ]
}
```

`kind` is `sample` (measured at moments), `total` (counted over a period) or `score` (a verdict of a device per day). See [Data model](data-model.md).

## Daily figures

`GET /api/v1/read/days?from=2026-11-01&to=2026-11-30&metrics=steps,heart_rate`

| Parameter | |
|---|---|
| `from`, `to` | Required. At most 3,700 days |
| `metrics` | Optional, names separated by commas. Without it, all |

One figure per metric and day, from the source the web app shows for that day. Two devices on one day give one figure, never the sum. Ordered by day, then metric.

```json
{
  "days": [
    {
      "id": "heart_rate:2026-11-02", "metric": "heart_rate", "day": "2026-11-02", "unit": "bpm", "kind": "sample",
      "value": 68.4, "aggregate": "mean", "min": 51, "max": 142, "count": 720,
      "source": {"id": 3, "provider": "garmin", "device": "Forerunner", "app": ""}
    },
    {
      "id": "steps:2026-11-02", "metric": "steps", "day": "2026-11-02", "unit": "count", "kind": "total",
      "value": 8412, "aggregate": "sum", "min": null, "max": null, "count": 96,
      "source": {"id": 3, "provider": "garmin", "device": "Forerunner", "app": ""}
    }
  ]
}
```

- `aggregate` is `sum` for totals and `mean` for samples and scores. `min` and `max` are `null` for totals.
- `count` is the number of readings or sessions behind the figure.
- `sleep_duration` and `workout_duration` come from sessions, in minutes.

## Readings

`GET /api/v1/read/readings?from=2026-11-01&to=2026-11-30&metrics=heart_rate&limit=1000`

| Parameter | |
|---|---|
| `from`, `to` | Required for a full pull. Any range: pages keep each answer small |
| `metrics` | Optional, as above |
| `limit` | Readings per page, 1 to 5,000. Default 1,000 |
| `cursor` | `next_cursor` of the previous page |
| `changed_since` | Instead of `from` and `to`: see [Staying in sync](#staying-in-sync) |

The single values of the source that the daily figures show, for each metric and day. Readings of other sources on that day are left out, and so are deleted and corrected versions. Ordered by start, metric, source and record.

```json
{
  "readings": [
    {
      "id": "4f1c0b6a9d2e7f3058a1c4e6b8d0f2a3", "metric": "heart_rate", "unit": "bpm",
      "start": "2026-11-02T06:00:00Z", "end": "2026-11-02T06:00:00Z", "offset_minutes": 60,
      "day": "2026-11-02", "value": 54, "source_id": 3
    }
  ],
  "next_cursor": "eyJxIjoiOTA1ZjQ4...",
  "change_cursor": "eyJzIjoiNzcyNDUx..."
}
```

- `id` is made of source, metric, start and record. A value that a source corrects at the same start keeps its id.
- `end` equals `start` for a value measured at a moment.
- `next_cursor` is `null` on the last page. A cursor belongs to its question: with other `from`, `to` or `metrics` it is refused. `limit` may change between pages.
- `change_cursor` is the same on every page of one pull. Keep the one of the last page.
- Metrics whose daily figures are turned off (`vitalsink summary set ... none`) have no daily figure to choose a source, and so no readings here.

## Staying in sync

1. Pull everything once with `from` and `to`, following `next_cursor`. Keep `change_cursor`.
2. Later, ask `GET /api/v1/read/readings?changed_since=<change_cursor>`, again following `next_cursor` until it is `null`. Keep the new `change_cursor`.

```json
{
  "readings": [
    {"id": "4f1c0b6a9d2e7f3058a1c4e6b8d0f2a3", "metric": "heart_rate", "unit": "bpm", "start": "2026-11-02T06:00:00Z",
     "end": "2026-11-02T06:00:00Z", "offset_minutes": 60, "day": "2026-11-02", "value": 55, "source_id": 3}
  ],
  "days": [{"metric": "heart_rate", "day": "2026-11-02"}],
  "deleted": ["9a3e5c7b1d0f2e4a6c8b0d1f3e5a7c9b"],
  "next_cursor": null,
  "change_cursor": "eyJzIjoiNzcyNDUx..."
}
```

- `days` are the metrics and days whose combined view changed. For each, `readings` holds everything it shows now. Replace what you have for that metric and day with them.
- `deleted` lists the ids of every other reading of these days: deleted and corrected versions, and readings of sources that are no longer shown. A program that does not track days can simply drop these ids.
- This covers new data, corrections, deletions, late data, a new order of sources in Settings and a new time zone.
- A day comes again only when its combined view was calculated again. That can happen without any visible difference, for example after a late reading of a source that is not shown. It never misses one.
- Changes show after the next summary run, which is every 5 minutes.
- Days are never split across pages, so a page can hold more than `limit` readings when one day has more.
- `changed_since` cannot be combined with `from` and `to`. `metrics` works as before.
- **410 `cursor_expired`**: the database was restored or moved and counts its changes anew. Start again with step 1.
- Retention that deletes old readings on the server is not a change. The figures of those days stay, and so may the program's copy.

## Sleep and workouts

`GET /api/v1/read/sessions?from=2026-11-01&to=2026-11-30&kind=sleep`

| Parameter | |
|---|---|
| `from`, `to` | Required. At most 366 days, or 31 with `include=curve` |
| `kind` | Optional, `sleep` or `workout`. Without it, both |
| `include` | Optional, `curve`: the curve of workouts and the stages of nights |

All sessions of all sources, ordered by start. If several sources recorded the same night or workout, sharing more than half of the shorter one, only one has `"shown": true`, the one the web app shows: a heart rate curve wins, then the source shown for the day, then the longer one.

```json
{
  "sessions": [
    {
      "id": "812", "kind": "sleep", "start": "2026-11-01T22:04:00Z", "end": "2026-11-02T05:41:00Z", "offset_minutes": 60,
      "day": "2026-11-02", "shown": true, "source": {"id": 3, "provider": "garmin", "device": "Forerunner", "app": ""},
      "totals": {"asleep_s": 25320}, "stage_minutes": {"awake": 35, "deep": 80, "light": 251, "rem": 91}
    },
    {
      "id": "815", "kind": "workout", "activity": "running", "start": "2026-11-02T17:00:00Z", "end": "2026-11-02T17:31:10Z",
      "offset_minutes": 60, "day": "2026-11-02", "shown": true, "source": {"id": 3, "provider": "garmin", "device": "Forerunner", "app": ""},
      "totals": {"distance_m": 5020, "energy_kcal": 352, "avg_hr": 148, "max_hr": 171}
    }
  ]
}
```

- A workout without a heart rate curve can show the pulse of another device in the web app. Here it has only what its own source sent.
- `totals` holds what the source gave, see [session details](data-model.md#session-details). Units are in the name: `_m` metres, `_s` seconds, `_kcal`, `_hr` beats per minute.
- `stage_minutes` are the minutes per sleep stage, for nights only.
- With `include=curve`, a workout has `curve`, the points as stored ([fields and units](data-model.md#session-details)), and a night has `stages`: `[{"stage": "deep", "start": "...", "end": "..."}]`. Curves can include the route.

## Insights

`GET /api/v1/read/insights?from=2026-11-01&to=2026-11-30&names=unusual_days`

| Parameter | |
|---|---|
| `from`, `to` | Required. At most 3,700 days |
| `names` | Optional, names separated by commas, such as `unusual_days,trend` |

What vitalsink calculated, as in [Insights](insights.md). `result` is as stored, and differs by name.

```json
{
  "insights": [
    {
      "id": "unusual_days:resting_heart_rate:2026-11-14", "name": "unusual_days", "subject": "resting_heart_rate",
      "day": "2026-11-14", "formula_version": 1,
      "result": {"value": 63, "median": 52, "score": 4.2, "direction": "high", "days": 90, "window": 90}
    }
  ]
}
```

| Name | Subject | `result` |
|---|---|---|
| `unusual_days` | Metric | `value`, `median`, `score` (modified z-score), `direction` (`high` or `low`), `days` and `window` of the comparison. Or `missing_days` while there is too little data |
| `normal_range` | Metric | Median and range of usual days |
| `trend` | Metric | Direction and change per week |
| `workout_zones` | Session id | Minutes per heart rate zone and the load |
| `training_load` | `week` | Load of the week. `max_heart_rate` with `missing_setting` while the maximum heart rate is not set |
| `sleep_regularity` | `sleep` | Sleep Regularity Index |
| `sleep_target` | `sleep` | Difference to the target |
| `links` | Pair of metrics as `first/second` | Correlation and p-value |

Insights that the person turned off are not there. A changed formula raises `formula_version`.

## Privacy

- Each request runs as the token's person under [row-level security](security.md#programs-that-read), in a read-only transaction.
- Logs name the address and errors, never tokens, query strings or values.
- vitalsink does not contact the program and sends nothing anywhere by itself.
- What a program has read stays with it. Revoking the token does not take it back.
