## Why

A new install starts empty, although people have years of data at Google, Samsung, Apple or Garmin. The live connections fetch little of it: a phone passes on what Health Connect still holds, and nothing covers a watch that is no longer in use. Every maker offers a copy of the data, but each hides it somewhere else.

## What Changes

- A person uploads the file from a maker in the web app. A background job reads it, and the page shows what came of it.
- The operator can import a file with a command, for example one that is too large for the browser.
- Formats: Google Takeout with Google Health, Fitbit and Google Fit, Samsung Health, Apple Health, Xiaomi Mi Fitness and Zepp Life. Another one is a package and a line.
- Health data that cannot be shown yet is kept as originals.
- One page and one document say for every source how to get old data and what arrives.

This was item 2 of `add-second-phase` and moves here, because it is built first.

## Capabilities

### New Capabilities

- `history-import`: import of the files that makers give people with their own data

### Modified Capabilities

- `web-app`: the page that leads to old data

## Impact

- New table `import`, new directory for uploads, new command `import`, one more background job.
- The server needs disk space for one upload at a time per person. The originals stay in the database like all others.
- No new outbound host. People fetch the files themselves.
