# Architecture

This is the whole plan. Today the service, PostgreSQL and an empty Grafana run. Dashed arrows do not exist yet.

`just diagram` shows a [more detailed page](architecture/index.html) at `http://127.0.0.1:8765`.

```mermaid
flowchart LR
  A[Android: HealthLog Sync] -.-> P[Private HTTPS]
  I[iPhone: Health Bridge] -.-> P
  P -.-> V
  G[Garmin Connect] -->|hourly pull| V
  subgraph host[Your machine]
    V[vitalsink service] --> D[(PostgreSQL)]
    D -.-> F[Grafana]
    D -.-> B[Encrypted backup]
  end
  F -.-> W[Browser]
  S[Kanidm or Authentik, optional] -.-> F
```

| Part | Job |
|---|---|
| vitalsink service | Receives uploads, pulls Garmin, parses, summarises. One Go binary |
| PostgreSQL | Originals, clean data, summaries, job queue |
| Grafana | Dashboards, one organization per tenant |

## Path of a message

Steps 2 to 5 work today, and Garmin data is fetched by a job. Upload adapters and insights are planned.

1. An adapter checks the credential.
2. The original is saved.
3. It is parsed into readings, sleep and workouts.
4. Affected days are marked, and a job rebuilds their summaries.
5. Views pick the best source.
6. Insights are calculated from the result.

If step 3 fails, the original is still there and can be parsed again.

## Growing

Run more copies of the service, then separate API and job copies, then a larger PostgreSQL. Temporal can replace the built-in job engine, see [ADR 3](adr/0003-job-engine.md).
