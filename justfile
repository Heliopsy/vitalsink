set positional-arguments

default:
    @just --list

# Everything CI runs, plus the secret scan
check: specs links workflows secrets lint test vuln

build:
    CGO_ENABLED=0 go build -trimpath -o bin/vitalsink ./cmd/vitalsink

# Create missing secrets, then build and start everything
up:
    scripts/setup.sh
    podman compose up -d --build --wait

# Stop everything. Data stays in the volumes
down:
    podman compose down

# Run an operator command, for example: just admin tenant list
admin *args:
    @podman compose run --rm admin "$@"

lint:
    go mod tidy -diff
    golangci-lint run

# Uses a throwaway PostgreSQL in Podman
test *args="./...":
    scripts/test.sh {{args}}

vuln:
    go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...

specs:
    openspec validate --all --strict --no-interactive

links:
    python3 scripts/check-links.py

workflows:
    actionlint

secrets:
    gitleaks dir . --redact --no-banner

# Show the architecture page on this machine only
diagram:
    python3 -m http.server 8765 --bind 127.0.0.1 --directory docs/architecture
