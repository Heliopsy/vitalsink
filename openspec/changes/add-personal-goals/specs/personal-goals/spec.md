## Purpose
Let people follow goals they set themselves, with any device.

## ADDED Requirements

### Requirement: Own goals
A person SHALL be able to set a goal for steps, sleep, active minutes and workouts, per day or per week where that makes sense, and for a weight. No goal SHALL be set by default, except the sleep target that insights use already.

#### Scenario: Three workouts a week
- **WHEN** a person sets a goal of three workouts a week and has done two
- **THEN** Today shows two of three

#### Scenario: Own goal and goal of the watch
- **WHEN** a person has a goal for steps and the watch has one too
- **THEN** their own is shown, and the one of the watch stays on the Activity page with its name

#### Scenario: Weight to reach
- **WHEN** a person sets a weight as goal
- **THEN** the card compares the last weight with the one on the day the goal was set, whether the goal is above or below it

### Requirement: Goals change from a day on
A new goal SHALL count from the day it is set. Earlier days SHALL keep the goal they had. Days before the first goal SHALL be measured with the first one.

#### Scenario: Higher goal
- **WHEN** a person raises the step goal
- **THEN** days that reached the old goal still count as reached

### Requirement: Streaks
The system SHALL show the current and the longest row of days or weeks in which a goal was reached. The day or week that is still going on SHALL NOT end a row. A day without any data SHALL NOT count as reached and SHALL be named as the reason if it ended the row.

#### Scenario: Watch was off
- **WHEN** a row ends on a day without data
- **THEN** the page says that there was no data on that day

### Requirement: Suggested goals
With enough data, the page SHALL suggest goals for sleep, steps, active minutes and workouts from what the person usually does, say why, and let them accept each in one step. Nothing SHALL change before that. There SHALL be no suggestion for weight.

#### Scenario: Accept
- **WHEN** a person usually walks 7,300 steps a day and accepts the suggestion
- **THEN** their goal is 8,000 steps a day from today on

#### Scenario: Too little data
- **WHEN** there are fewer than 14 days or 4 weeks with data
- **THEN** nothing is suggested

### Requirement: No pressure
Goals SHALL NOT cause messages or judgement. A person SHALL be able to turn off each goal at any time.

#### Scenario: Goal missed
- **WHEN** a person misses a goal
- **THEN** the figures are shown as on any other day, without a remark
