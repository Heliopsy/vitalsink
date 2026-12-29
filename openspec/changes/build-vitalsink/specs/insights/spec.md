## Purpose
Turn stored health data into useful patterns, such as a person's normal range and unusual days, calculated only on the operator's machine.

## ADDED Requirements

### Requirement: Source data stays unchanged
Insights SHALL be stored separately with the version of their formula, and SHALL NOT change originals, readings or summaries.

#### Scenario: Improved formula
- **WHEN** a formula changes
- **THEN** its insights can be calculated again and no reading changes

### Requirement: Selectable insights
A tenant SHALL be able to turn each insight on or off.

#### Scenario: Insight turned off
- **WHEN** a tenant turns off workout insights
- **THEN** none are calculated or shown for that tenant

### Requirement: Normal range, trends and unusual days
The system SHALL calculate 30-day and 90-day normal ranges, trends over weeks, and days clearly outside the normal range.

#### Scenario: Too little data
- **WHEN** there are too few days for a normal range
- **THEN** no result is shown and the missing amount is stated

### Requirement: Workout and sleep insights
The system SHALL calculate time in heart rate zones, weekly training load, sleep regularity and difference from the sleep target.

#### Scenario: No heart rate in a workout
- **WHEN** a workout has no heart rate curve, and no other source measured the heart rate for at least half of it
- **THEN** no zones are shown for it

### Requirement: Links between metrics
Links between metrics SHALL show the number of days used and SHALL be described as patterns, not causes or medical advice.

#### Scenario: Weak evidence
- **WHEN** too few days support a link
- **THEN** the link is not shown

### Requirement: Local calculation
Insights SHALL be calculated without sending data to an outside service.

#### Scenario: Outbound traffic check
- **WHEN** insights are calculated
- **THEN** no external connection is made
