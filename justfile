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

lint: (_need "go" "golangci-lint")
    go mod tidy -diff
    golangci-lint run

# Uses a throwaway PostgreSQL in Podman
test *args="./...": (_need "go" "podman")
    scripts/test.sh {{args}}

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
