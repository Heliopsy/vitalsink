// Package grafana holds the dashboard files. "vitalsink dashboards sync" uploads them.
package grafana

import "embed"

// Dashboards has one JSON file per dashboard.
//
//go:embed dashboards/*.json
var Dashboards embed.FS
