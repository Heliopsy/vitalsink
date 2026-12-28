# Security

The service refuses to start with a role that could see every tenant.

| Topic | Approach | Status |
|---|---|---|
| Tenants | Row-level security in PostgreSQL. The service role owns nothing and cannot bypass it | Built |
| Deleting | The service role cannot delete originals or readings. It can only call two functions that check the tenant's setting and the age themselves | Built |
| Phones | One-time pairing code, then a revocable token per device, stored as a hash | Codes and tokens built, uploads planned |
| Garmin key | Encrypted with AES-256-GCM. The key file `secrets/garmin_secret` is outside the database. The operator role can enter a key but not read it, not even encrypted | Built |
| Dashboards | One organization and one read-only database login per tenant, see [Dashboards](dashboards.md). Local accounts, or optional [OpenID Connect](single-sign-on.md) | Built |
| Network | Ports on localhost only. Phones connect through private HTTPS | Localhost built, HTTPS planned |
| Passwords | Files in `secrets/`, made by `just up`, never in git or container settings | Built |
| Backups | Encrypted every night. Restore is tested before real use | Planned |
| Logs | Ids and counts, never values, keys or pairing codes | Built |

## Deleting health data

`expire_originals` and `expire_readings` are the only way to delete health data without deleting the tenant. They belong to `vitalsink_retention`, a role without login that sees only the current tenant. They decide by the setting in the database, which only the operator can change, never by what the caller says. So a bug in the service cannot delete recent data, or data of a tenant without retention.

A `DELETE` right for the service with a policy on the age would be simpler. But a policy cannot make sure that the summaries are right and frozen in the same step.

The service cannot change or delete frozen summaries, or reopen a deleted day.

## Outbound traffic

While running: `https://personal.connectapi.garmin.com`, only for tenants with a [Garmin key](garmin.md). The address is fixed in the code and redirects are not followed. Installing downloads images and Go modules.

Planned: whatever the operator configures: an identity provider, a backup target, Temporal. Nothing else.

## Known limits

- Health readings are not encrypted inside the database. Encrypt the disk.
- Whoever runs the server can read everyone's data.
- Disabling someone in the identity provider does not stop their phone. Revoke its token too.
- A phone app from a store cannot be proven to match its public source.
