## ADDED Requirements

### Requirement: Alerts for the operator
A tenant SHALL be able to turn on alerts for failed backups and for keys that end soon, next to those that exist. Both SHALL be off by default.

#### Scenario: Backup fails
- **WHEN** no backup worked for 48 hours
- **THEN** one alert is sent, and one more when a backup works again

#### Scenario: Key ends soon
- **WHEN** a Garmin key ends within 14 days
- **THEN** one alert is sent

### Requirement: Alerts for unusual days
A tenant SHALL be able to turn on alerts for unusual days. Such an alert SHALL NOT contain the value.

#### Scenario: Unusual day
- **WHEN** an unusual heart rate day is found
- **THEN** the message names the insight without its value
