## Why

Many wearables only share data through their maker's cloud. People who own one should be able to add it without changing the rest of vitalsink.

## Status

Proposal only. Not scheduled. Each provider needs its own design, a real account to test with and a fresh check of the provider's terms.

## What Changes

- One shared OAuth connection flow, used by a separate adapter per provider.
- The person running vitalsink registers their own developer app. No shared app and no relay.
- Scheduled pulls first. Webhooks are optional, because they need a public address.

| Provider | Main data | Access | Order |
|---|---|---|---|
| Oura | Sleep, readiness, heart rate, SpO2, workouts | OAuth app. Reads are refused when a required membership lapses | 1 |
| WHOOP | Sleep, recovery, cycles, workouts | OAuth app, 10 members without approval | 1 |
| Polar | Workouts, sleep, activity, nightly recharge, SpO2 | OAuth app, license agreement | 1 |
| Withings | Weight, body composition, blood pressure, sleep, activity | OAuth app. Free plan leaves out sleep score, overnight HRV, VO2 max and ECG | 1 |
| Strava | Activities only | Developer needs a subscription, 10 athletes. Terms limit display and AI use | 2 |
| Ultrahuman | Sleep, HRV, heart rate | OAuth app, partner access | 2 |
| Nightscout | Glucose | Own server, no vendor account | 2 |
| Coros, Wahoo, Hevy | Workouts | Not checked | Later |
| Suunto | Workouts, sleep | **Excluded:** cloud API is not granted for personal use | None |

### Traps to design for

Read in the source of Open Wearables (`e0c0885a`) and HealthLog (`78f9410`) on 2026-12-27. Nothing was copied, and nothing was tested with a real account.

- **Oura:** new apps get codes from a different token server than the documented one. A 401 can mean a missing scope instead of a dead token. A 403 means the membership lapsed, so reconnecting does not help.
- **WHOOP:** access tokens last one hour. Each refresh invalidates the previous access and refresh token. Without the `offline` scope there is no refresh token.
- **Polar:** tokens do not expire and there is no refresh token. The person must be registered with the app once before any read.
- **Withings:** one data type outside the plan makes the whole request fail with status 277, so types must be split.
- **Strava:** refresh tokens rotate. Calories need one extra request per activity, which counts against the rate limit.

Access rules change often. Confirm them with the provider before starting work.

## Capabilities

### New Capabilities

- `cloud-providers`: connecting provider accounts and pulling their data

### Modified Capabilities

None.

## Impact

- Depends on `build-vitalsink`, mainly source adapters, corrections and source priority.
- New secrets: client secrets and refresh tokens, stored encrypted like the Garmin key.
- Strava data must be kept out of AI access and hidden from other tenants.
