## Purpose
Keep the health data of several people apart on one install, including when application code has a bug.

## ADDED Requirements

### Requirement: Tenant isolation in the database
The database SHALL refuse to return or change rows of any tenant other than the one the current request belongs to.

#### Scenario: Query without a tenant filter
- **WHEN** the service runs a query for tenant A that has no tenant condition
- **THEN** only rows of tenant A are returned

#### Scenario: No tenant set
- **WHEN** a query runs without a tenant
- **THEN** no health rows are returned

#### Scenario: Direct access to a partition
- **WHEN** the service role queries a monthly partition directly
- **THEN** the database denies access

### Requirement: Tenant administration
The operator SHALL be able to create, list, export and delete tenants from the command line.

#### Scenario: Delete a tenant
- **WHEN** the operator deletes a tenant and confirms its name
- **THEN** its live data and credentials are removed, and the operator is told that older backups still hold them until they expire

### Requirement: Upload credentials
Each device SHALL have its own credential, stored only as a hash, that can upload data for one tenant and nothing else.

#### Scenario: Revoked device
- **WHEN** a revoked credential is used
- **THEN** the upload is refused with 401 and nothing is stored

### Requirement: Single-use pairing
Pairing codes SHALL work once, expire after 20 minutes and lock after repeated wrong attempts.

#### Scenario: Code used twice
- **WHEN** a second device uses a code that was already redeemed
- **THEN** pairing fails without saying why
