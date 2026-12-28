#!/usr/bin/env bash
# Fails when another device could reach a port of the running containers.
set -euo pipefail
cd "$(dirname "$0")/.."
. scripts/backup-common.sh
mapfile -t ids < <(scripts/compose.sh ps -q)
[ ${#ids[@]} -gt 0 ] || fail "vitalsink is not running, start it with: just up"
bad=0
published=0
for id in "${ids[@]}"; do
    name="$(podman inspect -f '{{.Name}}' "$id")"
    if [ "$(podman inspect -f '{{.HostConfig.NetworkMode}}' "$id")" = host ]; then
        echo "BAD  $name uses the network of the host"
        bad=1
    fi
    while read -r _ _ address; do
        [ -n "$address" ] || continue
        published=$((published + 1))
        # Asks the kernel too, because another program may offer the same port to others.
        listening="$(ss -Hltun "sport = :${address##*:}" | awk '{print $5}' | sort -u)"
        others="$(printf '%s\n' "$address" "$listening" | grep -vE '^(127\.[0-9.]+|\[::1\]):[0-9]+$' || true)"
        if [ -z "$listening" ]; then
            echo "BAD  $name $address is published, but nothing listens"
            bad=1
        elif [ -n "$others" ]; then
            echo "BAD  $name is open to others:" $others
            bad=1
        else
            echo "ok   $name" $listening
        fi
    done < <(podman port "$id")
done
[ "$published" -gt 0 ] || fail "no published ports found"
[ "$bad" = 0 ] || exit 1
echo "all $published ports answer on this machine only"
