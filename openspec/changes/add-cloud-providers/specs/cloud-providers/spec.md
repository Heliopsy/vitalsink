## Purpose
Connect accounts at wearable makers that share data only through their own cloud, one optional adapter per provider.

## ADDED Requirements

### Requirement: Own developer app
Each provider SHALL be connected with a developer app registered by the operator. Data SHALL NOT pass through a shared service.

#### Scenario: Provider not configured
- **WHEN** no client id is set for a provider
- **THEN** that provider cannot be connected and is never contacted

### Requirement: Safe connection
The connection flow SHALL be bound to the tenant that started it, expire after 10 minutes and work once.

#### Scenario: Callback replayed
- **WHEN** the same callback arrives twice
- **THEN** the second one is refused

### Requirement: Token renewal
Refresh tokens SHALL be stored encrypted, and renewed without two jobs using the same token.

#### Scenario: Access withdrawn
- **WHEN** the person withdraws access at the provider
- **THEN** syncing stops, the status asks for a new connection and stored data remains

### Requirement: Clear failure reasons
The status SHALL tell apart a dead connection, a missing permission, a lapsed membership, a plan limit and a temporary fault. Only a dead connection or missing permission SHALL ask for a new connection.

#### Scenario: One type outside the plan
- **WHEN** a provider refuses one data type because of the plan
- **THEN** all other types still sync and the refused type is named

### Requirement: Works without a public address
Every provider SHALL work with scheduled pulls alone.

#### Scenario: Private install
- **WHEN** the server cannot be reached from the internet
- **THEN** new data still arrives on the next pull

### Requirement: Provider terms
Limits set by a provider's terms SHALL be enforced per source.

#### Scenario: Strava and AI access
- **WHEN** an AI client asks for workouts
- **THEN** Strava data is left out and the answer says so
