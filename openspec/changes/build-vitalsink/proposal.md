## Why

Health data is spread over Garmin, Samsung, Google and Apple, and no existing self-hosted tool fits. HealthLog drops older raw readings, Open Wearables needs eight containers and cannot use a personal Garmin key, and neither store app can be proven to match its source. Two open-source phone apps already send to any server the user chooses, so only the receiving side has to be built.

## What Changes

- A new self-hosted service that receives data from HealthLog Sync (Android) and Health Bridge (iPhone), and pulls Garmin with a personal API key.
- Every original message is stored unchanged, then parsed into clean readings, sleep and workouts in PostgreSQL.
- Each source is a separate adapter that is off by default. A generic JSON format lets scripts and other tools send data.
- Hourly and daily summaries, configurable per tenant and metric. Nothing is deleted unless a tenant turns retention on.
- Optional insights calculated locally from the summaries, without changing source data.
- Overlapping devices are all kept. A priority rule picks which one is shown.
- Several tenants share one install, separated by row-level security.
- Our own small web app for daily use and settings, Grafana for deeper charts, nightly encrypted backups, no telemetry.
- Background jobs run on River inside PostgreSQL by default. Temporal can be selected instead for larger installs.
- Optional single sign-on for the dashboards through Kanidm, Authentik or another OpenID Connect provider.

## Capabilities

### New Capabilities

- `tenancy`: tenants, credentials and isolation between them
- `raw-archive`: unchanged originals and replaying them
- `health-data`: readings, sleep and workouts in one format
- `summaries`: hourly and daily summaries, and optional retention
- `insights`: normal ranges, trends, unusual days, workout and sleep figures
- `source-priority`: choosing one source where devices overlap
- `source-adapters`: separate, optional adapters and a generic upload format
- `garmin-sync`: automatic Garmin pull with a personal key
- `android-ingest`: the server side of HealthLog Sync
- `iphone-ingest`: the server side of Health Bridge
- `dashboards`: Grafana access limited to one tenant
- `alerts`: messages to phones and computers when something needs attention
- `web-app`: daily view, devices and settings in the browser
- `single-sign-on`: optional dashboard sign-in through an identity provider
- `operations`: deployment, network exposure and backups

### Modified Capabilities

None. This is a new project.

## Out of Scope

- Changing or publishing the phone apps
- Sign-up pages or billing
- Direct Google Health, Oura, Strava and similar connections
- AI features
- Running the identity provider itself
- Commercial use: Garmin's personal keys are for personal, noncommercial use

## Impact

- Three containers by default: the service, PostgreSQL 19 and Grafana. Target is under 500 MB of RAM when idle, to be measured.
- Needs an always-on machine and a private HTTPS address the phone can reach.
- We depend on two formats we do not control. Recorded sample messages and the raw archive limit the damage when they change.
