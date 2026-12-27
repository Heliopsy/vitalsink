## Purpose
Tell the operator or a person when something needs attention, without revealing health data.

## ADDED Requirements

### Requirement: Selectable alerts
A tenant SHALL be able to turn on alerts for silent sources, expiring keys, failed backups and unusual days. All SHALL be off by default.

#### Scenario: Source stops
- **WHEN** a source is stale
- **THEN** one alert is sent, and one more when it recovers

### Requirement: Private messages
Alerts SHALL NOT contain health values unless the tenant allows it.

#### Scenario: Unusual day
- **WHEN** an unusual heart rate day is found
- **THEN** the message names the insight without its value
