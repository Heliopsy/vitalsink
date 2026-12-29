## Purpose
Keep wrong readings out of everything a person sees, without losing the original.

## ADDED Requirements

### Requirement: Mark as wrong
A person SHALL be able to mark a single value, a workout, a night, or one kind of data of one source on one day as wrong. What is marked SHALL no longer count in charts, totals, records, insights and dashboards. The original SHALL stay unchanged.

#### Scenario: False record
- **WHEN** a person opens a record and marks its day as wrong
- **THEN** the next best day is the record, and all totals follow

#### Scenario: Another source has the same day
- **WHEN** the steps of a watch on one day are marked as wrong and a phone counted that day too
- **THEN** the steps of the phone are used

### Requirement: Bring back
A person SHALL see everything they marked in one list, with source, kind and time, and SHALL be able to bring back each entry.

#### Scenario: Marked by mistake
- **WHEN** a person brings back an entry
- **THEN** charts and totals are the same as before the mark

### Requirement: Marks survive a new sync
A mark SHALL still apply when the same source sends the same data again or an import is repeated.

#### Scenario: Import repeated
- **WHEN** a file with a marked value is imported again
- **THEN** the value stays hidden

### Requirement: Marks in the download
The download of all data SHALL contain the marked values and the list of marks.

#### Scenario: Complete download
- **WHEN** a person with marks downloads their data
- **THEN** nothing is missing, and the marks are listed in a file of their own
