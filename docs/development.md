# Development

## Tools

Versions are pinned in [.tool-versions](../.tool-versions). Install them with [asdf](https://asdf-vm.com) or [mise](https://mise.jdx.dev). OpenSpec comes from npm: `npm i -g @fission-ai/openspec@2.4.2`.

Images, latest stable on 2026-12-27, pinned by digest in `compose.yaml`:

| Image | Version |
|---|---|
| PostgreSQL | 19.0 |
| Grafana | 13.4.1 |

Planned Go modules: River 0.51.3 and pgx 5.12.0. pgx and the first migration run on PostgreSQL 19. River still has to be confirmed.

`just` lists all commands. A missing tool is named before anything runs.

## Workflow

1. Plan the change in OpenSpec and get it approved.
2. Write the tests, then the code.
3. Put `// spec: <capability>/<requirement>` above each test that covers a requirement. `just coverage` shows what is missing.
4. Run `just check`.
5. Open a pull request.

Agents start with [AGENTS.md](../AGENTS.md).

## Containers

`just up` and `just down` run the whole stack, see [install](install.md). For a throwaway copy, set `COMPOSE_PROJECT_NAME`, `VITALSINK_PORT` and `GRAFANA_PORT`, and remove it with `podman compose down -v`.

Rootless Podman only. Give test containers a clear name and remove them with their volumes afterwards.
