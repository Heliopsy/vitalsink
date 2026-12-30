# Generic upload format

For scripts and tools that no other adapter covers. Tested with synthetic messages only.

The address is off by default. Turn it on in `.env` and run `just up` again. Several adapters are separated by commas:

```
VITALSINK_ADAPTERS=generic
```

## First upload

The [web app](web-app.md) has ready commands for Linux, macOS and Windows, under **Devices**, **Connect something**, **Your own script**. By hand:

Create a pairing code and exchange it for a token. The code works once, the token until you revoke the device:

```sh
just admin pair anna generic "Kitchen scale"
curl http://127.0.0.1:8080/v1/generic/pair -d '{"code": "ABCDE-FGHJK-LMNPQ"}'
```

The answer holds `token` and `max_bytes`, the size limit for one message. Keep the token out of scripts and repositories, for example in a file that only you can read.

Then upload:

```sh
curl http://127.0.0.1:8080/v1/generic/upload -H "Authorization: Bearer $TOKEN" -d '{
  "format": "vitalsink-generic-1",
  "source": "Kitchen scale",
  "readings": [{"metric": "weight", "value": 71.4, "unit": "kg", "start": "2026-06-01T07:00:00+02:00"}]
}'
```

Over a network, use HTTPS only. Otherwise others can read the token and the data.

## Message

| Field | Content |
|---|---|
| `format` | Always `vitalsink-generic-1`. An incompatible change gets another number |
| `source` | Name of the device or script, 1 to 60 characters, no `/` |
| `readings` | Up to 500 values |
| `sleep` | Up to 100 nights or naps |
| `workouts` | Up to 100 workouts |
| `deletions` | Up to 500 records to hide |

Only `format` and `source` are required. The exact rules are in the [JSON Schema](generic-format.schema.json).

**The source name decides what belongs together.** Two devices can share a token if they use two names. A device that is paired again continues its data under the old name. Two scripts with the same name count as one source, even with two tokens.

A full example:

```json
{
  "format": "vitalsink-generic-1",
  "source": "My watch",
  "readings": [
    {"metric": "heart_rate", "value": 62, "unit": "bpm", "start": "2026-06-01T08:00:00+02:00"},
    {"metric": "steps", "value": 840, "unit": "count", "start": "2026-06-01T08:00:00+02:00", "end": "2026-06-01T09:00:00+02:00"},
    {"id": "bp-17", "metric": "blood_pressure_systolic", "value": 118, "unit": "mmHg", "start": "2026-06-01T08:05:00+02:00"},
    {"id": "bp-17", "metric": "blood_pressure_diastolic", "value": 76, "unit": "mmHg", "start": "2026-06-01T08:05:00+02:00"}
  ],
  "sleep": [
    {
      "id": "night-1",
      "updated": "2026-06-01T06:45:00+02:00",
      "start": "2026-05-31T23:10:00+02:00",
      "end": "2026-06-01T06:40:00+02:00",
      "stages": [
        {"stage": "light", "start": "2026-05-31T23:10:00+02:00", "end": "2026-06-01T01:00:00+02:00"},
        {"stage": "deep", "start": "2026-06-01T01:00:00+02:00", "end": "2026-06-01T02:30:00+02:00"},
        {"stage": "rem", "start": "2026-06-01T02:30:00+02:00", "end": "2026-06-01T06:40:00+02:00"}
      ]
    }
  ],
  "workouts": [
    {
      "id": "run-1",
      "activity": "running",
      "start": "2026-06-01T18:00:00+02:00",
      "end": "2026-06-01T18:30:00+02:00",
      "details": {
        "totals": {"distance_m": 5000, "energy_kcal": 350, "avg_hr": 148, "max_hr": 171, "elevation_gain_m": 24},
        "curve": [
          {"t": 0, "hr": 95, "speed": 2.4, "cadence": 160, "lat": 0.001, "lon": 0.001, "alt": 12},
          {"t": 10, "hr": 104, "speed": 2.8, "power": 240}
        ]
      }
    }
  ]
}
```

### Readings

| Units | Metrics |
|---|---|
| `bpm` | `heart_rate`, `resting_heart_rate` |
| `ms`, `s` | `hrv_rmssd`, `hrv_sdnn`, `hrv_week`, `hrv_range_low`, `hrv_range_high` |
| `breaths/min` | `respiratory_rate` |
| `%`, `fraction` | `oxygen_saturation`, `body_fat`, `body_water`, `heat_acclimation` |
| `degC`, `degF`, `K` | `body_temperature`, `skin_temperature_change` |
| `mmHg`, `kPa` | `blood_pressure_systolic`, `blood_pressure_diastolic` |
| `mmol/L`, `mg/dL` | `blood_glucose` |
| `mL/kg/min` | `vo2_max` (running and walking), `vo2_max_cycling`, `vo2_max_rowing` |
| `years` | `fitness_age` |
| `kg/m2` | `bmi` |
| `points` | `stress`, `body_battery`, `sleep_score`, `readiness_score`, `training_load`, `endurance_score`, `body_battery_highest`, `body_battery_lowest`, `body_battery_wake` |
| `kg`, `g`, `lb`, `st` | `weight`, `lean_mass`, `muscle_mass`, `bone_mass` |
| `m`, `km`, `cm`, `mm`, `mi`, `yd`, `ft`, `in` | `height`, `distance` |
| `count` | `steps`, `floors`, `step_goal` |
| `kcal`, `kJ`, `J` | `active_energy`, `resting_energy`, `total_energy` |
| `min`, `h`, `s`, `ms` | `moderate_activity`, `vigorous_activity`, `sedentary_time`, `stress_rest`, `stress_low`, `stress_medium`, `stress_high`, `sleep_need`, `intensity_goal` (for a week), `recovery_time`, `race_time_5k`, `race_time_10k`, `race_time_half_marathon`, `race_time_marathon` |
| `mL`, `L`, `fl_oz_us` | `hydration` |

