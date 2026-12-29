## Why

The first version collects, stores and charts data. Comparable tools also offer ways to get data out and to hear about problems.

## Status

Proposal only. Starts after `build-vitalsink` works with real data. Importing old data has become a change of its own, `add-history-import`, and so has the read-only API, `add-read-api`. The capabilities are independent and can be built one at a time, in the order below.

## What Changes

1. Export everything a tenant has.
2. More alerts: failed backups, keys about to expire and unusual days. Those for silent sources, Garmin keys and the week are built.
3. Direct Google Health connection, for Fitbit data without an Android phone.
4. Manual entries such as blood pressure.
5. Read-only AI access over MCP, off by default.
6. Choosing what to take from a file of old data, and dropping parts of an earlier import.

## Capabilities

### New Capabilities

- `data-export`: complete export per tenant
- `google-health`: direct Google Health connection
- `manual-entry`: values typed in by hand
- `ai-access`: read-only MCP server
- `import-choice`: select data before an import and drop it afterwards

### Modified Capabilities

- `alerts`: failed backups, keys that end soon and unusual days

## Impact

- Google needs the operator's own cloud project. Refresh tokens of an app in testing mode expire after 7 days, so this has to be solved or accepted first.
- A cloud AI client sends whatever it reads to its provider. The documentation has to say so clearly.
