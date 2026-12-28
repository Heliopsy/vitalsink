## Purpose
Act as the server for the open-source HealthLog Sync app, so that Samsung Health and other Health Connect data arrives automatically.

## ADDED Requirements

### Requirement: Compatible with an unchanged app
A supported version of HealthLog Sync SHALL be able to pair and sync without changes to its source code.

#### Scenario: First sync
- **WHEN** the user pairs the app with a one-time code
- **THEN** the history is imported and new data follows in the background

### Requirement: Everything the app can send
The server SHALL ask the app for every record type and day total it can send, also those without a metric, except the use of the screen and of apps. An item without a metric SHALL be answered as stored once its original is stored.

#### Scenario: A type without a metric
- **WHEN** the app sends a meal
- **THEN** its original is kept, the app is told that it is stored and goes on, and no value is shown

#### Scenario: A phone that was paired before
- **WHEN** the server starts to ask for a type and the user has allowed it
- **THEN** the app sends the whole history of that type, and nothing of the other types arrives twice

#### Scenario: Use of the screen
- **WHEN** the app asks what it shall send
- **THEN** the answer does not name screen time, so the app does not send it

### Requirement: Full heart rate detail
The server SHALL ask the app for individual heart rate and oxygen readings for the whole available history.

#### Scenario: Readings older than 90 days
- **WHEN** Health Connect still holds heart rate from 200 days ago
- **THEN** it arrives as individual readings, not hourly averages

### Requirement: An answer for every item
Each batch answer SHALL contain a final result for every record, total and deletion, and SHALL NOT report success for anything not stored.

#### Scenario: Database unavailable
- **WHEN** the database fails during a batch
- **THEN** the app gets a temporary error and sends the batch again later

### Requirement: Safe retries
Repeating a batch with the same idempotency key SHALL return the same results without storing it twice.

#### Scenario: Key reused with other content
- **WHEN** the same key arrives with a different body
- **THEN** the request is rejected

### Requirement: Size limits
The server SHALL enforce its announced limits, also after decompression.

#### Scenario: Oversized compressed body
- **WHEN** a small upload expands beyond the limit
- **THEN** reading stops and the upload is rejected
