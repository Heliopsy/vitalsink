## Purpose
Keep exactly what every source sent, so that parsing mistakes and format changes can be repaired later.

## ADDED Requirements

### Requirement: Originals stored first
The system SHALL store the unchanged content of every authenticated message before parsing it.

#### Scenario: Parser fails
- **WHEN** a stored message cannot be parsed
- **THEN** the original stays stored, is marked failed and appears in the status output

#### Scenario: Storage fails
- **WHEN** the original cannot be stored
- **THEN** the sender gets a temporary error and no success is reported

### Requirement: Replay
The operator SHALL be able to parse stored messages again, by tenant, source and time range.

#### Scenario: Replay twice
- **WHEN** the same messages are replayed two times
- **THEN** the readings are the same as after the first replay

### Requirement: Originals kept by default
The system SHALL keep originals without a time limit unless a tenant sets one.

#### Scenario: Default settings
- **WHEN** no retention is configured
- **THEN** no original is ever deleted
