## Purpose
Act as the receiver for the open-source Health Bridge app, so that Apple Health data arrives automatically.

## ADDED Requirements

### Requirement: Compatible with an unchanged app
A supported version of Health Bridge SHALL be able to pair and sync over its direct connection without changes.

#### Scenario: First sync
- **WHEN** the user scans the pairing code
- **THEN** the chosen Apple Health data is stored and the app shows the transfer as confirmed

### Requirement: Published format
The server SHALL accept version 1 batches that match the published schema and reject invalid ones without storing partial readings.

#### Scenario: Invalid batch
- **WHEN** an authenticated batch breaks the schema
- **THEN** it is rejected and its original is kept for diagnosis

### Requirement: Everything the app can send
The server SHALL declare support for food, so that the app holds back none of its types. Types without a metric SHALL be confirmed and kept as originals.

#### Scenario: Food
- **WHEN** the app sends protein and energy of a meal
- **THEN** the batch is confirmed, its original is kept and no value is shown

### Requirement: Limits are visible
The documentation SHALL state that iOS decides when background sync runs and that this app sends workout summaries only.

#### Scenario: Locked phone
- **WHEN** iOS delays a background sync
- **THEN** the status shows the time of the last transfer, not a server error
