# Operating

Uploads are not built yet, so a phone cannot use a pairing code so far.

With the [container setup](install.md), run them through `just admin`:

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
| `tenant delete [--confirm <name>] <name>` | Deletes a tenant with all devices and data |
| `pair <tenant> <adapter> <label>` | Prints a pairing code |
| `device list` | Shows all devices with their ids |
| `device revoke <id>` | Blocks a device for good. Pair it again to undo |
| `status` | Shows tenants, devices, the messages of each adapter and the background jobs |
| `replay <tenant>` | Parses stored messages again |
| `summary show <tenant>` | Shows which summaries each metric gets |
| `summary set <tenant> <metric> hourly\|daily\|both\|none` | Changes them, also for existing days |
| `priority show <tenant> <metric>` | Shows the sources with their ids, best first |
| `priority set <tenant> <metric> <source>,<source>...\|default` | Changes which source is shown, see [combined views](data-model.md#combined-views) |
| `help`, `version` | Work without a database |

## Pairing

Adapters are `healthlog-sync`, `health-bridge` and `generic`. The label is for you, for example `"Anna's phone"`.

A code works once, for 20 minutes, and locks after five wrong attempts. It is shown only once and is not written to the container log. If it is lost or locked, create another one.

## Messages

No adapter exists yet, so both commands find nothing to show today.

`status` lists per tenant and adapter the last message, how many are stored, waiting or failed, the number of rejected items and the size of the originals. Types that vitalsink does not know are listed by name. A message waits when the service stopped or the database failed before it was parsed.

`replay` parses stored messages again. Use it for waiting messages, and after an update that reads more. Repeating it is safe.

```sh
just admin replay anna --status failed
just admin replay anna --adapter healthlog-sync --from 2026-01-01 --to 2026-02-01
```

Statuses are `stored` for waiting messages, `parsed` and `failed`. Times are about arrival, in UTC. `--from` is included, `--to` is not.

`replay` also needs `VITALSINK_DATABASE_URL`, for the role `vitalsink_app`. The operator role can read everything but cannot write readings.

A replay adds and updates values. If an older parser stored a value under a wrong time or metric, that row stays, unless the source has sent a newer version of the record.

## Deleting a tenant

The command asks you to type the name. In scripts, pass it with `--confirm`. Older backups still contain the data until they expire.

## Background jobs

Jobs run inside the service, on a queue in PostgreSQL. Today there is one, `summaries`, which brings the hourly and daily figures up to date every five minutes.

- Each job runs soon after the service starts, then at its interval. A second copy of the service does not run it twice at once.
- A failed job is tried again, at the latest after its normal interval. Look for `job failed` in the log.
- Stopping the service cancels running jobs. They start again with the service.

## Database roles

If the migration role is not a superuser, it needs `CREATEROLE` and must own the database. When the `vitalsink_*` roles were created by someone else, it also needs `GRANT vitalsink_identity TO <role> WITH ADMIN OPTION`.
