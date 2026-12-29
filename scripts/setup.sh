#!/usr/bin/env bash
# Creates the missing files in secrets/. Existing ones are never changed.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
mkdir -p secrets
(umask 022 && mkdir -p map) # for a street map, see docs/map.md
chmod 700 secrets

# The containers run as other users, so they need read access to the files.
# The folder keeps everyone else on this machine out.
write() {
    [ -s "secrets/$1" ] && return
    printf '%s\n' "$2" >"secrets/$1.tmp"
    chmod 644 "secrets/$1.tmp"
    mv "secrets/$1.tmp" "secrets/$1"
    echo "created secrets/$1"
}

for name in owner app admin grafana; do
    password="$(openssl rand -hex 32)"
    write "${name}_password" "$password"
done
# Encrypts the Garmin keys in the database.
write garmin_secret "$(openssl rand -hex 32)"
for name in owner app admin; do
    password="$(cat "secrets/${name}_password")"
    write "${name}_url" "postgres://vitalsink_$name:$password@postgres:5432/vitalsink?sslmode=disable"
done
