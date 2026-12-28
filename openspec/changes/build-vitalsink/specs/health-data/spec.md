## Purpose
Hold readings, sleep and workouts from every source in one format, with units, time zones and corrections handled the same way.

## ADDED Requirements

### Requirement: One format
The system SHALL store each metric under one name and one unit, whatever source it came from.

#### Scenario: Different units
- **WHEN** one source sends weight in grams and another in kilograms
- **THEN** both are stored in kilograms

### Requirement: No duplicate rows
Receiving the same record again SHALL NOT create a second reading.

#### Scenario: Phone retries an upload
- **WHEN** an upload is repeated after a lost answer
- **THEN** the number of readings does not change

### Requirement: Corrections
A newer version of a record SHALL replace the older one as a whole.

#### Scenario: Sleep recalculated
- **WHEN** a watch sends a corrected night with fewer stages
- **THEN** only the corrected stages are shown

#### Scenario: Record split over batches
- **WHEN** one record arrives in several parts with the same version
- **THEN** all parts are kept

### Requirement: Deletions from the source
A record deleted at its source SHALL disappear from results while staying recoverable.

#### Scenario: Workout deleted on the phone
- **WHEN** the phone reports a deletion
- **THEN** the workout is hidden, its row is marked deleted and affected summaries are rebuilt

### Requirement: Unknown data is kept
Data types the system does not know SHALL NOT cause the rest of a message to be lost.

#### Scenario: New metric after an app update
- **WHEN** a message contains an unknown type
- **THEN** known types are stored and the unknown type is counted in the status output

#### Scenario: A later version knows the type
- **WHEN** the stored messages are replayed with a version that has a metric for the type
- **THEN** its values appear with their original times, except those the source has deleted since

### Requirement: Local time
Each reading SHALL keep its instant and local offset, and use the tenant's time zone when the source gives no offset.

#### Scenario: Clock change
- **WHEN** a day has 23 or 25 hours
- **THEN** its daily total contains every reading exactly once
