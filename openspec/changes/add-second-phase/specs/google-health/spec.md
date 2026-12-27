## Purpose
Collect Google Health and Fitbit data without needing an Android phone.

## ADDED Requirements

### Requirement: Direct connection
The system SHALL pull data through a Google Cloud project owned by the operator.

#### Scenario: Connection expired
- **WHEN** Google no longer accepts the refresh token
- **THEN** the status asks for a new connection and stored data remains

### Requirement: No double counting
Data that also arrives through Health Connect SHALL be handled by source priority.

#### Scenario: Two paths
- **WHEN** the same steps arrive both ways
- **THEN** combined results show one of them
