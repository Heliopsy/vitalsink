## Purpose
Run the service on one small machine, reachable only privately, with backups that are known to work.

## ADDED Requirements

### Requirement: Rootless deployment
The system SHALL run with rootless Podman using three long-running containers with pinned image versions.

#### Scenario: Clean machine
- **WHEN** the operator follows the setup guide
- **THEN** all containers become healthy without root

### Requirement: Published image
The system SHALL publish a public image for amd64 and arm64 with every version, built from a tagged commit that passed all checks, with signed proof of its origin and the licences of what it contains.

#### Scenario: Ready image
- **WHEN** the operator names a published version in the settings
- **THEN** the service starts from that image and nothing is built

#### Scenario: Untested commit
- **WHEN** a tag points to a commit that did not pass the checks or is not on the main branch
- **THEN** no image is published

### Requirement: Selectable job engine
The operator SHALL be able to choose River or Temporal for background jobs. River SHALL be the default and need no extra service.

#### Scenario: Default install
- **WHEN** no engine is configured
- **THEN** jobs run on River and no Temporal server is contacted

#### Scenario: Change of engine
- **WHEN** the operator stops the service, selects the other engine and starts it again
- **THEN** unfinished work is completed and no reading is lost or duplicated

#### Scenario: Temporal unreachable
- **WHEN** Temporal is selected but cannot be reached
- **THEN** phone uploads are still stored, and the status output reports that jobs are waiting

### Requirement: Private by default
All ports SHALL listen on localhost only, and phones SHALL connect over HTTPS through a private network.

#### Scenario: Scan from the local network
- **WHEN** another device scans the host's address
- **THEN** no service port answers

### Requirement: No telemetry
The system SHALL contact only Garmin and the services the operator configured, such as an identity provider, a backup target or Temporal. Grafana's usage reports, update checks and online avatars SHALL be off.

#### Scenario: Outbound traffic check
- **WHEN** traffic is recorded during a normal sync
- **THEN** the only external destinations are Garmin hosts and those the operator configured

### Requirement: Encrypted backups
The system SHALL make an encrypted database backup every night and support a copy on another device. The backup key SHALL NOT be stored in the backup.

#### Scenario: Backup fails
- **WHEN** no backup succeeded for 48 hours
- **THEN** the status output and dashboard show a warning

### Requirement: Proven restore
Restoring a backup into an empty install SHALL be tested before real data is connected.

#### Scenario: Restore test
- **WHEN** a backup is restored
- **THEN** row counts and checks match the original and tenants stay isolated

### Requirement: Visible status
The operator SHALL be able to see the last success, errors and data size per source, without health values.

#### Scenario: Silent source
- **WHEN** a source sends nothing for longer than its expected interval
- **THEN** it is shown as stale
