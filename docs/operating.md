# Operating

Most daily tasks are in the [web app](web-app.md). The commands here do the same and more. With the [container setup](install.md), run them through `just admin`:

```sh
just admin tenant add --time-zone Europe/Berlin anna
just admin pair anna healthlog-sync "Anna's phone"
just admin status
```

Without containers, run `vitalsink migrate` first, with `VITALSINK_MIGRATE_URL`. The commands below use `VITALSINK_ADMIN_URL`, a database URL for the role `vitalsink_admin`. Append `_FILE` to either name to read the value from a file.

| Command | Effect |
|---|---|
| `tenant add [--time-zone <zone>] <name>` | Adds a person. The zone is a name like `Europe/Berlin`, default `UTC` |
| `tenant list` | Shows names and time zones |
| `tenant export <name>` | Prints all data of a person, see [Export](#export) |
| `tenant delete [--confirm <name>] <name>` | Deletes a tenant with all devices and data |
| `pair [--url <https address>] <tenant> <adapter> <label>` | Prints a pairing code. With the address, also a link and a QR code for the [Android](android.md) or [iPhone app](iphone.md#pair) |
| `device list` | Shows all devices with their ids |
| `device revoke <id>` | Blocks a device for good. Pair it again to undo |
| `status` | Shows tenants, devices, the messages of each adapter, the background jobs and the last [backup](backup.md), and warns if it is too old |
| `import <tenant> <file>` | Reads a file with [old data](backfill.md#by-command), also one that is too large for the browser |
| `replay <tenant>` | Parses stored messages again |
| `summary show <tenant>` | Shows which summaries each metric gets |
| `summary set <tenant> <metric> hourly\|daily\|both\|none` | Changes them, also for existing days |
| `priority show <tenant> <metric>` | Shows the sources with their ids, best first |
| `priority set <tenant> <metric> <source>,<source>...\|default` | Changes which source is shown, see [combined views](data-model.md#combined-views) |
| `insights show <tenant>` | Shows which [insights](insights.md) are on, and their settings |
| `insights set <tenant> <insight> on\|off` | Off removes the results at once |
| `insights set <tenant> sleep-target <hours>\|default` | Default is 7 hours |
| `insights set <tenant> max-heart-rate <bpm>\|unset` | Needed for heart rate zones and training load |
| `retention show <tenant>` | Shows the periods and what is due now |
| `retention set <tenant> [--originals <days>\|off] [--readings <days>\|off]` | Changes them, see [deleting old data](#deleting-old-data) |
| `dashboards password <tenant>` | Sets a new Grafana password and shows it once, see [Dashboards](dashboards.md) |
| `dashboards sync` | Creates or repairs the dashboards of all tenants |
| `garmin connect <tenant>` | Enters or replaces a Garmin key, see [Garmin](garmin.md) |
| `garmin disconnect <tenant>` | Forgets the key. The data stays |
| `garmin reload <tenant> <day> [<last day>]` | Asks Garmin to bring back the [pulse of older days](garmin.md#pulse-of-older-days) |
| `web password <tenant>` | Sets and prints a new password for the [web app](web-app.md) |
| `web admin <tenant> on\|off` | Decides who may add people there |
| `help`, `version` | Work without a database |

## Pairing

Adapters are `healthlog-sync`, `health-bridge` and `generic`. The label is for you, for example `"Anna's phone"`.

A code works once, for 20 minutes, and locks after five wrong attempts. It is shown only once and is not written to the container log. If it is lost or locked, create another one.

## Messages

`status` lists per tenant and adapter the last message, how many are stored, waiting or failed, the number of rejected items, readings that came too late and the size of the originals. Too late means that [retention](#deleting-old-data) had already deleted the readings of that day. Types that vitalsink has no metric for are listed by name. That is no error: their originals are kept. A message waits when the service stopped or the database failed before it was parsed. A job parses it after 15 minutes.

`replay` parses stored messages again. After an update that reads more from Garmin, `read-old-again` does this by itself. Repeating a replay is safe. For failed messages, people have a button in the [web app](web-app.md#sync-history).

```sh
just admin replay anna --status failed
just admin replay anna --adapter healthlog-sync --from 2026-01-01 --to 2026-02-01
```

Statuses are `stored` for waiting messages, `parsed` and `failed`. Times are about arrival, in UTC. `--from` is included, `--to` is not.

`replay` also needs `VITALSINK_DATABASE_URL`, for the role `vitalsink_app`. The operator role can read everything but cannot write readings.

A replay adds and updates values. If an older parser stored a value under a wrong time or metric, that row stays, unless the source has sent a newer version of the record.

## Export

```sh
just admin tenant export anna > anna.jsonl
```

One JSON object per line with `kind` and `data`: the person, devices, sources, originals, readings, sleep and workouts with their stages, summaries and insights. Originals are in `body_base64`, exactly as they arrived. Tokens and the Garmin key are left out. The last line has the kind `end`. If it is missing, the file is not complete.

The file is not encrypted. Keep it in a safe place, or delete it after use.

Each person can download the same data, with spreadsheets and the originals as files, in the [web app](web-app.md#settings).

## Deleting a tenant

The command asks you to type the name. In scripts, pass it with `--confirm`. Older backups still contain the data until they expire.

## Deleting old data

Everything is kept forever unless you set a period, separately for originals and for readings:

```sh
just admin retention show anna
just admin retention set anna --readings 730 --originals 365
just admin retention set anna --originals off
```

- A period has at least 30 days. What you leave out stays as it is.
- A new or shorter period shows what is due now and asks for the tenant name. In scripts, pass it with `--confirm`. A longer period or `off` needs no confirmation.
- Deleted data does not come back, also not after `off`. Older backups still contain it until they expire.
- **Originals** count from the day they arrived. A deleted original can no longer be replayed. Data that is [kept but not shown](web-app.md#sync-history), such as food, is only in the originals and goes with them. Waiting and failed ones stay, because they may be the only copy.
- **Readings** go by whole days, once the day is summarised and has not changed for 7 days. The summaries stay and never change again.
- Sessions (sleep and workouts), summaries, deletion records and insights are never deleted.

A daily job does the work. `status` lists old readings it had to keep:

| Reason | What to do |
|---|---|
| `changed in the last 7 days` | Wait |
| `summary not up to date`, `summary missing or wrong` | Wait. If it stays, the job `summaries` fails, see the log |
| `no summary enabled` | Nothing would be left of these readings. Turn on daily summaries if they may go |
| `day was deleted before` | The time zone changed. These readings stay, see [below](#changing-a-time-zone) |
| `failed` | See the log |

The database reuses the freed space, but the files do not get smaller.

## Changing a time zone

Each person does it in the web app, under **Settings**, **Region and format**. There is no command for it.

- The job `summaries` calculates all past days again, newest first. It starts within 5 minutes. The insights follow with their own job. Until then old and new days stand side by side.
- Readings that brought their own local time keep their day. That is the case for Garmin. The next Garmin sync uses the new zone to know which day is today, and nothing is imported again.
- Next to readings that retention deleted, one day per source and metric keeps the figures it had, because they could not be calculated completely any more. The figures of deleted days never change. `status` lists readings of such days as `day was deleted before`.
- Retention waits 7 days before it deletes more, because all figures have changed.
- Grafana keeps the old zone until you run `just admin dashboards sync`.

## Background jobs

Jobs run inside the service, on a queue in PostgreSQL, or on [Temporal](job-engine.md) if you selected it. Garmin has its own three, see [Garmin](garmin.md#what-happens). The others:

| Job | Interval | Work |
|---|---|---|
| `summaries` | 5 minutes | Brings the hourly and daily figures up to date |
| `insights` | 5 minutes | Finds patterns in the summaries and workouts that changed |
| `read-old-again` | 5 minutes | After an update that reads more, parses the stored originals again, for all people. Later it finds nothing to do. Three years of Garmin data (5,475 invented answers) took 25 seconds in a test |
| `waiting-messages` | 5 minutes | Parses messages that a crash left behind, and failed ones that somebody wants to have read again |
| `retention` | 1 day | Deletes old data of tenants that asked for it |

- Each job runs soon after the service starts, then at its interval. A second copy of the service does not run it twice at once.
- An administrator can start a job at once in the web app, under **Settings**, **State of the server**. `retention` always keeps to its time.
- A failed job is tried again, at the latest after its normal interval. Look for `job failed` in the log.
- Stopping the service cancels running jobs. They start again with the service.

## Database roles

If the migration role is not a superuser, it needs `CREATEROLE` and must own the database. When the `vitalsink_*` roles were created by someone else, it also needs `GRANT vitalsink_identity, vitalsink_retention, vitalsink_dashboard, vitalsink_logins TO <role> WITH ADMIN OPTION`.
