#!/usr/bin/env bash
# Names every missing tool in one message.
set -euo pipefail
missing=()
for tool in "$@"; do
    case "$tool" in
        compose)
            podman compose version >/dev/null 2>&1 || missing+=("Docker Compose for podman")
            # Compose talks to Podman through its socket.
            [ "$(podman info --format '{{.Host.RemoteSocket.Exists}}' 2>/dev/null)" = true ] ||
                missing+=("the running podman.socket")
            ;;
        *) command -v "$tool" >/dev/null || missing+=("$tool") ;;
    esac
done
[ ${#missing[@]} -eq 0 ] && exit
printf -v list '%s, ' "${missing[@]}"
echo "missing: ${list%, }. See docs/install.md to run vitalsink, docs/development.md to work on it." >&2
exit 1
