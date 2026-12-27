#!/usr/bin/env bash
# Runs the tests against a throwaway PostgreSQL, or the one in VITALSINK_TEST_URL.
set -euo pipefail
if [ -z "${VITALSINK_TEST_URL:-}" ]; then
    name="vitalsink-test-$$"
    trap 'podman rm -f -v "$name" >/dev/null 2>&1 || true' EXIT
    podman run -d --name "$name" --tmpfs /var/lib/postgresql -e POSTGRES_PASSWORD=test \
        -p 127.0.0.1::5432 docker.io/library/postgres:19.0 -c fsync=off -c max_connections=300 >/dev/null
    for _ in $(seq 60); do
        podman exec "$name" pg_isready -q -h 127.0.0.1 -U postgres && break
        sleep 0.5
    done
    port="$(podman port "$name" 5432/tcp | sed 's/.*://')"
    export VITALSINK_TEST_URL="postgres://postgres:test@127.0.0.1:$port/postgres?sslmode=disable"
fi
go test -race "$@"
