# AGENTS.md

vitalsink: self-hosted health data store. Go, PostgreSQL, Grafana. Garmin is tested with a real account, most other sources with synthetic data only. Never describe planned behaviour as working.

## Read when relevant

- `openspec/changes/build-vitalsink/`: what to build, in what order
- `docs/`: architecture, data model, sources, security, development
- `docs/adr/`: decisions already made. Do not reopen without new facts.

## Rules

1. Spec, then test, then code. No code without an approved change. Above each test: `// spec: <capability>/<requirement>`.
2. Store originals before parsing. Never delete unless the tenant opted in.
3. Every health table has `tenant_id` and row-level security. No exceptions.
4. Never log or commit health values, tokens, keys or real exports. Fixtures are synthetic.
5. No telemetry. No new outbound host without a spec.
6. Job logic is plain Go. River or Temporal types stay in the engine package.
7. Do not copy HealthLog server code. Its license is noncommercial.
8. Rootless Podman only. Remove test containers and volumes.
9. Versions come from `.tool-versions`. Use the latest stable release when adding one.
10. Run `just check` before every commit.

## Style

- Conventional Commits. Short, plain English.
- Comment why, not what.
- Smallest change that works. No speculative options.

## Skills

In `.claude/skills/`, plain Markdown for any agent:

- `spec-change`: plan or change behaviour
- `add-adapter`: add a data source
- `change-schema`: change tables, roles or policies
- `check-privacy`: before commit, release or a new dependency
