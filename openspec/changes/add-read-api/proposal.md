## Why

People want their data in other programs they choose: a health records app, a spreadsheet, their own scripts. Today the only ways out are the web app, Grafana and a full download. A program that wants to stay up to date would have to download everything again each time.

## What Changes

- A person creates an app token in the web app, under Settings. It has a name, the scope `read` and an optional end. It is shown once, stored as a hash, listed with its last use and can be revoked.
- Read-only endpoints under `/api/v1/read/`: metrics, daily figures, readings, sleep and workouts, and insights. All answers are JSON, from the combined view that the web app shows, with stable ids.
- Readings can be pulled in pages and then kept in sync: a change cursor returns what changed since the last pull, corrections and deletions included.
- Requests per token are rate limited.

This was item 3 of `add-second-phase` and moves here, because it is built first. Limiting a token to some metrics is left for later: the first token has one scope, `read`, for all data of the person.

## Capabilities

### New Capabilities

- `read-api`: app tokens and the read-only API

### Modified Capabilities

None.

## Impact

- New tables `app_token` and `changed_day`. The summary job and the order of sources write to `changed_day`.
- A new section in Settings.
- No new outbound host. Programs call vitalsink, never the other way round.
- Whoever holds a token can read all health data of that person until it ends or is revoked. The documentation says so.
