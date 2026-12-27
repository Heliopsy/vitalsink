# Security

Mostly planned. Built so far: the first tenant tables with row-level security, separate database roles, ports on localhost, and a Grafana that contacts nobody. The service refuses to start with a role that could see every tenant.

| Topic | Approach |
|---|---|
| Tenants | Row-level security in PostgreSQL. The service role owns nothing and cannot bypass it |
| Phones | One-time pairing code, then a revocable token per device, stored as a hash |
| Garmin key | Encrypted with AES-256-GCM. The key file is outside the database |
| Dashboards | Local accounts, or optional OpenID Connect with Kanidm, Authentik and others |
| Network | Ports on localhost only. Phones connect through private HTTPS |
| Passwords | Files in `secrets/`, made by `just up`, never in git or container settings |
| Backups | Encrypted every night. Restore is tested before real use |
| Logs | Ids and counts, never values or keys |

## Outbound traffic

Garmin, and whatever the operator configures: an identity provider, a backup target, Temporal. Nothing else.

## Known limits

- Health readings are not encrypted inside the database. Encrypt the disk.
- Whoever runs the server can read everyone's data.
- Disabling someone in the identity provider does not stop their phone. Revoke its token too.
- A phone app from a store cannot be proven to match its public source.
