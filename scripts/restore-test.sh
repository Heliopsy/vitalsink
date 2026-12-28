#!/usr/bin/env bash
# Backs up one throwaway install and restores it into another, like after the loss of a
# machine. Synthetic data only. Removes everything it creates, also after a failure.
set -euo pipefail
cd "$(dirname "$0")/.."
. scripts/backup-common.sh

id="vs-restore-test-$$"
temp="$(mktemp -d)"
# In memory, so it is another device than the backups in the temporary folder or on disk.
other="$(mktemp -d /dev/shm/vitalsink-restore-test.XXXXXX)"
export VITALSINK_IMAGE="localhost/$id"

# Runs a command inside install a or b.
at() { (
    cd "$temp/$1"
    export COMPOSE_PROJECT_NAME="$id-$1"
    shift
    "$@"
); }
cleanup() {
    local status=$?
    for install in a b; do
        [ ! -f "$temp/$install/compose.yaml" ] || at "$install" podman compose down -v --timeout 5 >/dev/null 2>&1 || true
    done
    podman rmi -f "$VITALSINK_IMAGE" >/dev/null 2>&1 || true
    rm -rf "${temp:?}" "${other:?}"
    [ "$status" -eq 0 ] || echo "FAILED" >&2
}
trap cleanup EXIT
trap 'exit 1' INT TERM HUP

ok() { echo "ok  $*"; }
# The command must fail, and say why.
refuses() {
    local reason="$1" output
    shift
    if output="$("$@" 2>&1 </dev/null)"; then fail "should have failed: $*"; fi
    grep -qF "$reason" <<<"$output" || fail "failed without saying '$reason': $output"
}
query() { at "$1" bash -c '. scripts/backup-common.sh; find_postgres; sql "$@"' - "${@:2}"; }
# As a role of the install, over the network like the service, so that all policies apply.
query_as() {
    at "$1" bash -c '. scripts/backup-common.sh; find_postgres
        podman exec -i "$postgres" psql "$0" -qXAt -v ON_ERROR_STOP=1 "$@"' "${@:2}"
}
app_url() { cat "$temp/$1/secrets/app_url"; }
equals() { [ "$2" = "$3" ] || fail "$1: expected '$2', got '$3'"; }

