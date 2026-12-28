#!/usr/bin/env bash
# Writes one encrypted backup, checks it, copies it to the other device and removes old ones.
#
# Runs on the host, started by a timer. pg_dump comes from the database container, so its
# version always fits, and the service never gets a role that can read every tenant.
set -euo pipefail
cd "$(dirname "$0")/.."
. scripts/backup-common.sh
umask 077

recipient=secrets/backup_recipient
[ -s "$recipient" ] || fail "no backup key is set up, see docs/backup.md"
keep="$(setting VITALSINK_BACKUP_KEEP 14)"
[[ "$keep" =~ ^[1-9][0-9]*$ ]] || fail "VITALSINK_BACKUP_KEEP must be a number from 1"
copy_to="$(setting VITALSINK_BACKUP_COPY_TO)"
dir="$(setting VITALSINK_BACKUP_DIR backups)"
mkdir -p "$dir"
find_postgres

exec 9>"$dir/.lock"
flock -w 900 9 || fail "another backup is still running"
# Left behind by a crash. Nobody else writes here while we hold the lock.
rm -f "${dir:?}"/vitalsink-*.partial

name="vitalsink-$(date -u +%Y%m%dT%H%M%SZ).sql.gz.age"
partial="$dir/$name.partial"
temp="$(mktemp -d)"

# The table is missing while an older install is backed up before its update.
record() {
    sql -c "DO \$\$ BEGIN IF to_regclass('public.backup_state') IS NOT NULL THEN
        UPDATE public.backup_state SET $1; END IF; END \$\$"
}
finish() {
    local status=$?
    rm -f "${partial:?}"
    rm -rf "${temp:?}"
    if [ "$status" -ne 0 ]; then
        record "last_error_at = now()" || true
        echo "backup: finished with an error" >&2
    fi
}
trap finish EXIT
trap 'exit 1' INT TERM HUP

# Roles and settings of the database are not part of pg_dump. The owner comes from the new
# install. A role that appears or goes meanwhile would make the backup impossible to restore.
dump() {
    podman exec "$postgres" bash -c '
        set -euo pipefail
        roles() { pg_dumpall -U vitalsink_owner --roles-only --restrict-key=roles | sed "/ROLE vitalsink_owner[ ;]/d"; }
        before="$(roles)"
        printf "%s\n" "$before"
        pg_dump -U vitalsink_owner --create --schema-only vitalsink |
            sed -nE "/^(ALTER DATABASE vitalsink |(GRANT|REVOKE) .* ON DATABASE vitalsink |ALTER ROLE .* IN DATABASE vitalsink )/p"
        pg_dump -U vitalsink_owner vitalsink
        [ "$(roles)" = "$before" ] || { echo "roles changed during the backup, run it again" >&2; exit 1; }'
}

# The private key is not on this machine. So that the finished file can still be read back,
# it is also encrypted for a second key that exists only in the memory of this script.
check_key="$(age-keygen 2>/dev/null)"
check_recipient="$(printf '%s\n' "$check_key" | age-keygen -y)"
dump | gzip | age -R "$recipient" -r "$check_recipient" >"$partial"
sync "$partial"
age -d -i <(printf '%s\n' "$check_key") "$partial" | gzip -dc | tail -c 1000 >"$temp/end"
grep -q '^-- PostgreSQL database dump complete$' "$temp/end" || fail "the backup is not complete"
unset check_key
mv "$partial" "$dir/$name"
sync "$dir"
size="$(stat -c %s "$dir/$name")"
record "last_success_at = now(), size_bytes = $size"
echo "backup: wrote $dir/$name, $size bytes"

# Only now, so the newest good one always stays. Also before the copy: a target that is
# away for weeks must not fill this disk.
mapfile -t old < <(cd "$dir" && printf '%s\n' vitalsink-*.age | grep -vxF "$name" | sort -r | tail -n +"$keep")
for file in "${old[@]}"; do rm -f "${dir:?}/${file:?}"; done

[ -n "$copy_to" ] || exit 0
case "$copy_to" in
    /*)
        # An unmounted folder would take the copy too, but on the same disk.
        [ -d "$copy_to" ] || fail "copy failed: $copy_to does not exist, is the device mounted?"
        [ "$(stat -c %d "$copy_to")" != "$(stat -c %d "$dir")" ] ||
            fail "copy failed: $copy_to is on the same disk as the backups, is the device mounted?"
        ;;
    *:*) ;;
    *) fail "copy failed: VITALSINK_BACKUP_COPY_TO must be a full path or user@host:path" ;;
esac
send() { rsync -r --timeout=300 -e 'ssh -o BatchMode=yes -o ConnectTimeout=20' "$@" "${copy_to%/}/"; }
# All files, so that days when the target was away are made up for. rsync renames a file
# only once it is complete.
send --size-only --include='/vitalsink-*.age' --exclude='*' "$dir/" || fail "copy failed, the backup on this machine is fine"
[[ "$copy_to" != /* ]] || sync -f "$copy_to"
record "last_copy_at = now()"
echo "backup: copied to $copy_to"
# Removes from the target exactly what was removed here. A plain mirror would let a new,
# empty install wipe the history of the old one.
if [ ${#old[@]} -gt 0 ]; then
    mkdir "$temp/empty"
    send --delete "${old[@]/#/--include=/}" --exclude='*' "$temp/empty/" || fail "old copies could not be removed from the target"
fi
