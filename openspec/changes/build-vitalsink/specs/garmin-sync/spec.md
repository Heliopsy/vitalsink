## Purpose
Fetch a person's Garmin data automatically with the personal API key they created in Garmin Connect.

## ADDED Requirements

### Requirement: Private key entry
The Garmin key SHALL be entered through a hidden prompt or a file, checked with Garmin, and stored encrypted.

#### Scenario: Wrong key
- **WHEN** Garmin rejects the key
- **THEN** it is not stored and the operator is told

#### Scenario: Logs
- **WHEN** any sync succeeds or fails
- **THEN** neither the key nor its token appears in the logs

### Requirement: Automatic sync
The system SHALL fetch new Garmin data every hour and fetch the last three days again to catch corrections.

#### Scenario: Late watch sync
- **WHEN** yesterday's data reaches Garmin today
- **THEN** it is stored without any manual step

### Requirement: Garmin data types
The sync SHALL cover all-day heart rate, daily activity totals, resting heart rate, sleep totals, HRV, body composition and activities, where the account provides them.

#### Scenario: No scale
- **WHEN** the account has no weight data
- **THEN** the sync succeeds and reports no error for it

### Requirement: Activity detail
The system SHALL download the original file of each activity and store its heart rate, speed, power, cadence and route when present.

#### Scenario: Unreadable file
- **WHEN** an activity file cannot be read
- **THEN** the file and the activity summary are kept

### Requirement: Polite history import
The history import SHALL send at most one request per second, wait after a rate limit, and continue where it stopped.

#### Scenario: Restart during import
- **WHEN** the service restarts halfway
- **THEN** the import continues without starting over

### Requirement: Key expiry warning
The status output and dashboard SHALL warn from 14 days before the key expires.

#### Scenario: Expired key
- **WHEN** the key has expired
- **THEN** syncing pauses, stored data stays available and a new key resumes from the last success

### Requirement: VO2 max
The system SHALL fetch Garmin's daily VO2 max for the last days and the whole history, also for accounts whose history import is already past those weeks or over. The values for running and walking, cycling and rowing SHALL be stored apart from each other.

#### Scenario: Import is over
- **WHEN** an update adds this data and the history of the account was imported before
- **THEN** its VO2 max is fetched back to the first day of that history

#### Scenario: Two sports
- **WHEN** Garmin gives one value for running and another one for cycling on the same day
- **THEN** both are stored under their own name and never averaged

#### Scenario: Refused
- **WHEN** Garmin refuses this data or has none
- **THEN** all other data still arrives, the account shows no error, and it is asked again after a week

#### Scenario: Unknown form
- **WHEN** a value has no day or cannot be right
- **THEN** the original is kept, the value is left out and counted as unknown

### Requirement: Keep everything the source offers
The system SHALL fetch every kind of data that Garmin's API description offers to a personal key, for the last days and the whole history, and keep each answer as an original, also where vitalsink has no metric for it. It MAY leave out an address only if its answer is a copy of something that is fetched, and SHALL list it with the reason in the documentation. It SHALL only read from Garmin.

#### Scenario: No metric
- **WHEN** Garmin answers with food or cycle data
- **THEN** the original is stored and shown as kept, not shown, and neither the account nor the message shows an error

#### Scenario: Account from before
- **WHEN** an update adds a kind and the import of the account is over
- **THEN** the whole history of that kind is fetched

#### Scenario: New data first
- **WHEN** an hourly sync is due while the history of such a kind is fetched
- **THEN** the hourly sync goes first, and all together keep to one request per second

#### Scenario: Refused
- **WHEN** Garmin refuses one kind for this account
- **THEN** the others go on, the kind is named as not given, and it is asked again after a week

#### Scenario: One bad day
- **WHEN** Garmin cannot give one day of a kind that otherwise works
- **THEN** only that day is left out after five tries

#### Scenario: Settings
- **WHEN** the profile or the heart rate zones have not changed
- **THEN** they are asked for once a day and not stored again

#### Scenario: Changed workout
- **WHEN** an activity changes at Garmin
- **THEN** its details, those of its parts and its planned workout are fetched again

### Requirement: Fitness age
The system SHALL fetch the fitness age for the last days and the whole history, and date each value by the day on which Garmin calculated it.

#### Scenario: Two forms
- **WHEN** the answer is a single object or a list
- **THEN** the value is read in both cases

#### Scenario: No value
- **WHEN** Garmin has too little data for a fitness age
- **THEN** nothing is stored as a value and nothing is guessed

### Requirement: Figures of the day
The system SHALL store Body Battery, the parts of stress, sitting time, the goals, sleep need, the weekly HRV with Garmin's range, and the BMI, each as a metric of its own. An unexpected form of one of them SHALL NOT cost the rest of the answer.

#### Scenario: Part of the day
- **WHEN** an answer has only some of these values, or one in another form
- **THEN** the others are stored, and nothing is made up for the missing one

#### Scenario: No stress measured
- **WHEN** all parts of stress are zero or missing
- **THEN** none is stored

### Requirement: New values from stored originals
After an update that reads more, the system SHALL parse the stored originals again by itself, without asking Garmin. It SHALL go on after an interruption.

#### Scenario: Update of a running service
- **WHEN** originals were parsed by an older version that took less from them
- **THEN** the new values appear for the past, and values, totals and sessions from before stay as they are

#### Scenario: Second run
- **WHEN** all originals have been read again
- **THEN** the next run changes nothing

### Requirement: Pulse that Garmin put away
The operator SHALL be able to ask Garmin to bring back the pulse over the day for chosen days, because Garmin answers older days with the resting pulse only. Days that have it already SHALL be left alone. The requests SHALL keep to the common pace.

#### Scenario: Day comes back
- **WHEN** Garmin accepts the request and gives the values some time later
- **THEN** they are stored for that day, and the days that had them are not asked for

#### Scenario: Garmin refuses
- **WHEN** Garmin does not accept the request
- **THEN** the run ends at once with the reason, and nothing stored is changed

#### Scenario: Nothing comes back
- **WHEN** Garmin accepts the request but gives no values
- **THEN** the run ends after a while and says how many days came back
