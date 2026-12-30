# Dashboards

Tested with synthetic data only, on Grafana 13.4.1.

![Overview with synthetic data](images/overview.png)

## Give a person access

`tenant add` creates everything. Then ask for a password and hand it over:

```sh
just admin tenant add --time-zone Europe/Berlin anna
just admin dashboards password anna
```

The person signs in to Grafana as `anna`. The password is shown once and is written to no log. Running the command again sets a new one and ends all open sessions. Grafana answers on this machine only, on `http://127.0.0.1:3001`.

To use an identity provider instead, see [Single sign-on](single-sign-on.md).

## What there is

| Dashboard | Content |
|---|---|
| Overview | The latest values and the last 30 days. It opens after sign-in |
| Heart | Heart rate, variability, stress, breathing, blood pressure |
| Sleep | Duration, stages, score, times |
| Activity | Steps, distance, energy, active minutes, workouts |
| Body | Weight, composition, fitness, temperature |
| Insights | Trends, unusual days, links between metrics, training load |
| Sync status | Late sources, failed messages, Garmin key, jobs |

- **Source**: charts show the best source of each day. Choose several sources at the top to compare them. Numbers and colors of the sources stay the same on every page. Tiles always show the best source. Which one is best is decided with [`priority set`](operating.md).
- **Names** of sources are those of the web app, with the name of your phone.
- **Your notes** from the [web app](web-app.md#notes) mark their days in the charts. A switch at the top hides them.
- **Days** are the days of the person, not of the browser. Grafana uses the time zone of the tenant, unless the person picks another one in their profile. Then daily values can appear next to the wrong date. After a person changed their time zone in the web app, run `just admin dashboards sync`.
- **No data**: a chart without data says what is needed to fill it.
- **Late** means a longer break than usual for this source, and at least three days. After 60 days a source counts as not used. A [file with old data](backfill.md) is never late.

People can look but not change anything. To change a dashboard, edit its file in `deploy/grafana/dashboards/` and run `just up`. Changes made in Grafana by the administrator are lost then.

## Repair

```sh
just admin dashboards sync
```

This creates or repairs the organization, account, data source and dashboards of every tenant, and removes those of deleted tenants. It is safe to repeat. `just up`, `tenant add` and `tenant delete` run it by themselves. Run it yourself:

- when `tenant add` or `tenant delete` said that Grafana could not be reached
- after [restoring a backup](backup.md). Grafana's own data is not in it, so the people need new passwords. `just up` runs this for you
- when the volume of Grafana was lost. The people then need new passwords
- when charts of one person show `password authentication failed`

The administrator password of Grafana is in `secrets/grafana_password`. If you change it in Grafana, change the file too.

## How tenants are kept apart

Each tenant has an organization `vitalsink-<name>` in Grafana with one account, role Viewer, and a data source of its own.

Grafana lets every user send any SQL through the data source, whatever the dashboards show. So the database decides:

- Each tenant has its own login, `vitalsink_dash_<tenant id>`. Row-level security reads the tenant from the login name, which nobody can change in a session. No query needs a filter.
- The login can only read. It has no right to originals, tokens, pairing codes, Garmin keys and stored answers. Of messages it sees time, adapter, device, status and counts, and of devices only their name and kind.
- Partitions cannot be read directly.
- PostgreSQL keeps typical values of every column for its query planner, for all tenants together. Their effect is visible in `EXPLAIN`. Health values are therefore left out of these statistics.
- At most 10 connections per login, and 30 seconds per query.

The password of the login is random, known only to Grafana, and new after every `sync`.

A person who writes SQL can still:

- see how many tenants there are, their internal ids, the months that have data and rough row counts. Not names, and no values
- lift the 30 seconds for their own queries and slow the server down, or hold up uploads with a database lock
- lock themselves out by changing the password of their login. `dashboards sync` repairs it

Give accounts to people you trust with that. Whoever runs the server can read everything.

### Creating logins

The operator role `vitalsink_admin` cannot create roles. It may call one function, `set_dashboard_login`, which takes a tenant and a password hash. Name and rights of the login are fixed inside. Another function removes the login in the same transaction that deletes the tenant.

Both belong to `vitalsink_logins`, a role nobody can log in to. It may create roles, and PostgreSQL limits it to the roles it created itself.

## For developers

A new table that calls `protect()` has the policy already. To show it on a dashboard, add one line to its migration:

```sql
GRANT SELECT ON my_table TO vitalsink_dashboard;
```

Name the columns if some must stay hidden: `GRANT SELECT (tenant_id, day) ON my_table TO vitalsink_dashboard;`. Then add the table to the list in `internal/db/dashboards_test.go`.

A new file in `deploy/grafana/dashboards/` needs a `uid`, the tag `vitalsink`, the data source uid `vitalsink`, and a text for missing data (`noValue`) in every chart. These views make queries short:

| View | Content |
|---|---|
| `chart_day`, `chart_hour` | Values per source, and for the best source under `source_id` 0. `at` is the start of the day or hour |
| `chart_session` | Sleep and workouts, with the day they count for |
| `chart_sleep_stage` | Hours per stage and night, also from sources that only give totals |
| `source_state` | Last day with data per source |

`dashboard_problems()` lists what needs attention.

`just test-dashboards` checks accounts, isolation, every query and single sign-on against a real Grafana.
