# Job engine

Background jobs run on River, a queue inside our PostgreSQL. It is the default and needs nothing else. Stay with it unless you have a reason not to.

Temporal is an option. It needs its own server and database, which you run yourself. Why both exist: [ADR 3](adr/0003-job-engine.md).

## When Temporal is worth it

- You already run Temporal and want to see and control all jobs in one place.
- That is the only good reason today. It does not make jobs faster or safer.

It does not help with growth. Jobs spend their time in PostgreSQL, so PostgreSQL is likely to be the limit first, with either engine. This was not measured. Start with more copies of the service, which works with River too, then give PostgreSQL more memory and faster disks.

## Setup

Tested with Temporal server 1.33.0, as part of its development server 1.11.0, and with synthetic data only. TLS and the API key were only tested against a small stand-in, not against Temporal Cloud or a secured cluster.

1. Create a namespace that nothing else uses. Two installs in one namespace would run each other's jobs.
   ```sh
   temporal operator namespace create --retention 24h vitalsink
   ```
2. Put this into `.env` and run `just up`. For a server on the same machine, the containers use the name `host.containers.internal`.
   ```sh
   VITALSINK_JOB_ENGINE=temporal
   VITALSINK_TEMPORAL_ADDRESS=temporal.example.org:7233
   VITALSINK_TEMPORAL_NAMESPACE=vitalsink
   ```
3. Check with `just admin status`. After a minute each job shows a success.

| Setting | Meaning |
|---|---|
| `VITALSINK_JOB_ENGINE` | `river` (default) or `temporal`. Anything else stops the start |
| `VITALSINK_TEMPORAL_ADDRESS` | `host:port`, required |
| `VITALSINK_TEMPORAL_NAMESPACE` | Default `default` |
| `VITALSINK_TEMPORAL_CA` | Certificate of the authority that signed the server's certificate. Without it, the public ones count |
| `VITALSINK_TEMPORAL_CERT`, `VITALSINK_TEMPORAL_KEY` | Client certificate and its key |
| `VITALSINK_TEMPORAL_API_KEY` | API key |

The last four hold the PEM text or the key itself. Append `_FILE` to name a file instead. Any of them turns on TLS. Without them the connection is not encrypted, so use that on one machine or inside a private network only. For a server with a public certificate and no other login, set `VITALSINK_TEMPORAL_CA_FILE=/etc/ssl/certs/ca-certificates.crt`. The files are read at the start, so restart the service after renewing them.

In containers, the files are secrets. The service and the `status` command both need them. Put them into `secrets/` and create `compose.override.yaml`:

```yaml
x-temporal: &temporal
  environment:
    VITALSINK_TEMPORAL_API_KEY_FILE: /run/secrets/temporal_api_key
  secrets: [temporal_api_key]
services:
  vitalsink: *temporal
  admin: *temporal
secrets:
  temporal_api_key: {file: secrets/temporal_api_key}
```

The Temporal server looks for new versions on the internet by itself. Set `TEMPORAL_VERSION_CHECK_DISABLED=1` for the server to stop that.

## What Temporal sees

Job names, intervals, times and three fixed texts, such as `failed, see the log of vitalsink`. No health values, tokens, keys, error messages or host names. The real error is in the log of the service.

## How it behaves

- Each job is a schedule named `vitalsink-<job>`. On start, the service creates or updates them, starts each job once and deletes the schedules of jobs that no longer exist.
- A failed job is tried again after 5 seconds, then after longer and longer times, at most its interval or one hour.
- After a quick restart, the first run of a job can come about 3 seconds later than usual. That happens when Temporal had just given the stopping service a step to do, and has to wait before it gives it to the new one.
- When a copy of the service dies, its jobs start again after about 25 seconds.
- A lock in PostgreSQL makes sure that a job never runs twice at once, whatever Temporal decides.
- While Temporal is unreachable, uploads are stored as usual, but jobs wait. `status` says so and names the reason, and the log says it too. The service keeps trying, so jobs go on up to a minute after Temporal is back.
- A schedule that you paused in Temporal stays paused, but the job still runs once at each start of the service.
- If the Temporal server lost its data, restart vitalsink to create the schedules again.

## Switching

1. `just down`
2. Change `VITALSINK_JOB_ENGINE` in `.env`.
3. `just up`

Nothing has to be moved. Jobs find their unfinished work in our own tables, and work that was interrupted is done again without storing anything twice. This is tested in both directions.

What the old engine leaves behind does no harm. River keeps at most one waiting entry per job. Temporal keeps its schedules, with one or two waiting runs per job at most. If you do not plan to go back, delete the namespace with `temporal operator namespace delete vitalsink`.

## Cost for everyone

The Temporal client is part of the one binary, also for those who use River. Measured on 2026-12-28 on Linux x86-64, without any data:

| | Before | River | Temporal |
|---|---|---|---|
| Binary | 13.8 MB | 29.8 MB | same file |
| Memory after start, total | 15 MB | 28 MB | 38 MB |
| Memory after start, without the program file | 4 MB | 7 MB | 15 MB |
| Go modules in the binary | 18 | 39 | same file |

With River selected, none of this code connects anywhere.
