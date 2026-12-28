## Purpose
Bring in years of older data from the files that makers give people with their own data.

## ADDED Requirements

### Requirement: Upload a file
A signed-in person SHALL be able to upload a ZIP file with their data. The system SHALL write it to disk while it arrives, read it in the background, show the progress and then the result, and delete the file afterwards.

#### Scenario: Known file
- **WHEN** a person uploads a file of a supported format
- **THEN** the page shows that it is being read, and later how many values it had and how many were new

#### Scenario: Something else
- **WHEN** the file is not a ZIP file or no supported format
- **THEN** the page says so at once and nothing is stored

#### Scenario: Second file too early
- **WHEN** a person uploads a file while another one of theirs waits or is read
- **THEN** the second one is refused with a reason

#### Scenario: Somebody else
- **WHEN** another person opens the page
- **THEN** they see nothing of this import

### Requirement: Import by command
The operator SHALL be able to import a file for one person with a command, without a limit on its size.

#### Scenario: Large file
- **WHEN** the operator runs the command with a file
- **THEN** the data belongs to the named person and the command prints the same result as the page

### Requirement: Untrusted files
Imports SHALL limit the size of a file, the number of its entries, its unpacked size and the length of a single record, SHALL refuse names that point outside of the archive, and SHALL never write an entry to disk.

#### Scenario: Archive bomb
- **WHEN** an archive unpacks beyond the limit
- **THEN** it is refused and existing data is unchanged

#### Scenario: Path outside
- **WHEN** an entry is named `../x` or `/x`
- **THEN** the archive is refused

### Requirement: Originals of an import
The system SHALL store the parts of a file that it reads as original messages before it parses them, unchanged and small enough to parse one at a time. It SHALL NOT store parts that are personal but not health data.

#### Scenario: Better parser later
- **WHEN** the operator reads the messages again after an update
- **THEN** the imported values are corrected without the file

### Requirement: Same file again
Importing the same data again SHALL add nothing, and an import that was interrupted SHALL continue without repeating what it stored.

#### Scenario: Same file twice
- **WHEN** a person imports a file a second time
- **THEN** there are no new originals, readings or sessions, and the result says that everything was already there

#### Scenario: Later file with more days
- **WHEN** a newer file repeats old days and has new ones
- **THEN** only the new days add values

### Requirement: Never counted twice
Imported data SHALL have sources of its own, so that the same steps from the import, a phone and Garmin are not added up.

#### Scenario: Overlap with live sync
- **WHEN** a file covers days that a phone or Garmin has already sent
- **THEN** the combined value of each day comes from one source

### Requirement: Nothing silently wrong
The system SHALL import only values whose unit and time are known. It SHALL count everything else by type and show it with the result, and also name what it leaves out on purpose.

#### Scenario: Changed column
- **WHEN** a file has a known name but not the expected columns
- **THEN** its rows are counted as not understood and no value is stored

#### Scenario: Personal folders
- **WHEN** an export also holds a profile, friends or purchases
- **THEN** these are not stored, and the result says that they were left out

### Requirement: Google Takeout
The system SHALL read steps, distance, floors, active energy, active minutes, heart rate, resting heart rate, heart rate variability, oxygen saturation, breathing rate, skin temperature, weight, height, body fat, sleep with stages, sleep score and workouts of Google Health and Fitbit, and steps, distance, heart rate, weight, body fat, sleep and workouts of Google Fit.

#### Scenario: Several origins in one file
- **WHEN** a file repeats a minute for the watch and for the app
- **THEN** each origin is a source of its own and nothing is added up

#### Scenario: Value of a day
- **WHEN** a daily value has midnight in UTC as its time
- **THEN** it counts for that calendar day in every time zone

#### Scenario: Estimated energy
- **WHEN** a file has the calories that Google estimates from the profile
- **THEN** they are left out and never shown as measured
