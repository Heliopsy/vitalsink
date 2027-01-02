# vitalsink

<table>
  <tr>
    <th>CI</th>
    <th>Release</th>
    <th>Security</th>
    <th>Community</th>
  </tr>
  <tr>
    <td>
      <a href="https://github.com/Heliopsy/vitalsink/actions/workflows/ci.yml"><img src="https://github.com/Heliopsy/vitalsink/actions/workflows/ci.yml/badge.svg" alt="CI"></a><br>
      <a href="https://github.com/Heliopsy/vitalsink/actions/workflows/release.yml"><img src="https://github.com/Heliopsy/vitalsink/actions/workflows/release.yml/badge.svg" alt="Release"></a><br>
      <a href="https://github.com/Heliopsy/vitalsink/actions/workflows/codeql.yml"><img src="https://github.com/Heliopsy/vitalsink/actions/workflows/codeql.yml/badge.svg" alt="CodeQL"></a>
    </td>
    <td>
      <a href="https://github.com/Heliopsy/vitalsink/releases/latest"><img src="https://img.shields.io/github/v/release/Heliopsy/vitalsink" alt="Latest release"></a><br>
      <a href="docs/install.md#use-the-ready-image"><img src="https://img.shields.io/badge/image-amd64%20%7C%20arm64-blue" alt="Image for amd64 and arm64"></a><br>
      <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/Heliopsy/vitalsink" alt="Go version"></a>
    </td>
    <td>
      <a href="https://scorecard.dev/viewer/?uri=github.com/Heliopsy/vitalsink"><img src="https://api.scorecard.dev/projects/github.com/Heliopsy/vitalsink/badge" alt="OpenSSF Scorecard"></a><br>
      <a href="SECURITY.md"><img src="https://img.shields.io/badge/security-policy-blue" alt="Security policy"></a><br>
      <a href="docs/security.md"><img src="https://img.shields.io/badge/telemetry-none-brightgreen" alt="Private by design: no telemetry"></a>
    </td>
    <td>
      <a href="CONTRIBUTORS.md"><img src="https://img.shields.io/github/contributors/Heliopsy/vitalsink" alt="Contributors"></a><br>
      <a href="CONTRIBUTING.md"><img src="https://img.shields.io/badge/pull%20requests-welcome-brightgreen" alt="Pull requests welcome"></a><br>
      <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-blue" alt="License: AGPL-3.0"></a>
    </td>
  </tr>
</table>

Your health data from every device, on your own server.

vitalsink is a self-hosted service for one household. It collects data from Garmin, Samsung Health, Apple Health and other sources, keeps every original, and shows one clean set of readings, sleep and workouts in your browser.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/today-dark.webp">
  <img src="docs/images/today-light.webp" alt="The page Today: last night's sleep with its stages, resting pulse, heart rate variability, steps and weight, each with what is usual for this person">
</picture>

## Highlights

