# Security

The service refuses to start with a role that could see every tenant.

| Topic | Approach | Status |
|---|---|---|
| Tenants | Row-level security in PostgreSQL. The service role owns nothing and cannot bypass it | Built |
| Phones | One-time pairing code, then a revocable token per device, stored as a hash | Codes and tokens built, uploads planned |
| Garmin key | Encrypted with AES-256-GCM. The key file is outside the database | Planned |
| Dashboards | Local accounts, or optional OpenID Connect with Kanidm, Authentik and others | Planned. Grafana has one local administrator |
| Network | Ports on localhost only. Phones connect through private HTTPS | Localhost built, HTTPS planned |
| Passwords | Files in `secrets/`, made by `just up`, never in git or container settings | Built |
| Backups | Encrypted every night. Restore is tested before real use | Planned |
| Logs | Ids and counts, never values, keys or pairing codes | Built |

## Outbound traffic

Today: none while running. Installing downloads images and Go modules.

Planned: Garmin, and whatever the operator configures: an identity provider, a backup target, Temporal. Nothing else.

## Known limits

- Health readings are not encrypted inside the database. Encrypt the disk.
- Whoever runs the server can read everyone's data.
- Disabling someone in the identity provider does not stop their phone. Revoke its token too.
- A phone app from a store cannot be proven to match its public source.
