// Package adapters lists the parsers of all data sources.
package adapters

import "github.com/thereisnotime/vitalsink/internal/ingest"

// Parsers holds one entry per adapter. None is built yet.
var Parsers = map[string]ingest.Parser{}
