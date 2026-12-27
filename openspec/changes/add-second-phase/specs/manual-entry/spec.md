## Purpose
Record values from devices that cannot sync, such as a simple blood pressure monitor.

## ADDED Requirements

### Requirement: Typed values
A person SHALL be able to add, correct and delete their own manual values, which form a separate source.

#### Scenario: Impossible value
- **WHEN** a value is outside the possible range
- **THEN** it is refused with the allowed range
