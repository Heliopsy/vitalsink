# Development

## Tools

Versions are pinned in [.tool-versions](../.tool-versions). Install them with [asdf](https://asdf-vm.com) or [mise](https://mise.jdx.dev). OpenSpec comes from npm: `npm i -g @fission-ai/openspec@2.4.2`.

Planned images, latest stable on 2026-12-27:

| Image | Version |
|---|---|
| PostgreSQL | 19.0 |
| Grafana | 13.4.1 |

Planned Go modules: River 0.51.3 and pgx 5.12.0. pgx and the first migration run on PostgreSQL 19. River still has to be confirmed.

## Workflow

1. Plan the change in OpenSpec and get it approved.
2. Write the tests, then the code.
3. Run `just check`.
4. Open a pull request.

Agents start with [AGENTS.md](../AGENTS.md).

## Containers

Rootless Podman only. Give test containers a clear name and remove them with their volumes afterwards.
