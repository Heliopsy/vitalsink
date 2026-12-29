## Context

One person or household, a few devices each. Expected volume is about 0.3 to 0.5 million heart rate rows per person per year at one reading every one or two minutes. Per-second data all day would be 31.5 million.

What was checked in source on 2026-12-27, but not yet run:

- **HealthLog Sync** (Apache-2.0) uses `GET /api/version` and `/api/health-connect/{pair,state,batch}`. The `state` answer sets the date from which heart rate is sent as single readings, so our server can ask for all of it. Steps, distance and calories only come as day totals. The app refuses plain HTTP.
- **Health Bridge** (Apache-2.0) uses `/health`, `/v1/capabilities`, `/v1/pairing/redeem` and `/v1/batches`, with a published JSON schema. Times are UTC, without a local offset. Workouts are summaries only.
- **Garmin Personal API**: a key buys a 24-hour token. No sleep stage timeline and no all-day stress curve. Limits are not published; a fork of Open Wearables was throttled at full speed and now sends one request per second.

## Goals / Non-Goals

**Goals:** keep every original, survive corrections and format changes, isolate tenants in the database itself, stay small.

**Non-Goals:** customers, high availability, medical advice, a polished health app.

## Decisions

### 1. Plain PostgreSQL 19
It holds readings, sleep, workouts, users and originals with one backup, and handles corrections in a transaction. InfluxDB would still need a second database for everything that is not a number. TimescaleDB stays an upgrade path from hundreds of millions of rows, after testing it with row-level security.

### 2. One Go service
One static binary holds the HTTP API, the background jobs and the command line. It needs little memory, ships in a very small image and has few dependencies to keep patched. Python would allow direct reuse of the fork's Garmin code, but that is a small client and easy to write in Go. The fork stays a reference for paths and rate limits, and its MIT notice is kept for anything ported from it. No Redis and no separate queue server.

### 3. Store first, parse second
A message is committed to `raw_message` before parsing. A parser error leaves it marked `failed` and it can be replayed. The Android app needs a result per item, so parsing happens within the request, in a second transaction. If storing or parsing hits a temporary fault, the answer is 5xx and the app retries.

### 4. Tables

| Table | Content | Key points |
|---|---|---|
| `tenant`, `credential` | Tenants, hashed upload tokens, encrypted Garmin keys | Expiry and revocation |
| `source` | Tenant, provider, device, app | One row per real source |
| `metric` | Name, unit, kind: sample, total or score | Shared catalogue |
| `raw_message` | Compressed body, SHA-256, received time, parser version, status | Partitioned by month |
| `reading` | Tenant, source, metric, start, end, value, local offset, record id, record version, deleted at | Partitioned by month of start |
| `session`, `session_stage` | Sleep and workouts, sleep stages | Route and workout curve kept with the session |
| `summary` | Tenant, source, metric, hour or day, avg, min, max, sum, count, frozen | Per source |
| `dirty_period` | Days to summarise again | Filled in the same transaction as the readings |
| `metric_setting`, `source_priority` | Settings per tenant | Defaults apply without a row |

Unique key on `reading`: tenant, source, metric, start, record id. It contains the partition column, as PostgreSQL requires. A second index on tenant, source and record id serves deletions, which carry only an id.

### 5. Corrections
Health Connect can split one record over several batches, so replacing all rows on each batch would lose data. Rows carry the record's modified time. A newer version retires the older rows; the same version only adds. Retired and deleted rows are marked, not removed.

### 6. Isolation
- The service uses a database role that owns nothing and cannot bypass row-level security. The tenant is set per transaction. A missing tenant returns no rows.
- Roles get rights on parent tables only. Policies on a parent do not protect a partition that is queried directly.
- Views use `security_invoker`, otherwise they would run with the owner's rights.
- Token lookup happens before the tenant is known, so it goes through one narrow function.
- Grafana users can write SQL and could change a session setting. Each tenant therefore gets a read-only login, and the policy derives the tenant from the login name.

### 7. Summaries
Stored per source, so changing priority needs no rebuild. Days follow the reading's local offset, or the tenant's time zone when the source gives none. A River job rebuilds dirty days every few minutes. Averages of day summaries are never averaged again: longer periods use sum and count. When retention deletes readings, their summaries are frozen so that a late message cannot overwrite a full day with a partial one. The day itself is remembered, so later readings for it are left out and counted. A day is deleted only when its summaries match the readings and nothing changed for a week. Readings without any summary are kept, because nothing would be left of them.

