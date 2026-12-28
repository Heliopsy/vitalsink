#!/usr/bin/env bash
# Builds the image, starts everything and waits until it is healthy.
set -euo pipefail
cd "$(dirname "$0")/.."
. scripts/backup-common.sh
scripts/setup.sh
if [ -z "$(setting VITALSINK_IMAGE)" ]; then
    echo "building the image, the first time takes a few minutes"
    podman build -q -t localhost/vitalsink -f Containerfile . >/dev/null
fi
echo "starting"

# Migrations only go forward, so the way back from a failed update is a backup.
scripts/compose.sh up -d --wait postgres
find_postgres
if [ -z "${VITALSINK_SKIP_BACKUP:-}" ] && ! holds_no_data; then
    applied="$(sql -c 'SELECT count(DISTINCT version_id) FROM goose_db_version WHERE version_id > 0 AND is_applied')"
    files=(internal/db/migrations/*.sql)
    if [ "${#files[@]}" -gt "$applied" ]; then
        echo "this update changes the database, making a backup first"
        scripts/backup.sh || fail "The update was not started. Fix the backup, see docs/backup.md, or go on without one: VITALSINK_SKIP_BACKUP=1 just up"
    fi
fi

scripts/compose.sh up -d --wait
# An update can bring new dashboards. This also repairs what was missed while Grafana was down.
scripts/admin.sh dashboards sync || echo "the dashboards are not up to date, try later: just admin dashboards sync" >&2
echo "vitalsink  http://$(scripts/compose.sh port vitalsink 8080)/readyz"
echo "Grafana    http://$(scripts/compose.sh port grafana 3000)  user admin, password in secrets/grafana_password"
[ -s secrets/backup_recipient ] || echo "No backups yet, set them up before you add real data: docs/backup.md"
