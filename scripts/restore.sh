#!/usr/bin/env bash
# Restores a backup into an empty install. Leaves only the database running.
set -euo pipefail
cd "$(dirname "$0")/.."
. scripts/backup-common.sh

[ $# -ge 1 ] && [ $# -le 2 ] || fail "usage: just restore <backup file> [<private key file>]"
[ -r "$1" ] || fail "cannot read $1"
if [ $# = 2 ]; then
    [ -r "$2" ] || fail "cannot read $2"
    read_backup() { age -d -i "$2" "$1" | gzip -dc; }
else
    read -rsp "Paste the private key, it starts with AGE-SECRET-KEY: " key
    echo
    read_backup() { age -d -i <(printf '%s\n' "$key") "$1" | gzip -dc; }
fi

echo "checking the file"
end="$(read_backup "$@" | tail -c 1000)" || fail "wrong key or damaged file, nothing was changed"
grep -q '^-- PostgreSQL database dump complete$' <<<"$end" || fail "the backup is not complete, nothing was changed"

scripts/setup.sh
scripts/compose.sh up -d --wait postgres
find_postgres
holds_no_data || fail "this install already holds data, nothing was changed. Restore into an empty one, see docs/backup.md"

echo "restoring"
scripts/compose.sh stop vitalsink grafana
# "just up" may have created an empty schema already.
sql -d postgres -c 'DROP DATABASE IF EXISTS vitalsink WITH (FORCE)' -c 'CREATE DATABASE vitalsink'
# One transaction. COMMIT is only sent when the whole file was read, so a failure leaves
# an empty database and the restore can be repeated.
{
    cat <<'SQL'
BEGIN;
SELECT format('DROP ROLE %I', rolname) FROM pg_roles
WHERE rolname LIKE 'vitalsink\_%' AND rolname <> 'vitalsink_owner' \gexec
SQL
    read_backup "$@" && cat <<'SQL'
-- The passwords of this install, not those of the old one.
\set app_password `cat /run/secrets/app_password`
\set admin_password `cat /run/secrets/admin_password`
ALTER ROLE vitalsink_app PASSWORD :'app_password';
ALTER ROLE vitalsink_admin PASSWORD :'admin_password';
COMMIT;
SQL
} | sql -f - >/dev/null || fail "the restore failed, the database is empty again"
echo "restored. Next: set up backups on this machine, then run: just up. See docs/backup.md"
