## Purpose
Let people sign in to the dashboards with an identity provider they already run, such as Kanidm or Authentik, without making one a requirement.

## ADDED Requirements

### Requirement: Optional OpenID Connect
Dashboard sign-in SHALL support a standard OpenID Connect provider, using the authorization code flow with PKCE. It SHALL be off by default.

#### Scenario: No provider configured
- **WHEN** no identity provider is set
- **THEN** local sign-in works and no provider is contacted

#### Scenario: Kanidm or Authentik
- **WHEN** the operator enters the provider address, client id and secret file
- **THEN** users can sign in with that provider

### Requirement: Groups decide the tenant
Provider groups SHALL be mapped to tenants explicitly. A user without a mapped group SHALL be refused.

#### Scenario: User without a group
- **WHEN** a valid user has no mapped group
- **THEN** sign-in fails and no data is shown

#### Scenario: User moved to another group
- **WHEN** a user's group changes
- **THEN** the next sign-in gives access to the new tenant only

### Requirement: No administrator rights through groups
Signing in through the provider SHALL NOT grant server administrator rights.

#### Scenario: Provider administrator
- **WHEN** an administrator of the identity provider signs in
- **THEN** they get only the access mapped to their groups

### Requirement: Emergency access
One local administrator account SHALL keep working when the identity provider is down.

#### Scenario: Provider offline
- **WHEN** the identity provider cannot be reached
- **THEN** the local administrator can sign in, and phone uploads and Garmin sync continue
