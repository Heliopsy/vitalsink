# Development

## Tools

Versions are pinned in [.tool-versions](../.tool-versions). Install them with [asdf](https://asdf-vm.com) or [mise](https://mise.jdx.dev). OpenSpec comes from npm: `npm i -g @fission-ai/openspec@2.4.2`.

Images, latest stable on 2026-12-27, pinned by digest in `compose.yaml`:

| Image | Version |
|---|---|
| PostgreSQL | 19.0 |
| Grafana | 13.4.1 |

River 0.51.3 with pgx 5.14.1 works on PostgreSQL 19.0, checked on 2026-12-27 as a role that owns nothing. River itself only tests up to PostgreSQL 18. Its own tests also pass on 19, except one that cannot run outside its repository.

`just` lists all commands. A missing tool is named before anything runs.

## Workflow

1. Plan the change in OpenSpec and get it approved.
2. Write the tests, then the code.
3. Put `// spec: <capability>/<requirement>` above each test that covers a requirement. `just coverage` shows what is missing.
4. Run `just check`.
5. Open a pull request.

Agents start with [AGENTS.md](../AGENTS.md).

## Background jobs

A job is a `jobs.Job` in the list in `server.Run`. It must be safe to repeat, find its work in our tables and stop when its context ends. After an hour it is cancelled and tried again.

`just test-temporal` runs the tests of both engines with a throwaway Temporal server, in about a minute. `just test` skips the Temporal half. A test in `onEachEngine` runs on both.

`just test-dashboards` tests the dashboards and Grafana's sign-in with a throwaway Grafana.

### Upgrading River

River's tables come from our migrations, not from its own command, because the service must not own tables.

1. Raise all `github.com/riverqueue/river` modules together and read the changelog.
2. Run `just test ./internal/jobs/`. `TestSchemaMatchesRiver` fails if the new version needs other tables.
3. In that case, get the missing steps, here for version 9:
   ```sh
   go run github.com/riverqueue/river/cmd/river@<version> migrate-get --version 9 --schema river --up
   ```
4. Put them into a new migration. Wrap functions and `DO` blocks in `-- +goose StatementBegin` and `StatementEnd`. Grant `vitalsink_app` rights on new tables only if the tests need them.

## Demo data

```sh
echo VITALSINK_ADAPTERS=generic >> .env   # or add generic to the list that is there
just up
just demo
just admin web password demo
```

This fills a person `demo` with 120 days of invented data. `just admin tenant delete demo` removes it.

## Containers

`just up` and `just down` run the whole stack, see [install](install.md). For a throwaway copy, set `COMPOSE_PROJECT_NAME`, `VITALSINK_PORT` and `GRAFANA_PORT`, and remove it with `podman compose down -v`.

Rootless Podman only. Give test containers a clear name and remove them with their volumes afterwards.
