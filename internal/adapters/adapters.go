// Package adapters lists all data sources.
package adapters

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/heliopsy/vitalsink/internal/adapters/garmin"
	"github.com/heliopsy/vitalsink/internal/adapters/generic"
	"github.com/heliopsy/vitalsink/internal/adapters/healthbridge"
	"github.com/heliopsy/vitalsink/internal/adapters/healthlog"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/imports"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// Parsers holds one entry per adapter. A disabled adapter keeps its parser, so that its
// stored messages can still be replayed.
var Parsers = withImports(map[string]ingest.Parser{
	"generic":         generic.Parser,
	healthlog.Name:    healthlog.Parser,
	healthbridge.Name: healthbridge.Parser,
	garmin.Name:       garmin.Parser,
})

// withImports adds the formats of export files. Their parts are messages like all others.
func withImports(parsers map[string]ingest.Parser) map[string]ingest.Parser {
	for _, f := range imports.Formats {
		parsers[f.Name] = f.Parser
	}
	return parsers
}

// routes adds the addresses of the adapters that receive data over HTTP.
var routes = map[string]func(*http.ServeMux, *pgxpool.Pool, *ingest.Ingester){
	"generic":         generic.Routes,
	healthlog.Name:    healthlog.Routes,
	healthbridge.Name: healthbridge.Routes,
}

// Mount adds the addresses of the enabled adapters. The others answer 404.
func Mount(mux *http.ServeMux, enabled []string, pool *pgxpool.Pool, in *ingest.Ingester) error {
	for _, name := range slices.Compact(slices.Sorted(slices.Values(enabled))) {
		add, ok := routes[name]
		if !ok {
			return fmt.Errorf("VITALSINK_ADAPTERS: unknown adapter %q, use: %s", name, strings.Join(identity.Adapters, ", "))
		}
		add(mux, pool, in)
	}
	return nil
}
