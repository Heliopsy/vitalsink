#!/usr/bin/env bash
# Builds the image, starts everything and waits until it is healthy.
set -euo pipefail
cd "$(dirname "$0")/.."
scripts/setup.sh
echo "building the image, the first time takes a few minutes"
podman build -q -t localhost/vitalsink -f Containerfile . >/dev/null
echo "starting"
scripts/compose.sh up -d --wait
# An update can bring new dashboards. This also repairs what was missed while Grafana was down.
scripts/admin.sh dashboards sync || echo "the dashboards are not up to date, try later: just admin dashboards sync" >&2
echo "vitalsink  http://$(scripts/compose.sh port vitalsink 8080)/readyz"
echo "Grafana    http://$(scripts/compose.sh port grafana 3000)  user admin, password in secrets/grafana_password"
