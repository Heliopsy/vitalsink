#!/usr/bin/env bash
# Runs one operator command in a container. Prints only what the command prints.
set -euo pipefail
start="${INVOCATION_DIR:-$PWD}"
cd "$(dirname "$0")/.."
if [ -z "$(scripts/compose.sh ps -q postgres 2>/dev/null)" ]; then
    echo "vitalsink is not running, start it with: just up" >&2
    exit 1
fi
# The container cannot see files of this machine, so a key file goes in as standard input.
if [ "${1:-}" = garmin ]; then
    args=()
    key_file=
    while [ $# -gt 0 ]; do
        case "$1" in
        --key-file)
            key_file="${2:?--key-file needs a file}"
            args+=(--key-file -)
            shift
            ;;
        --key-file=*)
            key_file="${1#*=}"
            args+=(--key-file -)
            ;;
        *) args+=("$1") ;;
        esac
        shift
    done
    set -- "${args[@]}"
    if [ -n "$key_file" ]; then
        if [ "$key_file" != - ]; then
            [[ $key_file = /* ]] || key_file="$start/$key_file"
            exec <"$key_file"
        fi
        exec scripts/compose.sh run --rm -T admin "$@"
    fi
fi
# The same for an export file with old data.
if [ "${1:-}" = import ] && [ $# = 3 ]; then
    if [ "$3" != - ]; then
        file="$3"
        [[ $file = /* ]] || file="$start/$file"
        exec <"$file"
    fi
    exec scripts/compose.sh run --rm -T admin import "$2" -
fi
# A terminal would change the line ends of a file.
if [ "${1:-} ${2:-}" = "tenant export" ]; then
    exec scripts/compose.sh run --rm -T admin "$@"
fi
exec scripts/compose.sh run --rm admin "$@"
