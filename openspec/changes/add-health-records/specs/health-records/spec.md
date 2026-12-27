## Purpose
Keep medications, lab results, mood and cycle next to wearable data, with stronger protection.

## ADDED Requirements

### Requirement: Encrypted records
These records SHALL be encrypted before they reach the database and be visible to their tenant only.

#### Scenario: Database copied
- **WHEN** someone reads a copy of the database without the key file
- **THEN** the content of these records is unreadable
