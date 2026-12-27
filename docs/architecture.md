# Architecture

A styled version is in [architecture/index.html](architecture/index.html). Open it with `just diagram`.

```mermaid
flowchart LR
  A[Android: HealthLog Sync] --> P[Private HTTPS]
  I[iPhone: Health Bridge] --> P
  P --> V
  G[Garmin Connect] -->|hourly pull| V
  subgraph host[Your machine]
    V[vitalsink service] --> D[(PostgreSQL)]
    D --> F[Grafana]
    D --> B[Encrypted backup]
  end
  F --> W[Browser]
  S[Kanidm or Authentik, optional] -.-> F
```

| Part | Job |
|---|---|
| vitalsink service | Receives uploads, pulls Garmin, parses, summarises. One Go binary |
| PostgreSQL | Originals, clean data, summaries, job queue |
| Grafana | Dashboards, one organization per tenant |

## Path of a message

1. An adapter checks the credential.
2. The original is saved.
3. It is parsed into readings, sleep and workouts.
4. Affected days are marked, and a job rebuilds their summaries.
5. Views pick the best source.
6. Insights are calculated from the result.

If step 3 fails, the original is still there and can be parsed again.

## Growing

Run more copies of the service, then separate API and job copies, then a larger PostgreSQL. Temporal can replace the built-in job engine, see [ADR 3](adr/0003-job-engine.md).
