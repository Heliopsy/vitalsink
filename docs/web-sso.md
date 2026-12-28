# Single sign-on in the web app

Lets people sign in to the web app with Kanidm, Authentik or another OpenID Connect provider. It is optional and off by default: without it, no provider is contacted. For Grafana see [Single sign-on](single-sign-on.md). Both can be on together or alone.

Tested with synthetic people on Kanidm 1.12.4 and Authentik 2026.11.1, with a private certificate authority and the app over plain HTTP on one machine. Not tested behind a real proxy or with other providers.

## How it works

You list which group is which person. The sign-in page then has a second button.

- The groups of the account must lead to exactly one person. With none, or with groups of two people, the sign-in is refused.
- Passwords keep working, also while the provider is down.
- The provider makes nobody an administrator. That stays the local setting `just admin web admin <person> on|off`. But whoever controls the provider can sign in as every person in the list, so also as an administrator in it. To rule that out, leave administrators out of the list.
- A session ends after one day instead of 30, because groups are read only at sign-in.

## 1. Register the address

The provider must know the address to come back to:

```
https://<address of the web app>/login/sso/callback
```

It is the address that people have in their browser, with `https://` and the port if there is one. With several addresses, register each. The app takes it from the request, so your proxy has to keep `Host` or set `X-Forwarded-Host`, and set `X-Forwarded-Proto: https`. Register exact addresses only, no patterns: that is what stops somebody from sending the answer elsewhere.

Grafana and the web app share one client at the provider, with one address each. So `SSO_CLIENT_ID` and `secrets/sso_client_secret` serve both. Kanidm and Authentik can do this.

### Kanidm

If you did the steps for Grafana, only add the address:

```sh
kanidm system oauth2 add-redirect-url vitalsink https://health.example.com/login/sso/callback
```

Otherwise, as a member of `idm_admins`, for a person called `anna`:

```sh
kanidm group create vitalsink_anna
kanidm group add-members vitalsink_anna anna
kanidm system oauth2 create vitalsink "Health" https://health.example.com
kanidm system oauth2 add-redirect-url vitalsink https://health.example.com/login/sso/callback
kanidm system oauth2 update-scope-map vitalsink vitalsink_anna openid profile groups
kanidm system oauth2 show-basic-secret vitalsink
```

Repeat the group and the scope map for each person.

### Authentik

If you did the steps for Grafana, add a second redirect URI to the provider, **Strict**, with the address above.

Otherwise create a group for each person and an application with the slug `vitalsink` as in [Single sign-on](single-sign-on.md#2b-authentik), with the address above instead of the one of Grafana. Choose a signing key, or the sign-in is refused.

### Others

The provider must support PKCE with S256, sign its tokens with a public key method such as RS256 or ES256, and put `groups`, a list of names, into the ID token. Set `SSO_SCOPES` if it does not know the scopes `openid profile groups`.

## 2. Turn it on

In `.env`:

```sh
COMPOSE_FILE=compose.yaml:deploy/sso-web.yaml
SSO_ISSUER=https://idm.example.com/oauth2/openid/vitalsink
SSO_NAME=Kanidm
SSO_CLIENT_ID=vitalsink
SSO_GROUPS="vitalsink_anna@idm.example.com:vitalsink-anna:Viewer"
```

| Setting | Content |
|---|---|
| `COMPOSE_FILE` | With Grafana too: `compose.yaml:deploy/sso.yaml:deploy/sso-web.yaml` |
| `SSO_ISSUER` | Kanidm: `https://idm.example.com/oauth2/openid/<client id>`. Authentik: `https://auth.example.com/application/o/<slug>/`, with the slash at the end. It must be exactly what `<issuer>/.well-known/openid-configuration` says |
| `SSO_NAME` | Text on the button after "Sign in with" |
| `SSO_CLIENT_ID` | From the provider |
| `SSO_GROUPS` | `<group>:vitalsink-<person>:Viewer`, separated by spaces, the same list as for Grafana. The app takes the person from it. Kanidm sends the group name with its domain |
| `SSO_SCOPES` | Usually not needed |

Write the client secret to its file, unless Grafana uses it already, and start again:

```sh
(umask 077; cat > secrets/sso_client_secret)   # paste, Enter, Ctrl+D
chmod 644 secrets/sso_client_secret
just up
```

If an entry in the list cannot be read, the service does not start and says which one. An entry for a person who does not exist lets nobody in.

## When something is wrong

`podman compose logs vitalsink` says why a sign-in was refused, without names, groups or codes.

| Log | Reason |
|---|---|
| `provider not usable` | No connection, or `SSO_ISSUER` differs from what the provider says. The next click tries again |
| `none of 0 groups is linked to a person` | The provider sends no groups. Check the scopes |
| `none of 3 groups is linked to a person` | No group of the account is in `SSO_GROUPS`. Names must match exactly |
| `did not accept the code`, `invalid_client` | Wrong client id or secret |
| `not started in this browser` | It took longer than ten minutes, the page was loaded twice, or the address in the browser changed on the way |

An error about the redirect address on the page of the provider means that the address from step 1 is not registered.

For a private certificate authority, put its certificate alone into a folder such as `secrets/sso-ca/`, readable for all, and add a file like this to `COMPOSE_FILE`. The public authorities stay valid, which Garmin needs.

```yaml
services:
  vitalsink:
    environment:
      SSL_CERT_DIR: /etc/sso-ca
    volumes: ["./secrets/sso-ca:/etc/sso-ca:ro"]
```

## Limits

- Disabling somebody at the provider, or taking a group away, does not end an open session. It ends within a day. To end it now, set a new password: `just admin web password <person>` ends all sessions of that person.
- It also does not stop their phone or Garmin. Revoke the device: `just admin device revoke <id>`, see [Operating](operating.md).
- A password for the web app keeps working too.
- "Sign out" ends the session here, not at the provider. On a shared computer sign out there too, or the button signs in again without asking.
