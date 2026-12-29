## ADDED Requirements

### Requirement: App tokens
A person SHALL be able to create app tokens in the web app, with a name, the scope `read` and an optional end. The token SHALL be shown once and stored only as a hash. The web app SHALL list each token with its creation, last use, end and state, and the person SHALL be able to revoke it. Tokens SHALL never be logged.

#### Scenario: New token
- **WHEN** a person creates a token
- **THEN** the page shows it once, and reloading the page does not show it again

#### Scenario: Revoked token
- **WHEN** a person revokes a token
- **THEN** the next request with it is refused with 401

#### Scenario: Ended token
- **WHEN** a token is used after its end
- **THEN** the request is refused with 401

### Requirement: Read only
An app token SHALL only read, and a device token SHALL NOT read. Every answer SHALL contain only data of the token's person.

#### Scenario: App token on an upload address
- **WHEN** an app token is sent to an upload address
- **THEN** the upload is refused

#### Scenario: Device token on a read address
- **WHEN** a device token is sent to `/api/v1/read/`
- **THEN** the request is refused with 401

#### Scenario: Two people
- **WHEN** two people have data on the same days
- **THEN** each token returns only the data of its own person

### Requirement: Rate limit
Requests SHALL be limited per presented token, before the token is looked up.

#### Scenario: Too many requests
- **WHEN** a token sends more requests than the limit allows
- **THEN** the answer is 429 with `Retry-After`

### Requirement: Metrics
The API SHALL list the metrics that have data, with unit, kind, first and last day.

#### Scenario: Metric without data
- **WHEN** a metric has no daily figure
- **THEN** it is not in the list

### Requirement: Daily figures
The API SHALL return the daily figures of the combined view for a range of local days and chosen metrics, each with its value, what the value is (sum or mean), lowest, highest, count and source.

#### Scenario: Two sources
- **WHEN** two sources have steps on the same day
- **THEN** the answer has one figure for the day, from the source that the web app shows

### Requirement: Readings
The API SHALL return the readings of the source that the combined view shows for each local day, ordered by time, in pages with an opaque cursor. Each reading SHALL have a stable id, UTC times and the offset of the local time where the source gave one.

#### Scenario: Pages
- **WHEN** a client follows the cursors until there is none
- **THEN** it has received every reading of the range exactly once

#### Scenario: Not shown
- **WHEN** a second source has readings on a day that shows the first
- **THEN** the readings of the second source are left out

### Requirement: Changes
The API SHALL return a change cursor with every pull of readings. Given that cursor, it SHALL return, for every metric and day whose combined view changed since, the readings now shown and the ids of all other readings of that metric and day, so that a client can stay in sync. A cursor from another database SHALL be refused with 410.

#### Scenario: Correction
- **WHEN** a source corrects a reading after a pull
- **THEN** the next pull with the change cursor returns the new value under the same id

#### Scenario: Deletion
- **WHEN** a source deletes a reading after a pull
- **THEN** the next pull with the change cursor lists its id as deleted

#### Scenario: Other source ranked first
- **WHEN** the person ranks another source first for a metric
- **THEN** the next pull returns the readings of that source and lists those of the old one as deleted

#### Scenario: Restored database
- **WHEN** a client sends a change cursor that another database issued
- **THEN** the answer is 410 and the client pulls everything again

### Requirement: Sleep and workouts
The API SHALL return sleep and workouts of a range of local days with their totals, stable ids and source, and mark which ones the web app shows where several sources recorded the same. Workout curves SHALL only be included on request.

#### Scenario: Without curve
- **WHEN** a client asks for workouts without `include=curve`
- **THEN** no curve is in the answer

### Requirement: Insights
The API SHALL return the insights that vitalsink calculated for a range of days, unusual days included, optionally only some of them.

#### Scenario: Unusual days only
- **WHEN** a client asks for `names=unusual_days`
- **THEN** only unusual days are returned
