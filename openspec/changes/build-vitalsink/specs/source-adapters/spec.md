## Purpose
Let new apps and scripts feed the same data store without changes to storage, summaries or dashboards.

## ADDED Requirements

### Requirement: Adapters are off by default
Each source adapter SHALL be enabled explicitly, and a disabled adapter SHALL NOT answer on any address.

#### Scenario: Fresh install
- **WHEN** no adapter has been enabled
- **THEN** no upload address accepts data

### Requirement: Adapters are independent
A failing or disabled adapter SHALL NOT affect other sources.

#### Scenario: One format breaks
- **WHEN** an app update makes one adapter fail
- **THEN** its originals are kept and all other sources continue

### Requirement: Generic upload format
The system SHALL offer a documented, versioned JSON format for readings, sleep and workouts, so that scripts and other tools can upload data.

#### Scenario: Script upload
- **WHEN** a script sends a valid message with its own credential
- **THEN** the data is stored as a separate source

#### Scenario: Invalid message
- **WHEN** a message breaks the format
- **THEN** it is rejected with the position of the first error
