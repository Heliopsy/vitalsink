# Contributing

You do not need to write code. A corrected step for your phone, a page that is easier to understand or a clear bug report helps as much. Everyone who helped is in [CONTRIBUTORS.md](CONTRIBUTORS.md), and the [Code of Conduct](CODE_OF_CONDUCT.md) applies everywhere here.

**Never post real health data, tokens or exports** in issues, tests or pull requests. Not in screenshots either.

## Good places to start

| You want to | Go to |
|---|---|
| Report a bug | [Bug form](https://github.com/Heliopsy/vitalsink/issues/new?template=bug.yml) |
| Ask for a watch, app or service | [Source form](https://github.com/Heliopsy/vitalsink/issues/new?template=source.yml) |
| Correct the steps for a phone or watch | [Connecting clients](docs/connect.md) |
| Add a source yourself | [`add-adapter`](.claude/skills/add-adapter/SKILL.md) |
| Pick something planned | [Roadmap](ROADMAP.md) |
| Report a security problem | [SECURITY.md](SECURITY.md), never an issue |

## Set up

The tools and their versions are in [Development](docs/development.md).

```sh
git clone https://github.com/Heliopsy/vitalsink.git
cd vitalsink
just up      # the whole service, with Podman
just check   # everything to run before a commit
```

[Demo data](docs/development.md#demo-data) fills it with an invented person.

## Make a change

1. Open an issue before larger work.
2. A change in behaviour starts as an [OpenSpec](https://openspec.dev) change: first the spec, then a test, then code. Fixes and texts need no spec.
3. Change the docs in the same pull request.
4. Run `just check`.
5. Open the pull request. Its title is a [Conventional Commit](https://www.conventionalcommits.org), for example `feat: add sleep parser`.

The rules for the code are in [AGENTS.md](AGENTS.md). They count for people and for coding agents.

## Versions

The type in the title decides what happens:

| Title | Next version | In the changelog |
|---|---|---|
| `fix: ...` | 0.17.0 to 0.17.1 | yes |
| `feat: ...` | 0.17.0 to 0.18.0 | yes |
| `docs:`, `test:`, `ci:`, `chore:`, `refactor:` | none | no |

A bot keeps one pull request open with the next version. When a maintainer merges it, GitHub builds, signs and publishes the image.

## License

Contributions are under the [MIT license](LICENSE), like the rest. There is no agreement to sign.
