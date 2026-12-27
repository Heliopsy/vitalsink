## Purpose
Tell other software that new data has arrived, without sending the data itself.

## ADDED Requirements

### Requirement: Signed events
Events SHALL be off by default, signed, retried and free of health values.

#### Scenario: Receiver offline
- **WHEN** the receiver does not answer
- **THEN** delivery is retried for a limited time and then reported