- A value measured at a moment needs only `start`. For a total, such as steps, give the period with `end`.
- Totals of one metric are added up. Never send both the total of a day and shorter periods of the same day.
- Do not send how long sleep or a workout took. vitalsink calculates that.

### Times

Times need an offset, which decides the day they belong to. `+02:00` means that local time. `Z` means that you do not know the local time, so the time zone of the person applies. Use `+00:00` if local time really was UTC.

Sleep belongs to the day it ends, a workout to the day it starts.

### Sleep and workouts

- Stages are `light`, `deep`, `rem`, `sleeping` (asleep, kind unknown), `awake`, `awake_in_bed`, `out_of_bed`, `in_bed` and `unknown`. They stand in order and do not overlap. Only the first four count as sleep. Without stages, the whole night counts.
- `activity` is a short name such as `running` or `strength_training`.
- In `details.curve`, `t` is seconds since the start and rises. `speed` is in metres per second, `power` in watts, `alt` in metres. All but `t` are optional.

## Repeat, correct, delete

Sending the same message again is safe and changes nothing.

Each record has an `id`. Without one, vitalsink uses the metric and start in UTC, for example `weight@2026-06-01T05:00:00Z`, and only the start for sleep and workouts. So to correct a value, send it again with the same start. If a start may change, give an `id` of your own.

- Ids count per source and type. A reading and a workout may both be `1`.
- Readings with the same `id` are one record, like the blood pressure above. Always send them together, because a newer version replaces the whole record.
- The message that arrives last wins. If messages can arrive in the wrong order, set `updated` to the time of the change, and the newest one wins.

A deletion names type and id:

```json
{
  "format": "vitalsink-generic-1",
  "source": "Kitchen scale",
  "deletions": [{"type": "reading", "id": "weight@2026-06-01T05:00:00Z"}]
}
```

If the record is sent again later, it comes back, unless `updated` is older than the deletion.

## Limits and answers

- A message has at most 4 MiB, also after decompression. Send `Content-Encoding: gzip` with compressed bodies.
- With an `Idempotency-Key` header, a repeated message gets the first answer again for 30 days. It is optional.

| Status | Meaning | Send again? |
|---|---|---|
| 200 | Stored | No |
| 400 | Broken compression or `Idempotency-Key` | After fixing it |
| 401 | Token or code not accepted | With a new pairing |
| 404 | The adapter is off | After turning it on |
| 409 | `Idempotency-Key` was used for another message | With a new key |
| 413 | Too large, `max_bytes` is the limit | In parts |
| 422 | The message breaks the format | After fixing it |
| 503 | Temporary fault | Yes, later |

The answer to a stored message counts what was left out: `rejected` for impossible values, `unknown` for unknown types, `expired` for days that [retention](operating.md#deleting-old-data) has deleted.

A message with an error is refused as a whole. The answer names the first error, never the value:

```json
{"error":"is not a known metric","position":"readings[3].metric"}
```

vitalsink keeps the original of a refused message, `just admin status` counts it as failed, and the [download](web-app.md#settings) of the person has it. A metric that is not in the list above is refused on purpose, so that a typing error is noticed.

## Example script

Uploads a weight given on the command line. The token stays in a file with one line, `Authorization: Bearer <token>`.

```sh
#!/bin/sh
# Usage: weight.sh <kilograms>
set -eu
url="${VITALSINK_URL:-http://127.0.0.1:8080}"
header_file="${VITALSINK_HEADER_FILE:-$HOME/.config/vitalsink-header}"
# Adds the colon that is missing in the offset: +0200 becomes +02:00
now="$(date +%Y-%m-%dT%H:%M:%S%z | sed 's/..$/:&/')"

curl --silent --show-error --fail-with-body --retry 3 \
    -H "@$header_file" --data-binary @- "$url/v1/generic/upload" <<EOF
{
  "format": "vitalsink-generic-1",
  "source": "Kitchen scale",
  "readings": [{"metric": "weight", "value": $1, "unit": "kg", "start": "$now"}]
}
EOF
```

## Demo data

`just demo` fills a new tenant named `demo` with 120 days of invented data through this format, to try dashboards with. It needs a running installation with the adapter turned on, and Go.
