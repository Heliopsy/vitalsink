#!/usr/bin/env bash
# Runs one operator command in a container. Prints only what the command prints.
set -euo pipefail
cd "$(dirname "$0")/.."
if [ -z "$(scripts/compose.sh ps -q postgres 2>/dev/null)" ]; then
    echo "vitalsink is not running, start it with: just up" >&2
    exit 1
fi
exec scripts/compose.sh run --rm admin "$@"
