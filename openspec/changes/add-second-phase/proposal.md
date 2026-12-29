## Why

The first version collects, stores and charts data. Comparable tools also offer ways to get data out and to hear about problems.

## Status

Proposal only. Starts after `build-vitalsink` works with real data. Importing old data has become a change of its own, `add-history-import`, and so has the read-only API, `add-read-api`. The capabilities are independent and can be built one at a time, in the order below.

## What Changes

1. Export everything a tenant has.
2. Alerts for sources that stopped, keys about to expire and unusual days.
3. Direct Google Health connection, for Fitbit data without an Android phone.
4. Manual entries such as blood pressure.
5. Read-only AI access over MCP, off by default.
6. Choosing what to take from a file of old data, and dropping parts of an earlier import.

## Capabilities

### New Capabilities

- `data-export`: complete export per tenant
- `alerts`: notifications about problems and unusual days
- `google-health`: direct Google Health connection
- `manual-entry`: values typed in by hand
- `ai-access`: read-only MCP server
- `import-choice`: select data before an import and drop it afterwards

### Modified Capabilities

None.

## Impact

- Google needs the operator's own cloud project. Refresh tokens of an app in testing mode expire after 7 days, so this has to be solved or accepted first.
- A cloud AI client sends whatever it reads to its provider. The documentation has to say so clearly.
