# Security

The service refuses to start with a role that could see every tenant.

| Topic | Approach | Status |
|---|---|---|
| Tenants | Row-level security in PostgreSQL. The service role owns nothing and cannot bypass it | Built |
| Deleting | The service role cannot delete originals or readings. It can only call two functions that check the tenant's setting and the age themselves | Built |
| Phones | One-time pairing code, then a revocable token per device, stored as a hash | Built |
| Apps | A read-only token per app, made by the person in the web app, shown once and stored as a hash. Optional end, revocable, rate limited. Device tokens cannot read and app tokens cannot upload, see [Read API](read-api.md#tokens) | Built, tested with synthetic data |
| Garmin key | Encrypted with AES-256-GCM. The key file `secrets/garmin_secret` is outside the database. The operator role can enter a key but not read it, not even encrypted | Built |
| Web app | A password per person, stored as a slow salted hash, or [single sign-on](web-sso.md). Pages use the same limited role as the rest of the service, and load nothing from other hosts | Built |
| Dashboards | One organization and one read-only database login per tenant, see [Dashboards](dashboards.md). Local accounts, or optional [OpenID Connect](single-sign-on.md) | Built |
| Network | Ports on localhost only, `just check-ports` proves it. Phones connect through [private HTTPS](network.md) | Localhost built, HTTPS described but not tested with a phone |
| Passwords | Files in `secrets/`, made by `just up`, never in git or container settings | Built |
| Backups | [Encrypted every night](backup.md) with a public key. The private key is never on the machine. `just restore-test` tests the restore | Built, copy over ssh not tested |
| Logs | Ids and counts, never values, keys, tokens or pairing codes. The read API logs neither query strings nor answers | Built |

## Deleting health data

`expire_originals` and `expire_readings` are the only way to delete health data without deleting the tenant. They belong to `vitalsink_retention`, a role without login that sees only the current tenant. They decide by the setting in the database, never by what the caller says. Only the operator can change it, or the person in the [web app](web-app.md#security), through a function that needs their session. So a bug in the service cannot delete recent data, or data of a tenant without retention.

A `DELETE` right for the service with a policy on the age would be simpler. But a policy cannot make sure that the summaries are right and frozen in the same step.

The service cannot change or delete frozen summaries, or reopen a deleted day.

## Downloading health data

Each person can [download all their health data](web-app.md#settings) after signing in. The file is not encrypted and leaves the protection of the server. So whoever gets into an account can take all of its data at once, not only look at pages. vitalsink sends the file straight from the database and stores no copy.

## Programs that read

A person can give another program an [app token](read-api.md#tokens). Whoever holds it can read all health data of that person, at any time, until it ends or is revoked. That is as much as a [download](#downloading-health-data), but it keeps working. Each request runs under row-level security as that person, in a read-only transaction. vitalsink never calls the program: it asks, vitalsink answers.

| Token | Stored as | Can | Cannot |
|---|---|---|---|
| Device | SHA-256 hash in `credential` | Upload to its adapter | Read, upload to another adapter |
| App | SHA-256 hash in `app_token`, prefix `vsr_` | Read everything of its person under `/api/v1/read/` | Upload, change settings, read another person |
| Web session | SHA-256 hash in `web_session` | Everything the person can do in the web app | Anything of another person |

`authenticate_app` finds an app token before the tenant is known, like `authenticate_token` for devices. Only `web_revoke_app`, with the person's session, can revoke one, and nothing can bring it back. Requests are limited per presented token in memory: 60 at once, then one per second.

## Files with old data

An [uploaded file](backfill.md) comes from outside and is not trusted. Its size, the number of its entries and its unpacked size are limited, names that point outside are refused, and nothing is unpacked to disk. It waits in `VITALSINK_IMPORT_DIR` under a name made of ids, readable only for the service, and is deleted after reading. What is about health is stored like any other original, with the same separation of people. Links in a file are never opened.

## Outbound traffic

While running, vitalsink contacts only:

- `https://personal.connectapi.garmin.com`, for tenants with a [Garmin key](garmin.md). The address is fixed in the code and redirects are not followed.
- An identity provider, if you set one: the [web app](web-sso.md) and [Grafana](single-sign-on.md) ask it at sign-in.
- A [Temporal server](job-engine.md), if the operator selected one.
- Your identity provider, if you turned on [single sign-on](web-sso.md). Only when somebody uses that button.
- The message services of browsers, for people who turned on [messages](#messages-to-browsers): hosts of Google, Mozilla, Apple and Microsoft.
- The target for copies of the [backup](backup.md), if you set one. The host sends these, not a container.

`just check-traffic` [lists what the containers contact](network.md#outbound-traffic). Installing downloads images and Go modules.

### Messages to browsers

[Messages](web-app.md#messages) are off until a person turns them on in a browser. The browser then names an address at the service of its maker, and vitalsink sends there.

- **Allowed hosts:** `fcm.googleapis.com`, `*.push.services.mozilla.com`, `*.push.apple.com` and `*.notify.windows.com`, by HTTPS on port 443 only. Any other address is refused, and redirects are not followed.
- **What the service learns:** that this server, with its internet address, sent a message to this browser, when, and roughly how long it is. It cannot read the message, which is encrypted for the browser (RFC 8291).
- **What a message says:** the name of a source and when it last sent, never a health value.
- **Who sends:** each person has a key pair of their own, so the services cannot tell from it who shares a server. As contact, which the standard asks for, they get the address of this project, nothing about you.
- **Stored:** the key pair, the address and the keys of the browser are encrypted with AES-256-GCM, with a key derived from `secrets/garmin_secret`.

If your firewall blocks these hosts, everything else goes on working.

## Known limits

- Health readings are not encrypted inside the database. Encrypt the disk.
- Whoever runs the server can read everyone's data.
- Disabling someone in the identity provider does not stop their phone or their apps. Revoke those tokens too.
- A program that reads data keeps its copy. Revoking its token does not delete what it has already read.
- A phone app from a store cannot be proven to match its public source.
