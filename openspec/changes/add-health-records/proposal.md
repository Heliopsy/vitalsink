## Why

Some people want medications, lab results and mood next to their wearable data, a report for a doctor, or events for other software.

## Status

Proposal only. Lowest priority. HealthLog already covers most of the records, and running it next to vitalsink may be the better answer. Decide that first.

## What Changes

- Records for medications, lab results, mood and cycle.
- A report for a doctor as a PDF.
- Signed events to other software when new data arrives.

## Capabilities

### New Capabilities

- `health-records`: medications, lab results, mood and cycle
- `doctor-report`: a printable summary for a chosen period
- `outgoing-events`: signed webhooks

### Modified Capabilities

None.

## Impact

- These records are more sensitive than step counts and need encryption in the database.
- Medication reminders are left out: a missed reminder can harm someone, and this project cannot promise delivery.
