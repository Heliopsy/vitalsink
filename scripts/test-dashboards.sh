#!/usr/bin/env bash
# Tests the dashboards against a real Grafana and PostgreSQL, both thrown away afterwards.
# Grafana gets the settings of compose.yaml and deploy/sso.yaml. The test plays the
# identity provider.
set -euo pipefail
cd "$(dirname "$0")/.."
name="vitalsink-test-dashboards-$$"
dir="$(mktemp -d)"
trap 'podman rm -f -v "$name" >/dev/null 2>&1 || true; rm -r -- "$dir"' EXIT

free_port() { python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
port="$(free_port)"
provider="$(free_port)"
echo test >"$dir/secret"
chmod 755 "$dir"

GRAFANA_URL="http://127.0.0.1:$port" SSO_CLIENT_ID=vitalsink \
    SSO_AUTH_URL="http://127.0.0.1:$provider/auth" SSO_TOKEN_URL="http://127.0.0.1:$provider/token" \
    SSO_USERINFO_URL="http://127.0.0.1:$provider/userinfo" \
    SSO_GROUPS="group-a:vitalsink-anna:Viewer group-b:vitalsink-ben:Viewer" COMPOSE_FILE=compose.yaml:deploy/sso.yaml \
    scripts/compose.sh config --format json |
    python3 -c 'import json, sys
grafana = json.load(sys.stdin)["services"]["grafana"]
print(grafana["image"], file=sys.stderr)
for key, value in grafana["environment"].items(): print(f"{key}={value}")' >"$dir/env" 2>"$dir/image"

# The host network lets Grafana reach the provider and the database of the test.
podman run -d --name "$name" --network host --read-only --cap-drop all --security-opt no-new-privileges \
    --tmpfs /tmp --tmpfs /var/lib/grafana:mode=1777 --env-file "$dir/env" \
    -e GF_SERVER_HTTP_ADDR=127.0.0.1 -e GF_SERVER_HTTP_PORT="$port" -e GF_SSO_SETTINGS_RELOAD_INTERVAL=1s \
    -v "$dir/secret:/run/secrets/grafana_password:ro" -v "$dir/secret:/run/secrets/sso_client_secret:ro" \
    "$(tail -n 1 "$dir/image")" >/dev/null
for _ in $(seq 120); do
    curl -sf "http://127.0.0.1:$port/api/health" >/dev/null && break
    sleep 0.5
done
VITALSINK_TEST_GRAFANA_URL="http://127.0.0.1:$port" VITALSINK_TEST_PROVIDER="127.0.0.1:$provider" \
    scripts/test.sh -count=1 ./internal/dashboards/ "$@"
