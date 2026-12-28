set positional-arguments

default:
    @just --list

# Everything CI runs, plus the secret scan
check: (_need "openspec" "python3" "actionlint" "gitleaks" "go" "golangci-lint" "podman") specs links coverage workflows secrets lint test vuln

build: (_need "go")
    CGO_ENABLED=0 go build -trimpath -o bin/vitalsink ./cmd/vitalsink

# Create missing secrets, then build and start everything
up: (_need "podman" "compose" "openssl")
    @scripts/up.sh

# Stop everything. Data stays in the volumes
down: (_need "podman" "compose")
    @scripts/compose.sh down

# Run an operator command, for example: just admin tenant list
[no-exit-message]
admin *args: (_need "podman" "compose")
    @INVOCATION_DIR={{quote(invocation_directory())}} scripts/admin.sh "$@"

# Fill a new tenant "demo" with 120 days of invented data
[no-exit-message]
demo: (_need "go" "podman" "compose")
    @go run ./scripts/demo-data

# Write an encrypted backup now
backup: (_need "podman" "compose" "age")
    @scripts/backup.sh

# Store the public key for backups and start the nightly timer
backup-setup *key: (_need "podman" "age" "openssl")
    @scripts/backup-setup.sh "$@"

# Restore a backup into an empty install: just restore <file> [<private key file>]
[no-exit-message]
restore *args: (_need "podman" "compose" "age" "openssl")
    @scripts/restore.sh "$@"

# Back up and restore synthetic data in two throwaway installs. Takes a few minutes
restore-test: (_need "podman" "compose" "age" "openssl" "rsync" "python3" "curl" "ss" "tcpdump")
    scripts/restore-test.sh

# Check that this machine alone can reach the published ports
check-ports: (_need "podman" "compose" "ss")
    @scripts/check-ports.sh

# List every host the containers contact: just check-traffic [<minutes>] or --self-test
[no-exit-message]
check-traffic *args: (_need "podman" "compose" "python3" "tcpdump")
    @python3 scripts/check-traffic.py "$@"

lint: (_need "go" "golangci-lint")
    go mod tidy -diff
    golangci-lint run

# Uses a throwaway PostgreSQL in Podman
test *args="./...": (_need "go" "podman")
    scripts/test.sh {{args}}

# The dashboards and single sign-on, with a throwaway Grafana
test-dashboards *args: (_need "go" "podman" "compose" "python3")
    scripts/test-dashboards.sh {{args}}

# Tests both job engines. Also needs a throwaway Temporal server, so "just test" skips it
test-temporal *args: (_need "go" "podman")
    scripts/test-temporal.sh {{args}}

vuln: (_need "go")
    go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...

specs: (_need "openspec")
    openspec validate --all --strict --no-interactive

links: (_need "python3")
    python3 scripts/check-links.py

# Which spec requirements have a test. Fails when a test names one that does not exist
coverage: (_need "python3")
    @python3 scripts/spec-coverage.py

workflows: (_need "actionlint")
    actionlint

secrets: (_need "gitleaks")
    gitleaks dir . --redact --no-banner

# Show the architecture page on this machine only
diagram: (_need "python3")
    python3 -m http.server 8765 --bind 127.0.0.1 --directory docs/architecture

[no-exit-message]
_need *tools:
    @scripts/need.sh "$@"
