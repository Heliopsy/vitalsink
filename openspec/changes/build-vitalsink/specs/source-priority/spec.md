## Purpose
Show one sensible value when several devices measure the same thing, without losing what the others recorded.

## ADDED Requirements

### Requirement: All sources kept
The system SHALL store overlapping data from every source.

#### Scenario: Watch and phone count steps
- **WHEN** both send steps for the same day
- **THEN** both totals are stored separately

### Requirement: One source shown
Combined results SHALL use the highest-ranked source with data, per day for totals and per hour for samples, and SHALL NOT add sources together.

#### Scenario: Preferred watch not worn
- **WHEN** the preferred source has no data for a day
- **THEN** the next source is used and named in the result

### Requirement: Changeable order
A tenant SHALL be able to change the order per metric, with immediate effect on past data.

#### Scenario: Order changed
- **WHEN** the tenant ranks another source first
- **THEN** past days show that source without a rebuild
