## Purpose
Let people see their health data and manage their own devices and settings in the browser, without Grafana or the command line.

## ADDED Requirements

### Requirement: Sign-in
Every page except the sign-in SHALL need a session. Passwords and sessions SHALL be stored only as hashes, and repeated wrong passwords SHALL be slowed down.

#### Scenario: Not signed in
- **WHEN** somebody opens a page without a valid session
- **THEN** they are sent to the sign-in and see no data

#### Scenario: Guessing
- **WHEN** wrong passwords are entered repeatedly for one name
- **THEN** further attempts for that name are refused for a growing time, whether or not the name exists

#### Scenario: New password
- **WHEN** a password is changed
- **THEN** all other sessions of that person end

### Requirement: Own data only
Pages SHALL read and change data only through the tenant isolation of the database. Administrators SHALL NOT see health data of other people.

#### Scenario: Address of another person's object
- **WHEN** a signed-in person sends the id of another person's device or source
- **THEN** nothing is shown or changed

### Requirement: Today and details
The app SHALL show the latest values with their day, what is unusual, and pages for heart, sleep, activity and body with a selectable period.

#### Scenario: No data yet
- **WHEN** a person has no data
- **THEN** the page says so and leads to connecting a device

#### Scenario: Old value
- **WHEN** the latest value is not from today
- **THEN** its day is shown with it

### Requirement: Devices
People SHALL be able to pair a phone, revoke a device, connect or disconnect Garmin, and see when each last delivered data.

#### Scenario: Pair a phone
- **WHEN** a person adds a phone and the app is opened over HTTPS
- **THEN** a code, a link and a QR code are shown once

#### Scenario: Garmin key
- **WHEN** a person enters a Garmin key
- **THEN** it is checked, stored encrypted and never shown again

### Requirement: Own settings
People SHALL be able to change their password, source order, insights and retention.

#### Scenario: Turn on deletion
- **WHEN** a person sets a retention period
- **THEN** the app first shows what would be deleted and asks for confirmation

### Requirement: People
Administrators SHALL be able to list people, add them and set a new password. Deleting a person SHALL stay a command on the server.

#### Scenario: Not an administrator
- **WHEN** another person sends such a request
- **THEN** the database refuses it

### Requirement: Self-contained pages
The app SHALL load nothing from other hosts and SHALL refuse requests that change something when they come from another site.

#### Scenario: Form on another site
- **WHEN** a page on another site submits a form to the app
- **THEN** nothing changes

### Requirement: Usable on phones
Pages SHALL work on small screens, with a keyboard, and in light and dark mode. Charts SHALL offer their values as text.

#### Scenario: Small screen
- **WHEN** a page is opened at 360 pixels width
- **THEN** it needs no sideways scrolling

### Requirement: Optional single sign-on in the app
The app SHALL support the same optional identity provider as the dashboards, with groups mapped to people. The provider SHALL NOT make anybody an administrator. Because groups are read at sign-in only, a session that came from the provider SHALL end after one day.

#### Scenario: Unmapped user
- **WHEN** a valid user has no mapped group, or groups of more than one person
- **THEN** sign-in is refused

#### Scenario: Provider offline
- **WHEN** the provider cannot be reached
- **THEN** sign-in with a password still works

#### Scenario: Group changed
- **WHEN** a person loses a group at the provider
- **THEN** an open session ends within a day, and the next sign-in is refused
