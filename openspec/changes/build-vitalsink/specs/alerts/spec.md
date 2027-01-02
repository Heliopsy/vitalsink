## Purpose
Tell a person when something needs attention, on their own phone or computer, without revealing health data.

## ADDED Requirements

### Requirement: Selectable alerts
A person SHALL be able to turn on messages for sources that stopped sending, for a Garmin key that no longer works, for a new week that is ready, and for a new export file that is due. All SHALL be off by default. What counts as silent SHALL follow how often the source usually sends. A source that only comes from files, or whose device was blocked, SHALL never cause a message.

#### Scenario: Source stops
- **WHEN** a source is silent for much longer than its usual breaks
- **THEN** one message is sent, and one more when it sends again

#### Scenario: Short break
- **WHEN** a phone that sends every hour is silent for a night
- **THEN** no message is sent

#### Scenario: Weekly scale
- **WHEN** a source usually sends once a week
- **THEN** a few silent days cause no message

#### Scenario: Phone that carries a watch
- **WHEN** a phone stops sending and with it the watch behind it
- **THEN** there is one message about the phone, and none about the watch

#### Scenario: Garmin refuses the key
- **WHEN** the Garmin key has ended or is no longer accepted
- **THEN** one message is sent, until a new key works

#### Scenario: New week
- **WHEN** it is Monday, 8 in the morning or later where the person lives, and the last 7 days have data
- **THEN** one message leads to the page of the week

#### Scenario: New file is due
- **WHEN** the last file of a format is older than the time that the person chose for it
- **THEN** one message names the maker and the date of the last file, and it comes again only after the same time without a new file

### Requirement: Private messages
Messages SHALL NOT contain health values. They MAY name a source and when it last sent.

#### Scenario: Week
- **WHEN** the week is announced
- **THEN** the message holds no figure of it

### Requirement: Delivery to browsers
Messages SHALL be sent with the Web Push standard, encrypted for the browser that gets them, and only to the services that browsers use. The server SHALL refuse any other address and SHALL NOT follow redirects. Keys and addresses SHALL be stored encrypted. A person SHALL see which browsers get messages, be able to remove each, and send a test.

#### Scenario: Address in the own network
- **WHEN** a request names an address that is not one of a known service
- **THEN** it is refused, and nothing is sent there

#### Scenario: Browser has gone
- **WHEN** the service says that a browser no longer wants messages
- **THEN** the browser is removed from the list

#### Scenario: No connection
- **WHEN** no service can be reached
- **THEN** the message is tried again until one browser got it

### Requirement: Silence on the page
The page of today SHALL say which sources stopped sending, for everybody and without a setting. This SHALL cause no traffic to other hosts.

#### Scenario: Phone stopped
- **WHEN** a phone is silent for much longer than usual
- **THEN** the page of today says so and since when, and links to the devices
