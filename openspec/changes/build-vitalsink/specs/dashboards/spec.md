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

### Requirement: Same names as the web app
Dashboards SHALL call every source and connection what the web app calls it, with the name that the person gave their phone. The number in front SHALL keep the color of a source the same.

#### Scenario: Samsung Health through a phone
- **WHEN** Samsung Health writes into Health Connect and the phone was paired as "My phone"
- **THEN** charts and choices say "Samsung Health, My phone" and no name of a package

### Requirement: Notes on days
Dashboards with charts SHALL mark the days that have a note of the person, with its text.

#### Scenario: Note in the period
- **WHEN** a person wrote a note about a day in the shown period
- **THEN** the charts mark this day, and only this person sees it

### Requirement: Source shown
Charts SHALL show combined values by default and allow comparing single sources.

#### Scenario: Compare devices
- **WHEN** the user selects two sources
- **THEN** their values are shown separately
