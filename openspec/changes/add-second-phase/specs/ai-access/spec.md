## Purpose
Let an AI client answer questions about a person's own data, with clear limits.

## ADDED Requirements

### Requirement: Off by default
AI access SHALL be off by default, read-only and limited to one tenant and chosen metrics.

#### Scenario: Not enabled
- **WHEN** AI access was never turned on
- **THEN** no AI endpoint answers

### Requirement: Clear warning
Turning on AI access SHALL state that a cloud AI receives whatever it reads.

#### Scenario: First activation
- **WHEN** a tenant turns it on
- **THEN** the warning has to be confirmed
