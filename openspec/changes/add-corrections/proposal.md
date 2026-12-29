## Why

One wrong reading can become a record, move a weekly average or stretch a chart. Examples are a bike ride counted as steps, a pulse of 220 from a loose strap, or somebody else on the scale. Today the only way out is to delete data by hand in the database.

## Status

Proposal only.

## What Changes

A person can mark a value, a workout, a night or one day of a source as wrong. It disappears from charts, totals, records and insights at once and can be brought back. The original stays, because originals are never changed.

## Capabilities

### New Capabilities

- `corrections`: hide wrong values and bring them back

### Modified Capabilities

None.

## Impact

- Daily summaries of the day have to be made again after each change.
- A mark belongs to the source, the kind of data and the time, not to a row in the table. Otherwise the next sync or a repeated import would bring the value back.
- Overlaps with `import-choice` in `add-second-phase`: that one removes data for good, this one hides it. Both should remember in the same place what to leave out.
- Typing in a better value is left out. `manual-entry` in `add-second-phase` covers that.
