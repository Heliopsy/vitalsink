## Why

The first version collects, stores and charts data. Comparable tools also offer ways to get old data in, get data out, and hear about problems.

## Status

Proposal only. Starts after `build-vitalsink` works with real data. The capabilities are independent and can be built one at a time, in the order below.

## What Changes

1. Export everything a tenant has.
2. Import history from Apple Health and Health Connect export files.
3. Alerts for sources that stopped, keys about to expire and unusual days.
4. Read-only API for other programs.
5. Direct Google Health connection, for Fitbit data without an Android phone.
6. Manual entries such as blood pressure.
7. Read-only AI access over MCP, off by default.

## Capabilities

### New Capabilities

- `data-export`: complete export per tenant
- `history-import`: import of export files
- `alerts`: notifications about problems and unusual days
- `read-api`: read-only API
- `google-health`: direct Google Health connection
- `manual-entry`: values typed in by hand
- `ai-access`: read-only MCP server

### Modified Capabilities

None.

## Impact

- Google needs the operator's own cloud project. Refresh tokens of an app in testing mode expire after 7 days, so this has to be solved or accepted first.
- A cloud AI client sends whatever it reads to its provider. The documentation has to say so clearly.
