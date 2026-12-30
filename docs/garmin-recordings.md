# What is in Garmin's recordings

Garmin's [export file](backfill.md) has the original recordings of the watch in the FIT format. Garmin describes only a part of them in public. This page lists what vitalsink found out about the rest, for anybody who wants to read their own data.

**How:** the same file also has lists in JSON with names for their values. Each unknown field was compared with each named value of the same time or day, over about 500 days of one person and one kind of watch. A field is in these tables only if it agreed with a named value every time, unless its row says otherwise. Other watches may differ.

Times count seconds from the end of 1989 in UTC. "Local" means the same count, but for the local clock.

## Types of files

The numbers are in the field `type` of `file_id`. The names in quotes are those that [Gadgetbridge](https://codeberg.org/Freeyourgadget/Gadgetbridge) uses.

| Type | Holds | vitalsink |
|---|---|---|
| 32 | The day: pulse, stress, breathing, oxygen, Body Battery | Reads it |
| 41, "changelog" | Changes of settings and devices | Keeps it |
| 44, "metrics" | Scores that the watch calculated, see below | Keeps it, and reads the same values from the lists |
| 49, "sleep" | A night with its stages, or a nap | Reads the nights. Naps come from the list |
| 68, "HRV status" | HRV of a night, every five minutes | Reads it |
| 79, "sleep disruption" | How disturbed the breathing was in a night | Keeps it |

## The day (type 32)

| Message | Field | Meaning |
|---|---|---|
| 227 `stress_level` | 3 | Body Battery, 0 to 100, once a minute. Its extremes are those that Garmin shows on about 19 of 20 days |

Messages 24, 233, 279 and 408 are still unknown. 233 has four bytes every minute.

## The night (type 49)

| Message | Field | Meaning |
|---|---|---|
| 21 `event` | 3 | The start or the end of the night in local time |
| 275 `sleep_level` | 253 | The **end** of the stage, not its start. Only then do the sums of the stages agree with Garmin's |
| 346 `sleep_assessment` | all | The parts of the sleep score, as Garmin describes them |
| 382 | 1 | Number of restless moments |
| 412 | 0, 2 | Start and end of a nap, for most naps |
| 521 | 1, 3, 5 | Sleep score, start, end |
| 521 | 8, 9 | Average blood oxygen and breathing rate, times 100 |

The recordings had 76 sleeps that are missing in Garmin's own list, nearly all of them on days for which the list has none.

## Scores (type 44)

| Message | Field | Meaning |
|---|---|---|
| 232 | 2, 11 | Training status, and the phrase about it, as codes |
| 281 | 0, 1 | Time of the acclimation to altitude and to heat |
| 281 | 4, 5 | Acclimation to altitude, now and before |
| 281 | 7, 8 | Trend of heat and of altitude, as codes |
| 281 | 11, 13 | Altitude, now and before |
| 284, 357 | 0, 2 | Recovery time in minutes |
| 330 | 1, 2, 3 | Time, sleep score, local time |
| 339 | 1, 2, 3, 4 | Possible race times over 5 km, 10 km, half marathon and marathon, in seconds |
| 369 | 0, 1 | Training readiness, and its level as a code |
| 369 | 4, 7, 22 | Sleep score, recovery time in minutes, load of the last days |
| 369 | 5, 8, 10, 12, 14, 16 | Share of sleep, recovery, load, stress, HRV and earlier sleep in the readiness, in percent |
| 369 | 6, 9, 11, 13, 15, 17 | The word for each of these, as a code |
| 369 | 18, 19, 20 | Whether the sleep counts, why it was calculated, local time |
| 378 | 0, 3, 4 | Load ratio in percent, load of the last days, load of the last weeks |
| 378 | 1, 2 | The word for the ratio and the phrase about it, as codes |
| 378 | 5 | Load ratio, times 10 |
| 384 | 2, 20, 23, 25 | Sleep score, and its parts for length, recovery and quality |
| 384 | 9, 11, 24 | Start, end, minutes awake |
| 402 | 5 | Phrase about the hill score, as a code |
| 403 | 0, 2 | Endurance score, and the phrase about it as a code |

Unknown: 294, 356, 404, 410, and the other fields of the messages above. No value of the lists agreed with them.

## Breathing in the night (type 79)

| Message | Field | Meaning |
|---|---|---|
| 471 | 0 | How disturbed the breathing was, as a code: the same word that Garmin shows |
| 470 | 0 | Probably the same for a part of the night. Nothing to compare it with |

vitalsink does not show it, because it could be mistaken for a diagnosis.
