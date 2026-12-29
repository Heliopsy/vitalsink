## ADDED Requirements

### Requirement: Choose before an import
Before anything of a file is stored, the system SHALL show what is in it: the kinds of data, the days they cover and how many values there are. The person SHALL be able to leave out kinds of data, a range of days and single measurements. What is left out SHALL NOT be stored, not even as an original.

#### Scenario: Two people on one scale
- **WHEN** a file has weights of two people and the person leaves out those of the other
- **THEN** only the chosen weights are stored, and the result says how many were left out

#### Scenario: Only some kinds
- **WHEN** a person takes sleep from a file and leaves out steps
- **THEN** no steps of this file are stored

#### Scenario: Nothing chosen
- **WHEN** a person goes on without changing anything
- **THEN** the whole file is imported as before

### Requirement: Drop data of an earlier import
A person SHALL be able to remove an earlier import, or the same parts of it that can be left out before an import. The system SHALL show how many values go and ask once before it removes them. The originals SHALL go too, and data from other sources SHALL stay.

#### Scenario: Wrong file
- **WHEN** a person removes an import
- **THEN** its values and originals are gone, and charts and totals follow

#### Scenario: Another source has the same day
- **WHEN** a watch and the removed import both have values of a day
- **THEN** the values of the watch stay and are shown

### Requirement: Dropped data stays away
The system SHALL remember what a person left out or dropped, without keeping the values. The same file, or a newer export with the same data, SHALL NOT bring it back unless the person asks for it.

#### Scenario: Newer export
- **WHEN** a person drops measurements and later uploads a newer export that has them too
- **THEN** they are left out again, and the result says so
