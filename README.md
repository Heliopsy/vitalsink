# vitalsink

[![CI](https://github.com/thereisnotime/vitalsink/actions/workflows/ci.yml/badge.svg)](https://github.com/thereisnotime/vitalsink/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

Your health data from every device, on your own server.

vitalsink is a self-hosted service for one household. It will collect data from Garmin, Samsung Health, Apple Health and other sources, keep every original, and show one clean set of readings, sleep and workouts in Grafana.

> **Early.** The core works, but no source is connected yet, so it cannot collect or show your data.

| Part | Status |
|---|---|
| Database that keeps people apart, pairing codes, operator commands | Works |
| Storing originals, cleaning, corrections, summaries, best source per day | Works, waits for a source |
| Optional deletion of old data, off by default | Works |
| Garmin, Android and iPhone | Planned |
| Dashboards, single sign-on, encrypted backups | Planned |
| Insights: normal ranges, trends, unusual days | Planned |

## How it fits together

Dashed arrows do not exist yet.

```mermaid
flowchart LR
  P[Phone apps] -.-> V
  G[Garmin] -.-> V
  subgraph server[Your server]
    V[vitalsink] --> D[(PostgreSQL)]
    D -.-> F[Grafana]
    D -.-> B[Encrypted backup]
  end
  F -.-> W[Your browser]
```

- Data arrives by itself, without manual exports.
- Originals are kept. Deleting old data is opt-in.
- When devices overlap, all are stored and one is shown.

## Try it

Needs Linux, rootless Podman with Docker Compose, `just` and `openssl`. Details are in [Install](docs/install.md).

```sh
git clone https://github.com/thereisnotime/vitalsink.git
cd vitalsink
just up
just admin tenant add anna
just admin status
```

## Privacy

No telemetry, no account with us, no cloud of ours. The running service contacts nobody today. Later it will contact Garmin and what you configure yourself, such as a backup target.

The limits:

- Whoever runs the server can read everyone's data.
- Readings are not encrypted inside the database, so encrypt the disk.
- The phone apps are separate projects with their own code.

More in [Security](docs/security.md).

## Read more

- [Documentation](docs/README.md)
- [The plan](openspec/changes/build-vitalsink/proposal.md) and [its tasks](openspec/changes/build-vitalsink/tasks.md)
- Ideas for later: [second phase](openspec/changes/add-second-phase/proposal.md), [Oura, WHOOP, Polar, Withings, Strava](openspec/changes/add-cloud-providers/proposal.md), [health records](openspec/changes/add-health-records/proposal.md)
- [Contributing](CONTRIBUTING.md) and [reporting a security problem](SECURITY.md)

vitalsink is not a medical device and gives no medical advice. It is not affiliated with any company named here.

[MIT license](LICENSE)
