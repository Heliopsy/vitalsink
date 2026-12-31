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

#### Scenario: Names in an old encoding
- **WHEN** the names in an archive are not valid UTF-8
- **THEN** it is refused with a hint to make the ZIP file again

#### Scenario: Path outside
- **WHEN** an entry is named `../x` or `/x`
- **THEN** the archive is refused

### Requirement: Originals of an import
The system SHALL store the parts of a file as original messages before it parses them, and small enough to parse one at a time.

#### Scenario: Better parser later
- **WHEN** the operator reads the messages again after an update
- **THEN** the imported values are corrected without the file

### Requirement: Everything about health is kept
The system SHALL store all health data of a file, also types that it cannot show yet, as originals that a later version can read without the file. This SHALL include what a profile says about birth date, sex, height and weight. It SHALL NOT store what is not about health, such as friends, messages, purchases and settings of an app.

#### Scenario: Type without a place
- **WHEN** a file has food, cycle, electrocardiograms or documents of doctors
- **THEN** they are stored, the result names them as kept but not shown, and the download of the person has them

#### Scenario: Not about health
- **WHEN** a file has friends, messages or purchases
- **THEN** they are not stored, and the result names them as left out

### Requirement: Same file again
Importing the same data again SHALL add nothing, and an import that was interrupted SHALL continue without repeating what it stored.

#### Scenario: Same file twice
- **WHEN** a person imports a file a second time
- **THEN** there are no new originals, readings or sessions, and the result says that everything was already there

#### Scenario: Later file with more days
- **WHEN** a newer file repeats old days and has new ones
- **THEN** only the new days add values

### Requirement: Never counted twice
Imported data SHALL have sources of its own, so that the same steps from the import, a phone and Garmin are not added up. Without a choice by the person, a live source SHALL come before a file, and the total that a maker formed over all devices before the values of single devices.

#### Scenario: Overlap with live sync
- **WHEN** a file covers days that a phone or Garmin has already sent
- **THEN** the combined value of each day comes from one source, the live one

#### Scenario: File before the live connection
- **WHEN** a person imports a file first and connects the phone on the same day
- **THEN** that day shows the total of the phone, and not the half day in the file

### Requirement: Files are not silent devices
The system SHALL NOT report a source as late if its data came from a file.

#### Scenario: Days after the import
- **WHEN** a file was imported a week ago and the person sent no other one
- **THEN** the dashboards show its source as a file, and not as a problem

### Requirement: Reminder of a new file
A maker sends no new file by itself. For each format of which a person brought in a file, the page of today SHALL say when a new one is due, and SHALL lead to the steps for it. The usual time SHALL be 3 months after the last file. The person SHALL be able to choose another time for each format, or never.

#### Scenario: File gets old
- **WHEN** the last file of a format was read longer ago than the chosen time
- **THEN** the page of today says so and links to the steps for this format

#### Scenario: New file
- **WHEN** a new file of this format is read
- **THEN** the reminder goes away and the time starts again

#### Scenario: Never uploaded
- **WHEN** a person has brought in no file of a format
- **THEN** nothing reminds them of it

#### Scenario: One file was enough
- **WHEN** the person chooses never for a format
- **THEN** nothing reminds them of it any more

### Requirement: Nothing silently wrong
The system SHALL import only values whose unit and time are known. It SHALL count everything else by type and show it with the result, in two lists: what is kept but not shown, and what is not stored.

#### Scenario: Changed column
- **WHEN** a file has a known name but not the expected columns
- **THEN** its rows are counted as kept but not shown, and no value appears

#### Scenario: Damaged part
- **WHEN** one file in the archive is damaged
- **THEN** the others are read, and the result says what is missing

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
- **THEN** they are kept and never shown as measured

### Requirement: Samsung Health and Apple Health
The system SHALL read the ZIP file of the folder that Samsung Health saves with "Download personal data", and the file that the Health app makes with "Export All Health Data", also with names in the language of the phone.

#### Scenario: Two devices on one walk
- **WHEN** the maker gives a total over all devices for a day
- **THEN** this total is shown, and the values of single devices are not added to it

#### Scenario: Names of people
- **WHEN** a Samsung Health file has the name that somebody gave a phone or the name in the profile
- **THEN** these are not stored

### Requirement: Xiaomi Mi Fitness
The system SHALL read steps, distance, heart rate, resting heart rate, oxygen saturation, stress, weight, body fat, sleep with stages, sleep score and workouts from the copy that Xiaomi gives out for Mi Fitness.

#### Scenario: Two rows for one minute
- **WHEN** a minute has a row for a part of it and one for all of it
- **THEN** the larger one counts, and they are not added up

#### Scenario: File with a password
- **WHEN** the ZIP file has a password
- **THEN** it is refused with a hint how to make one without

### Requirement: Garmin
The system SHALL read from the file of "Export Your Data" the heart rate, stress, breathing rate and oxygen saturation over the day and the heart rate variability of each night from the recordings of the watch, and the totals of days, nights with the minutes of each stage, sleep score, training readiness, training load and endurance score. It SHALL NOT store the name and email address, which are also in the names of files.

#### Scenario: Older than the live connection
- **WHEN** a file has the pulse of a day that the key of Garmin did not bring
- **THEN** that day shows the pulse of the file

#### Scenario: Day in both
- **WHEN** the key and the file have the same day
- **THEN** the values of the key are shown, and nothing is added up

#### Scenario: Recording of an unknown type
- **WHEN** a recording has a type that Garmin does not describe
- **THEN** it is kept but not shown

### Requirement: Undescribed data of Garmin
The system SHALL read from the same file the Body Battery over the day, the time of each sleep stage, recovery time, possible race times and acclimation to heat. The documentation SHALL say how the meaning of what Garmin does not describe was found.

#### Scenario: Night in the list and as a recording
- **WHEN** the list and a recording have a night with the same end
- **THEN** they are one night with the time of each stage

#### Scenario: Night of the key without times
- **WHEN** the key gave only the sums of a night, and the file has the same start and end with the time of each stage
- **THEN** the page of that night shows when each stage was

#### Scenario: File imported before
- **WHEN** a version that reads more is installed after the import
- **THEN** it reads the stored originals again, without another upload

### Requirement: Zepp Life
The system SHALL read steps and distance per day, heart rate that was measured by hand, weight, body fat, body water, bone mass, sleep with the minutes of each stage, and workouts from the copy that Huami gives out for Zepp Life, Mi Fit and Zepp.

#### Scenario: Same steps in three tables
- **WHEN** a file has the steps per day, per minute and per walk
- **THEN** only those per day count, and the others are kept but not shown

#### Scenario: Local times without a zone
- **WHEN** a table has times without a time zone, such as the heart rate of the whole day
- **THEN** it is kept but not shown, and the result says why

#### Scenario: Unfinished day
- **WHEN** a later file has more steps for the last day of an earlier one
- **THEN** the day has the larger total, whichever file comes first

#### Scenario: Nights on another day
- **WHEN** the table with the nights and the table with their minutes disagree about the day
- **THEN** the nights are kept but not shown