- **All your devices in one place.** Garmin, Samsung, Pixel and Apple watches, phones, scales, Home Assistant and your own scripts. [Connect](docs/connect.md)
- **It fills itself.** Data arrives in the background, and Garmin also brings its history. No manual exports.
- **Old data too.** Upload an export from Google Takeout, Samsung Health, Apple Health, Xiaomi Mi Fitness, Zepp Life or Garmin. The one of Garmin has your pulse of all years, each sleep stage and Body Battery by the minute, where its live connection gives only the last months. [Bring in old data](docs/backfill.md)
- **Nothing counted twice.** Two watches on one day give one set of steps, not the sum. Each device's own values stay available.
- **See which device differs.** Compare two devices side by side, for any metric. Give each the name you like. [Compare](docs/web-app.md)
- **What is normal for you.** Your own usual range, trends and unusual days, instead of general advice. [Insights](docs/insights.md)
- **Any dates.** Last week, last summer or everything, on every chart.
- **Your routes on a map.** All of them with a timeline, on streets that your own server draws. [Streets](docs/map.md)
- **Your week, your records, your notes.** Last week beside a usual one, all-time records, and "sick" or "travel" marked in the charts. [Web app](docs/web-app.md)
- **Your own goals.** Sleep, steps, active minutes, workouts and weight, with any watch, and suggestions from your own data. Without reminders. [Goals](docs/web-app.md#goals)
- **It says when something stops.** A message on your phone when a device goes silent, without any health values in it.
- **Share a card.** Turn a run, a night or your week into a picture, with your nickname only if you want. Nothing gets published by itself.
- **Yours to take away.** Every original is kept as it came. One click downloads all of it, with a guide to the files.
- **Private.** Runs on your server, without telemetry or an account with us. Everyone in the household sees only their own data. [Privacy](#privacy)

> **What has been tested.** Garmin works with a real account, and files of Garmin, Samsung, Xiaomi and Zepp Life have been read from one person each. Most of the rest has been tested with synthetic data only, so expect surprises.

## What is in it

| Part | More |
|---|---|
| Web app: today, heart, sleep, activity, body, week, all time, map, goals, notes, compare, devices | [Web app](docs/web-app.md) |
| Garmin: hourly sync and import of the history, with a personal key | [Garmin](docs/garmin.md) |
| Android, including Samsung Health, through the open source app HealthLog Sync | [Android](docs/android.md) |
| iPhone and Apple Watch, through the open source app Health Bridge | [iPhone](docs/iphone.md) |
| Past years from Google Takeout, Samsung Health, Apple Health, Xiaomi, Zepp Life and Garmin, as a file | [Old data](docs/backfill.md) |
| Home Assistant: walking pads, treadmills, scales and other sensors | [Integration](https://github.com/Heliopsy/vitalsink-homeassistant) |
| Your own scripts and devices | [Generic format](docs/generic-format.md) |
| Normal ranges, trends, unusual days, training load, sleep regularity | [Insights](docs/insights.md) |
| Read-only API for apps you choose, with a token per app and changes since the last pull | [Read API](docs/read-api.md) |
| Grafana with ready dashboards, separate for each person | [Dashboards](docs/dashboards.md) |
| Encrypted nightly backups, with a tested restore | [Backups](docs/backup.md) |
| Optional: sign-in with Kanidm, Authentik and others | [Web app](docs/web-sso.md), [Grafana](docs/single-sign-on.md) |
| Optional: Temporal instead of the built-in job queue | [Job engine](docs/job-engine.md) |

## Screenshots

All with invented data.

| Sleep | Activity |
|---|---|
| ![Sleep stages of one night, time asleep and bed times of 30 days](docs/images/sleep.webp) | ![Calendar with the training days of the last 30 days](docs/images/activity.webp) |

| Map of your routes | Your week |
|---|---|
| ![Fifty invented routes around Sofia on a map with streets](docs/images/map.webp) | ![Time asleep and steps of the last full week, beside a usual one](docs/images/week.webp) |

| Goals | All time |
|---|---|
| ![Goals for sleep, steps, workouts and weight, with the days that reached them](docs/images/goals.webp) | ![Totals since the first day, and the records](docs/images/all-time.webp) |

| Connect a device | On a phone | In the dark |
|---|---|---|
| ![Choice of phones, watches and other things to connect](docs/images/connect.webp) | ![Today on a phone](docs/images/phone-light.webp) | ![Sleep on a phone in dark mode](docs/images/phone-dark.webp) |

## How it fits together

![Garmin, phones and scripts send data to vitalsink on your server. It keeps every original, tidies it and shows one value where devices overlap. PostgreSQL stores it, Grafana and an encrypted backup read from there, and you see it in your browser.](docs/images/overview.svg)

- Data arrives by itself. A file is only needed for [the years before](docs/backfill.md).
- Originals are kept. Deleting old data is opt-in.
- When devices overlap, all are stored and one is shown.

## Try it

Needs Linux, rootless Podman with Docker Compose, `just` and `openssl`. Details are in [Install](docs/install.md).

```sh
git clone https://github.com/heliopsy/vitalsink.git
cd vitalsink
just up
just admin tenant add --time-zone Europe/Berlin anna
just admin web password anna
```

Then open `http://127.0.0.1:8080` and sign in as `anna`. To look around with invented data first, see [Demo data](docs/development.md#demo-data).

There is also a [ready image](docs/install.md#use-the-ready-image) for amd64 and arm64: `ghcr.io/heliopsy/vitalsink`.

## Privacy

No telemetry, no account with us, no cloud of ours. The running service contacts only Garmin, if you add a key, and what you configure yourself, such as an identity provider.

The limits:

- Whoever runs the server can read everyone's data.
- Readings are not encrypted inside the database, so encrypt the disk.
- The phone apps are separate projects with their own code.

More in [Security](docs/security.md).

## Read more

- [Documentation](docs/README.md)
- [The plan](openspec/changes/build-vitalsink/proposal.md) and [its tasks](openspec/changes/build-vitalsink/tasks.md)
- [Roadmap](ROADMAP.md) and [changelog](CHANGELOG.md)
- [Something is wrong](docs/troubleshooting.md) and [how to update](docs/upgrading.md)
- [Contributing](CONTRIBUTING.md), [contributors](CONTRIBUTORS.md), [code of conduct](CODE_OF_CONDUCT.md) and [reporting a security problem](SECURITY.md)

vitalsink is not a medical device and gives no medical advice. It is not affiliated with any company named here.

vitalsink is an open source product of [Heliopsy](https://heliopsy.cc). Copyright (C) 2026-2027 thereisnotime and [contributors](CONTRIBUTORS.md), under the [GNU Affero General Public License, version 3](LICENSE): use, change and share it freely, but who lets others use a changed version, also over a network, must offer them its source. Versions up to 0.19.0 are under the MIT license, see [why it changed](docs/adr/0005-agpl.md).

The typeface Inter in the web app is under the [SIL Open Font License](internal/web/static/inter-OFL.txt). The optional street map is drawn by [MapLibre GL JS](internal/web/static/maplibre-gl-LICENSE.txt) and [pmtiles](internal/web/static/pmtiles-LICENSE.txt). The names of cities are from [GeoNames](https://www.geonames.org) ([CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)).
