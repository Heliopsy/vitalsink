# Sources

Checked in source code and documentation on 2026-12-27. Not tested with real accounts yet.

## First version

| Source | Route | Known gaps |
|---|---|---|
| Samsung Health | Health Connect, then [HealthLog Sync](https://github.com/MBombeck/healthlog-android-sync) | Steps, distance and calories as day totals only. HRV unclear, stress not found. See [Android phone](android.md) |
| Garmin | [Personal API key](garmin.md), hourly pull. Works with a real account. The tests use synthetic data | No sleep stage timeline and no all-day stress curve, unless you add the [file](backfill.md). Keys last up to one year |
| Google and Fitbit on Android | Same as Samsung | Same |
| Apple Health | [Health Bridge](https://github.com/roian6/apple-health-ai-bridge) | Workout summaries only, no cycle or mindfulness. iOS decides when it syncs. See [iPhone](iphone.md) |

Use one app per phone.

Files with old data from Google, Samsung, Apple, Xiaomi, Zepp Life and Garmin: [Old data](backfill.md), which also says [which were tried with real files](backfill.md#what-was-checked).

Scripts and other tools can upload with the [generic format](generic-format.md), tested with synthetic messages only.

## Later

| Source | Plan |
|---|---|
| Google Health directly, manual values | [Second phase](../openspec/changes/add-second-phase/proposal.md) |
| Oura, WHOOP, Polar, Withings, Strava, Ultrahuman, Nightscout | [Cloud providers](../openspec/changes/add-cloud-providers/proposal.md) |

Suunto is not planned: its cloud API is not available for personal use.
