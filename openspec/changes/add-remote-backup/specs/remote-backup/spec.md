## Purpose
Keep encrypted copies of all data away from the machine that holds it, and know that they can be used.

## ADDED Requirements

### Requirement: Copy to object storage
The operator SHALL be able to send every backup to storage with the S3 interface. A backup SHALL be encrypted for the public key of the operator before it leaves the machine. It SHALL be off by default.

#### Scenario: Nightly copy
- **WHEN** the nightly backup is ready and storage is set up
- **THEN** the encrypted file is stored there and its checksum is compared

#### Scenario: No public key
- **WHEN** storage is set up without a public key
- **THEN** nothing is sent and the status says what is missing

### Requirement: Stolen server cannot remove copies
The setup guide SHALL use an access key that can add files but not delete or replace them. Old copies SHALL be removed by a rule of the storage.

#### Scenario: Access key is stolen
- **WHEN** somebody uses the access key of the server to delete a copy
- **THEN** the storage refuses, or an earlier version stays available

### Requirement: Age and result of copies
The status SHALL show the last copy that worked, its size and its age, and SHALL warn when it is older than 48 hours.

#### Scenario: Copies fail unnoticed
- **WHEN** no copy worked for 48 hours
- **THEN** the status warns with the reason, without keys or addresses in the log

### Requirement: Restore from storage
The documentation SHALL describe a restore from storage into an empty install, and the project SHALL test it with synthetic data.

#### Scenario: Everything else is lost
- **WHEN** only the storage and the private key are left
- **THEN** the guide leads to an install with all people, originals and values
