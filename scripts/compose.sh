#!/usr/bin/env bash
# podman compose without its banner, progress lines and the second error after a failed command.
set -uo pipefail
cd "$(dirname "$0")/.."
export PODMAN_COMPOSE_WARNING_LOGS=false
exec 3> >(sed -u '/^Error: executing .*: exit status [0-9]*$/d' >&2)
filter=$!
podman compose --progress quiet "$@" 2>&3 3>&-
status=$?
exec 3>&-
wait "$filter" # let it finish printing before the prompt returns
exit "$status"