### 8. Overlaps
One source wins per metric: per day for totals, per hour for samples. Sources are never added together. Health Connect day totals may already contain Garmin steps, so they count as one combined source.

### 9. Secrets
Garmin keys are encrypted with AES-256-GCM using a key file outside the database. Upload tokens are stored as hashes. Health readings are not encrypted by us, so the host disk should be. Logs contain counts and ids, never values, tokens or keys.

### 10. Phone apps
- Android: build a chosen, reviewed commit and sign it with the user's own key.
- iPhone: use the App Store build, or build it on a Mac. Without a Mac it cannot be proven to match the source.
- We write the server side from the Apache-licensed clients. HealthLog's server code is under a noncommercial license and is not copied.

### 11. Optional single sign-on
People sign in to Grafana and to our web app, so both are OpenID Connect clients. Kanidm and Authentik both speak the standard, so no provider-specific code is needed. PKCE is always on. Provider groups map to Grafana organizations, unmapped users are refused, and automatic assignment to a default organization is off. The provider never grants server administrator rights, and one local administrator remains for emergencies.

Phone uploads and the Garmin key do not use single sign-on: the apps support only their own pairing tokens. Disabling a person at the provider therefore does not stop their phone. Its credential has to be revoked too, and the setup guide says so.

### 12. Job engine: River by default, Temporal optional
River is a Go job queue that stores its jobs in PostgreSQL. It gives retries, schedules and protection against running a job twice, and adds no container. It is the default and is built first.

Temporal can be selected by configuration for larger installs. It needs its own server and database, which the operator provides; our compose file does not include them.

To keep both possible at low cost:
- Jobs are plain Go functions that can be repeated safely. The engine only decides when to start them. A small interface covers starting, scheduling and reporting status, and nothing engine-specific is used outside it.
- Pending work and progress live in our own tables (`dirty_period`, sync positions, message status), not in the engine. Regular jobs look there for work, so a crash or a change of engine loses nothing.
- Each job is one Temporal activity in a minimal workflow. We do not build multi-step workflows, because River could not run them.
- Exactly one engine is active. Job arguments hold ids only, never health values or keys.
- The same tests run against both engines.

Temporal does not raise the limit of PostgreSQL, which is likely to be reached first. Growth starts with more copies of the service, which River also supports.

### 13. Source adapters
An adapter checks the credential, stores the original and turns it into common readings and sessions. Everything after that is shared. Order: the first phone's app, then the generic format, then others when somebody needs them. Only one app should read the same phone, since two would store everything twice.

### 14. Insights
Insights read the best-source view and summaries, plus workout curves, and write to their own `insight` table with a formula version. They run as jobs after summaries change. Formulas use published, simple statistics and are documented. Weather and other outside data are left out, because they would reveal the person's location.

### 15. Web app
Added after the first plan, because Grafana shows charts but cannot pair a phone, and is made for large screens.
- Part of the service, on the same port. Pages are Go templates with charts drawn as SVG on the server, plus a little script of our own. No JavaScript framework, no build step, nothing from other hosts. A strict content security policy enforces the last point.
- The service keeps its limited database role. A person changes their own settings under the same row-level security that protects their data, so the operator role is not needed in a process that answers the network.
- Managing people crosses tenants. It uses database functions that check the session of an administrator themselves.
- One login per tenant. Its name is the tenant name.
- An administrator can set a new password for somebody and could then sign in as them. The operator of the server can read everything anyway. The other sessions of that person end, so it is noticed.

### 16. Look of the web app

- Rounded cards without borders on a cool grey ground, dark blue-grey at night. Colour appears only where data is: a light tint, an icon and the marks of a chart.
- One sentence under the name of each page says what matters. The numbers are the largest thing on it, charts come third.
- vitalsink has its own mark and accent colour, because a teal square with a white line already belongs to another product of Heliopsy. The mark is two streams that flow into one, which together are a V and a heart, on a tile from pink to violet. The files are in `docs/brand/`. The colours of the four areas stay, and always come with an icon and a name.
- Tables stay for everybody who cannot use a chart, but behind one small control per card.
- One typeface, Inter, so that every device shows the same. It is part of the program (70 KB, Latin, Greek and Cyrillic, SIL Open Font License) and never comes from another host.
- No libraries, except the one that draws the optional [street map](../../../docs/map.md). The only service worker shows messages. It has no `fetch` handler and no cache, because a worker with them could keep health data on the phone. A test fails if one appears.

