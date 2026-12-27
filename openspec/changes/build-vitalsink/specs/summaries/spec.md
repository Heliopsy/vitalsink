## Purpose
Provide fast hourly and daily figures, and let a tenant choose to drop detailed data once it has been summarised.

## ADDED Requirements

### Requirement: Configurable summaries
A tenant SHALL be able to choose hourly, daily, both or no summaries for each metric. The default SHALL be both.

#### Scenario: Daily only
- **WHEN** a tenant sets weight to daily
- **THEN** no hourly weight summaries are made

### Requirement: Correct figures
Sample metrics SHALL have average, lowest, highest and count. Total metrics SHALL have a sum. A value known only per day SHALL NOT be spread over hours.

#### Scenario: Day total only
- **WHEN** a source sends one step total per day
- **THEN** there is a daily summary and no hourly summary

### Requirement: Late data
Summaries SHALL be updated within 10 minutes after late or corrected data is stored.

#### Scenario: Watch syncs after three days
- **WHEN** readings for past days arrive
- **THEN** those days are summarised again

### Requirement: Retention is opt-in
Originals and readings SHALL be deleted only when the tenant has set a retention period, and readings only after their enabled summaries exist.

#### Scenario: Summary missing
- **WHEN** readings pass the retention age but their summary failed
- **THEN** the readings are kept and the problem is reported

#### Scenario: Preview
- **WHEN** a retention period is set
- **THEN** the operator sees how many rows would be deleted and has to confirm

### Requirement: Frozen summaries
Once detailed readings have been deleted, their summaries SHALL NOT be recalculated from partial data.

#### Scenario: Late message for a deleted period
- **WHEN** one late reading arrives for a day whose readings were deleted
- **THEN** the existing summary stays unchanged
