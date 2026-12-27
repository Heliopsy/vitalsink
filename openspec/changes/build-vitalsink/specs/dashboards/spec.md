## Purpose
Show health trends in Grafana without letting one person see another person's data.

## ADDED Requirements

### Requirement: Separate access
Each tenant SHALL have a separate Grafana organization and a read-only database login limited to that tenant.

#### Scenario: Hand-written query
- **WHEN** a user writes a query asking for all tenants or changes session settings
- **THEN** only their own rows are returned

### Requirement: Ready dashboards
The system SHALL provide dashboards for overview, heart, sleep, activity, body and sync status.

#### Scenario: New tenant
- **WHEN** a tenant is created
- **THEN** the dashboards are available without manual setup

### Requirement: Source shown
Charts SHALL show combined values by default and allow comparing single sources.

#### Scenario: Compare devices
- **WHEN** the user selects two sources
- **THEN** their values are shown separately
