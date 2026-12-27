## Purpose
Bring in years of older data from the export files that phones can create.

## ADDED Requirements

### Requirement: Export files
The system SHALL import Apple Health and Health Connect export files, continue after an interruption and accept the same file twice without duplicates.

#### Scenario: Overlap with live sync
- **WHEN** a file covers days that were already synced
- **THEN** each reading is counted once in combined results

### Requirement: Untrusted files
Imports SHALL enforce limits on size, unpacked size and file paths.

#### Scenario: Archive bomb
- **WHEN** an archive unpacks beyond the limit
- **THEN** the import stops and existing data is unchanged
