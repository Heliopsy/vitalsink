# shellcheck shell=bash
# Sourced by the scripts that back up, restore and update.

fail() {
    echo "$*" >&2
    exit 1
}

# A setting from the environment, else from .env, which compose reads too, else the default.
setting() {
    local value="${!1-}"
    [ -n "$value" ] || value="$(sed -n "s/^$1=//p" .env 2>/dev/null | tail -n 1)"
    printf '%s' "${value:-${2-}}"
}

# Sets $postgres to the id of the running database container.
find_postgres() {
    postgres="$(scripts/compose.sh ps -q postgres 2>/dev/null)" || true
    [ -n "$postgres" ] || fail "the database is not running, start it with: just up"
}

# Runs psql as the owner. Terse, because details of an error can quote a value.
sql() {
    podman exec -i "$postgres" psql -U vitalsink_owner -d vitalsink -qXAt \
        -v ON_ERROR_STOP=1 -v VERBOSITY=terse "$@"
}

# False also when the database holds tables that are not ours.
holds_no_data() {
    local tables tenants
    tables="$(sql -c "SELECT count(*) FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema')")" || exit 1
    [ "$tables" != 0 ] || return 0
    tenants="$(sql -c "SELECT count(*) FROM (SELECT FROM tenant LIMIT 1) t")" || exit 1
    [ "$tenants" = 0 ]
}