### 17. Region and format

- Every page writes dates, times and values through one type that belongs to the visitor. Stored values, exports and Grafana stay metric.
- The time zone stays with the tenant, because it decides what a day is. A change marks all days with figures and lets the normal rebuild do the work, instead of moving figures.
- A day that would mix with one whose readings were deleted is closed with the figures it has. Showing one day in the old zone is better than a day that lacks some hours and does not say so.

### 18. Download of all data

- Written straight to the browser from one read-only snapshot, under the same row-level security as the pages. The service writes no file, because that would be a second copy of health data to protect and delete. PostgreSQL may sort in temporary files inside its own data directory, as for any query.
- The size is not known in advance, so a failure can only be shown by breaking off the connection. The table of contents of a ZIP is at its end, so a cut file does not open.
- A download keeps a database connection for as long as it runs. So there is one per person and two in total.
- Not encrypted: a password on a ZIP is weak or not supported everywhere. The page says so.

### 19. Sync history

- Built from the stored messages. Two things were missing there: what a message held, now counted when it is parsed, and fetches that brought nothing, now one small row each for 90 days.
- One entry per day, source and result. A list of single messages would be hundreds of lines a day for a phone.
- One failed message is read again while the person waits. All of them go back to the state of a new message, and the job that already reads messages left waiting does the work.
- Starting a job early is a request to the job engine, which knows how to avoid a second run. Deleting old data cannot be started: its time is the last chance to take a wrong setting back.

### 20. Published image

- GitHub builds it from a tag and signs its origin as that workflow, so there is no signing key to keep or lose.
- The compiler runs on the machine that builds and writes the program for the other processor. Nothing is emulated.
- The version tag of an image is never moved. `latest` follows the newest version, and nothing in this repository uses it.

### 21. Nickname and shared pictures

- The nickname is for the person's own pages and pictures only. Everything that identifies somebody keeps the user name, so a nickname cannot be used to pose as another person.
- Pictures are made on the server in Go, so that they look the same on every device and work without JavaScript. The page would otherwise need a canvas, and browsers draw that differently. They are made for each request and never stored.
- What is drawn is one plain structure. It has no field for the user name, a device or the server, so none of them can slip in.
- Charts are drawn from the same figures as on the page. A new chart can be shared without more code.
- Sharing goes through the share sheet of the browser, with the file and nothing else. A public link was ruled out: it would put health data on an address that anybody can open.
- The route loses at least 400 m at each end, more on long ones, and every other part near these places. North stays up, because a turned route is no longer the person's own. Somebody who knows the area could recognise it, so the page says that.
- Go cannot read the font of the pages. Two fixed weights of it are stored for the pictures. They have no emoji, so these are left out. A nickname in a script that the font lacks cannot be shown, and the page says so.
- `golang.org/x/image` reads the font and fills shapes. It is by the Go authors, under the BSD license, and makes no network calls.

## Risks / Trade-offs

- **An app changes its format** → recorded sample messages in tests, unknown fields kept in the archive, app version pinned on Android.
- **HealthLog Sync checks the server version** → we state the version we imitate and test each app update before installing it.
- **Garmin throttles or changes a path** → one request per second, waiting after 429, resumable history import.
- **One shared database** → a mistake in a policy affects all tenants, so isolation tests run in CI.
- **Lost key file** → Garmin keys must be entered again. Health data stays readable.
- **Raw archive grows** → compressed, size shown per tenant, retention available.

## Migration Plan

Nothing to migrate. Rollback means stopping the containers; the phone and Garmin keep their own data. Schema migrations only go forward, with a backup before each.

## Open Questions

1. Which phone comes first? That app's section is built first; the other can wait.
2. Which machine is always on, and is Tailscale acceptable?
3. Who are the tenants? The plan assumes family and friends.
4. Are day totals for steps enough? If not, HC Webhook without its feedback tool is the alternative.