# Everything that must survive: structure, policies, rights, roles and settings as text, and for
# each table, partitions included, the number of rows and a checksum that ignores their order.
# In views, PostgreSQL writes out some default column names only after a restore.
fingerprint() {
    at "$1" bash -c '. scripts/backup-common.sh; find_postgres
        podman exec "$postgres" pg_dump -U vitalsink_owner --create --schema-only --restrict-key=x vitalsink
        podman exec "$postgres" pg_dumpall -U vitalsink_owner --roles-only --no-role-passwords --restrict-key=x' |
        sed -E 's/::([a-z ]+) AS \1(,?)$/::\1\2/' >"$2.schema"
    query "$1" >"$2.data" <<'SQL'
SELECT format('SELECT %L, count(*), sum(hashtextextended(t::text, 0)) FROM %I.%I t', schemaname || '.' || tablename, schemaname, tablename)
FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema') ORDER BY 1 \gexec
SELECT schemaname, sequencename, last_value FROM pg_sequences ORDER BY 1, 2;
SQL
}
summary_of() { query "$1" -c "SELECT sum(sum) FROM summary s JOIN metric m ON m.id = metric_id JOIN tenant t ON t.id = tenant_id
    WHERE t.name = 'anna' AND m.name = 'steps' AND day = '2026-03-10' AND hour_at IS NULL"; }
# The job looks every five minutes, and once at the start.
rebuild_summaries() {
    at "$1" podman compose restart vitalsink >/dev/null 2>&1
    for _ in $(seq 60); do
        [ "$(query "$1" -c 'SELECT count(*) FROM dirty_period')" != 0 ] || return 0
        sleep 1
    done
    fail "the summaries were not rebuilt"
}

echo "preparing two installs"
podman build -q --layers=false -t "$VITALSINK_IMAGE" -f Containerfile . >/dev/null
for install in a b; do
    mkdir "$temp/$install"
    cp -r compose.yaml deploy scripts internal "$temp/$install/"
    ports=($(python3 -c 'import socket
s = [socket.socket() for _ in range(2)]
[x.bind(("127.0.0.1", 0)) for x in s]
print(*[x.getsockname()[1] for x in s])'))
    printf 'VITALSINK_PORT=%s\nGRAFANA_PORT=%s\nVITALSINK_BACKUP_KEEP=3\nVITALSINK_ADAPTERS=generic\n' "${ports[@]}" >"$temp/$install/.env"
done
age-keygen -o "$temp/key" 2>/dev/null
age-keygen -o "$temp/wrong-key" 2>/dev/null

at a scripts/up.sh >/dev/null
for tenant in anna ben; do
    at a scripts/admin.sh tenant add "$tenant" >/dev/null
    query_as a "$(app_url a)" -v tenant="$(query a -c "SELECT id FROM tenant WHERE name = '$tenant'")" -v name="$tenant" >/dev/null <<'SQL'
SELECT ensure_month('reading', m) FROM generate_series('2026-01-01Z'::timestamptz, '2026-04-01Z', '1 month') m;
SELECT ensure_month('raw_message', now());
BEGIN;
SELECT set_config('app.tenant_id', :'tenant', true);
INSERT INTO source (tenant_id, provider, device) VALUES (:'tenant', 'test', 'watch of ' || :'name');
INSERT INTO raw_message (tenant_id, adapter, kind, body, sha256, status, parser_version)
    SELECT :'tenant', 'test', 'synthetic', b, sha256(b), 'parsed', '1'
    FROM (SELECT convert_to(:'name' || ' synthetic ' || n || repeat(' x', n), 'UTF8') b FROM generate_series(1, 200) n);
INSERT INTO reading (tenant_id, source_id, metric_id, start_at, end_at, value, offset_minutes, record_id, record_version, deleted_at)
    SELECT s.tenant_id, s.id, m.id, t, t + interval '5 minutes', extract(epoch FROM t)::bigint / 600 % 97 + length(:'name') / 7.0, 60,
        m.name || t, t, CASE WHEN extract(day FROM t) = 13 THEN t END
    FROM source s, metric m, generate_series('2026-01-15Z'::timestamptz, '2026-04-10Z', '20 minutes') t WHERE m.name IN ('steps', 'heart_rate');
INSERT INTO session (tenant_id, source_id, kind, start_at, end_at, details, record_id, record_version)
    SELECT s.tenant_id, s.id, 'sleep', t, t + interval '8 hours', '{"note": "line\nbreak, \"quote\" and ü"}', 'sleep' || t, t
    FROM source s, generate_series('2026-02-01 22:00Z'::timestamptz, '2026-02-20Z', '1 day') t;
INSERT INTO session_stage (tenant_id, session_id, start_at, end_at, stage, record_version)
    SELECT tenant_id, id, start_at, end_at, 'deep', record_version FROM session;
INSERT INTO insight (tenant_id, name, subject, day, formula_version, result) VALUES (:'tenant', 'test', 'steps', '2026-03-01', 1, '{"n": 3}');
INSERT INTO dirty_period SELECT DISTINCT tenant_id, source_id, metric_id, (start_at + interval '1 hour')::date FROM reading;
INSERT INTO dirty_period SELECT DISTINCT s.tenant_id, s.source_id, m.id, s.end_at::date FROM session s, metric m WHERE m.name = 'sleep_duration';
COMMIT;
SQL
done
# Calls the service from outside, like a device.
post() { curl -sS --max-time 10 "http://$(at "$1" scripts/compose.sh port vitalsink 8080)/v1/generic/$2" "${@:3}"; }
code="$(at a scripts/admin.sh pair anna generic "test device" | head -n 1)"
token="$(post a pair -d "{\"code\": \"$code\"}" | python3 -c 'import json, sys; print(json.load(sys.stdin)["token"])')"
# A login like the one Grafana gets for a tenant.
query a >/dev/null <<'SQL'
CREATE ROLE vitalsink_dash_anna LOGIN PASSWORD 'synthetic';
ALTER ROLE vitalsink_dash_anna SET default_transaction_read_only = on;
ALTER ROLE vitalsink_dash_anna IN DATABASE vitalsink SET statement_timeout = '7s';
GRANT CONNECT ON DATABASE vitalsink TO vitalsink_dash_anna;
GRANT USAGE ON SCHEMA public TO vitalsink_dash_anna;
GRANT SELECT ON reading TO vitalsink_dash_anna;
CREATE POLICY dash_anna ON reading TO vitalsink_dash_anna USING (tenant_id = (SELECT id FROM tenant WHERE name = 'anna'));
GRANT SELECT ON tenant TO vitalsink_dash_anna;
CREATE POLICY dash_anna ON tenant TO vitalsink_dash_anna USING (name = 'anna');
SQL
rebuild_summaries a
[ -n "$(summary_of a)" ] || fail "the synthetic data has no summary"
at a scripts/compose.sh stop vitalsink
fingerprint a "$temp/before"

# spec: operations/Encrypted backups
refuses "no backup key is set up" at a scripts/backup.sh
age-keygen -y "$temp/key" >"$temp/a/secrets/backup_recipient"
at a scripts/backup.sh >/dev/null
backup="$(ls "$temp"/a/backups/vitalsink-*.age)"
cp "$backup" "$temp/first.age"
ok "backup written, $(stat -c %s "$backup") bytes"

refuses "does not exist" env VITALSINK_BACKUP_COPY_TO="$other/missing" bash -c "$(declare -f at); temp='$temp' id='$id'; at a scripts/backup.sh"
mkdir "$temp/unmounted"
export VITALSINK_BACKUP_COPY_TO="$temp/unmounted"
[ "$(stat -c %d "$temp/unmounted")" = "$(stat -c %d "$temp/a")" ] || fail "test setup: same disk expected"
sleep 1 # names go by the second
refuses "on the same disk" at a scripts/backup.sh
equals "copies recorded after failures" "" "$(query a -c 'SELECT last_copy_at FROM backup_state')"
status="$(at a scripts/admin.sh status)"
grep -q "the last backup or its copy failed" <<<"$status" || fail "status hides the failed copy"
ok "a failed copy is reported and not counted"

export VITALSINK_BACKUP_COPY_TO="$other"
for _ in 1 2; do
    sleep 1
    at a scripts/backup.sh >/dev/null
done
equals "backups kept" 3 "$(ls "$temp"/a/backups/vitalsink-*.age | wc -l)"
equals "copies" "$(cd "$temp/a/backups" && sha256sum vitalsink-*.age)" "$(cd "$other" && sha256sum vitalsink-*.age)"
touch "$other/vitalsink-20200101T000000Z.sql.gz.age" # from an install before this one
sleep 1
at a scripts/backup.sh >/dev/null
equals "copies after removing an old one" 4 "$(ls "$other" | wc -l)"
[ -e "$other/vitalsink-20200101T000000Z.sql.gz.age" ] || fail "a copy of another install was removed"
unset VITALSINK_BACKUP_COPY_TO
if at a scripts/admin.sh status | grep WARNING; then fail "status warns although all is well"; fi
ok "copies arrive, old backups are removed"

before="$(ls "$temp/a/backups")"
sleep 1
# No file may grow over 50 kB, which fails like a full disk.
refuses "finished with an error" at a bash -c 'ulimit -f 50; scripts/backup.sh'
equals "files after a write error" "$before" "$(ls "$temp/a/backups")"
touch "$temp/a/backups/vitalsink-crashed.partial"
at a scripts/backup.sh >/dev/null
[ ! -e "$temp/a/backups/vitalsink-crashed.partial" ] || fail "the rest of a crashed run stays"
ok "a write error or a crash leaves no file that looks good"

# spec: operations/Proven restore
head -c 30000 "$temp/first.age" >"$temp/short.age"
python3 -c 'import sys
data = bytearray(open(sys.argv[1], "rb").read())
data[len(data) // 2] ^= 1
open(sys.argv[2], "wb").write(data)' "$temp/first.age" "$temp/damaged.age"
at b scripts/up.sh >/dev/null
for case in "first.age wrong-key" "short.age key" "damaged.age key"; do
    read -r file key <<<"$case"
    refuses "nothing was changed" at b scripts/restore.sh "$temp/$file" "$temp/$key"
done
equals "tenants after refused restores" 0 "$(query b -c 'SELECT count(*) FROM tenant')"
ok "a wrong key, a short and a damaged file change nothing"

# Breaks off at the end, when all rows are in.
age -d -i "$temp/key" "$temp/first.age" | gzip -dc | sed 's/^-- PostgreSQL database dump complete$/SELECT 1 \/ 0;\n&/' |
    gzip | age -r "$(age-keygen -y "$temp/key")" >"$temp/failing.age"
refuses "the database is empty again" at b scripts/restore.sh "$temp/failing.age" "$temp/key"
equals "tables after a failed restore" 0 "$(query b -c "SELECT count(*) FROM pg_tables WHERE schemaname = 'public'")"
ok "a restore that fails halfway leaves nothing behind"

# With the key pasted instead of a file.
at b scripts/restore.sh "$temp/first.age" >/dev/null 2>&1 < <(grep AGE-SECRET-KEY "$temp/key")
fingerprint b "$temp/after"
diff "$temp/before.schema" "$temp/after.schema" || fail "structure, rights or roles differ"
diff "$temp/before.data" "$temp/after.data" || fail "rows differ"
ok "$(grep -c '^[a-z_]*\.' "$temp/after.data") tables have the same number of rows and checksum"
refuses "already holds data" at b scripts/restore.sh "$temp/first.age" "$temp/key"
refuses "already holds data" at a scripts/restore.sh "$temp/first.age" "$temp/key"
ok "an install with data is not overwritten"

url="$(app_url b)"
anna="$(query b -c "SELECT id FROM tenant WHERE name = 'anna'")"
equals "rows without a tenant" 0 "$(query_as b "$url" -c 'SELECT count(*) FROM reading')"
equals "tenants seen by anna" "$anna" "$(query_as b "$url" -c "SET app.tenant_id = '$anna'" -c 'SELECT DISTINCT tenant_id FROM reading')"
refuses "permission denied" query_as b "$url" -c 'SELECT count(*) FROM reading_2026_03'
dash="postgres://vitalsink_dash_anna:synthetic@postgres:5432/vitalsink?sslmode=disable"
equals "tenants seen by the login of anna" "$anna" "$(query_as b "$dash" -c 'SELECT DISTINCT tenant_id FROM reading')"
equals "settings of the login of anna" "on 7s" "$(query_as b "$dash" -c "SELECT current_setting('default_transaction_read_only') || ' ' || current_setting('statement_timeout')")"
ok "tenants stay apart, logins work"

# The restored install goes on working.
at b scripts/up.sh >/dev/null
old="$(summary_of b)"
status="$(post b upload -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $token" -d '{"format": "vitalsink-generic-1", "source": "test",
    "readings": [{"metric": "steps", "value": 1000, "unit": "count", "start": "2026-03-10T12:01:00Z", "end": "2026-03-10T12:02:00Z"}]}')"
equals "answer to the token from the old install" 200 "$status"
ok "a device token still works"
rebuild_summaries b
equals "steps after a late reading" t "$(query b -c "SELECT abs($(summary_of b) - $old - 1000) < 0.001")"
ok "summaries are rebuilt after the restore"

# spec: operations/Private by default
at b scripts/check-ports.sh >/dev/null
ok "the ports answer on this machine only"

# Restarted while recording, because programs like to report home when they start. This is
# not the recording of a sync that the spec asks for, which needs a real Garmin key.
at b python3 scripts/check-traffic.py 0.6 >"$temp/traffic" &
sleep 5
at b podman compose restart vitalsink grafana >/dev/null 2>&1
wait $!
grep -q "^no traffic to other hosts$" "$temp/traffic" || fail "unexpected traffic: $(cat "$temp/traffic")"
ok "the containers contact no other host, also at their start"

# An update that brings a new migration. The image does not contain it, so nothing changes.
rm "$temp/a/secrets/backup_recipient"
touch "$temp/a/internal/db/migrations/99999_test.sql"
refuses "The update was not started" at a scripts/up.sh
age-keygen -y "$temp/key" >"$temp/a/secrets/backup_recipient"
sleep 1
output="$(at a scripts/up.sh)"
grep -q "making a backup first" <<<"$output" || fail "no backup before the update"
ok "an update makes a backup first, and does not start without one"
echo "restore test passed"
