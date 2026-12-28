#!/usr/bin/env bash
# Runs the tests of both job engines, with a throwaway Temporal server.
set -euo pipefail
name="vitalsink-test-temporal-$$"
trap 'podman rm -f -v "$name" >/dev/null 2>&1 || true' EXIT
podman run -d --name "$name" --read-only --cap-drop all -p 127.0.0.1::7233 -e TEMPORAL_VERSION_CHECK_DISABLED=1 \
    docker.io/temporalio/temporal:1.11.0@sha256:6a61f3ebaed5f315cec908d140fc2837d2f81ff8bacd006cbbcb9ad7285ed1fa \
    server start-dev --ip 0.0.0.0 --headless --log-level error >/dev/null
for _ in $(seq 60); do
    podman exec "$name" temporal operator cluster health >/dev/null 2>&1 && break
    sleep 0.5
done
VITALSINK_TEST_TEMPORAL="$(podman port "$name" 7233/tcp)"
export VITALSINK_TEST_TEMPORAL
[ "$#" -gt 0 ] || set -- ./internal/jobs/ ./internal/server/ ./internal/cli/
"$(dirname "$0")/test.sh" "$@"
