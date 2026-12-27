## Purpose
Let other programs read a tenant's data without direct database access.

## ADDED Requirements

### Requirement: Read-only tokens
The API SHALL be read-only, versioned and limited to one tenant and the metrics its token allows.

#### Scenario: Metric not allowed
- **WHEN** a token without sleep access asks for sleep
- **THEN** the request is refused
