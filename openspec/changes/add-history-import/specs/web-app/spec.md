## ADDED Requirements

### Requirement: Bring in old data
The web app SHALL have one page that says for every supported source how to get older data: the steps, a link to the maker, how long it takes, how long the file can be fetched, what arrives and what does not. The upload SHALL be on the same page. For sources that need no file it SHALL link to the steps to connect them.

#### Scenario: First visit
- **WHEN** a person without data opens Today
- **THEN** a link leads to this page

#### Scenario: Format that cannot be read
- **WHEN** a source offers a file that the system cannot read, such as the export of Health Connect
- **THEN** the page says so and names a way that works, if there is one

#### Scenario: No JavaScript
- **WHEN** the browser runs no scripts
- **THEN** reading the steps, uploading and seeing the result still work
