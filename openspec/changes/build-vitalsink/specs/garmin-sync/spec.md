## Purpose
Fetch a person's Garmin data automatically with the personal API key they created in Garmin Connect.

## ADDED Requirements

### Requirement: Private key entry
The Garmin key SHALL be entered through a hidden prompt or a file, checked with Garmin, and stored encrypted.

#### Scenario: Wrong key
- **WHEN** Garmin rejects the key
- **THEN** it is not stored and the operator is told

#### Scenario: Logs
- **WHEN** any sync succeeds or fails
- **THEN** neither the key nor its token appears in the logs

### Requirement: Automatic sync
The system SHALL fetch new Garmin data every hour and fetch the last three days again to catch corrections.

#### Scenario: Late watch sync
- **WHEN** yesterday's data reaches Garmin today
- **THEN** it is stored without any manual step

### Requirement: Garmin data types
The sync SHALL cover all-day heart rate, daily activity totals, resting heart rate, sleep totals, HRV, body composition and activities, where the account provides them.

#### Scenario: No scale
- **WHEN** the account has no weight data
- **THEN** the sync succeeds and reports no error for it

### Requirement: Activity detail
The system SHALL download the original file of each activity and store its heart rate, speed, power, cadence and route when present.

#### Scenario: Unreadable file
- **WHEN** an activity file cannot be read
- **THEN** the file and the activity summary are kept

### Requirement: Polite history import
The history import SHALL send at most one request per second, wait after a rate limit, and continue where it stopped.

#### Scenario: Restart during import
- **WHEN** the service restarts halfway
- **THEN** the import continues without starting over

### Requirement: Key expiry warning
The status output and dashboard SHALL warn from 14 days before the key expires.

#### Scenario: Expired key
- **WHEN** the key has expired
- **THEN** syncing pauses, stored data stays available and a new key resumes from the last success
