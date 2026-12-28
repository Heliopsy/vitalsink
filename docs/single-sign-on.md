# Single sign-on

Lets people sign in to Grafana with Kanidm, Authentik or another OpenID Connect provider. It is optional and off by default. Phones and uploads never use it.

Tested with synthetic users on Grafana 13.4.1, Kanidm 1.12.4 and Authentik 2026.11.1. The test used a private certificate authority and Grafana over plain HTTP on one machine, not a public address.

## How it works

You list which group sees which tenant. At every sign-in Grafana reads the groups of the person and gives them the dashboards of these tenants, as Viewer.

- Somebody without a listed group is refused.
- Somebody who changed groups loses the old tenant at the next sign-in. A session ends after one day at most.
- No group makes anybody an administrator.
- The local administrator and the local accounts of the tenants keep working, also while the provider is down.

## 1. Prepare

- The provider must be reachable by HTTPS from the Grafana container and from the browsers.
- Grafana needs the address people open in their browser, `https://grafana.example.com` below. See [Private HTTPS](network.md).
- The tenants must exist: `just admin tenant list`.

The redirect address is always `https://grafana.example.com/login/generic_oauth`.

## 2a. Kanidm

As a member of `idm_admins`, for a tenant called `anna`:

```sh
kanidm group create vitalsink_anna
kanidm group add-members vitalsink_anna anna
kanidm system oauth2 create vitalsink "Health dashboards" https://grafana.example.com
kanidm system oauth2 add-redirect-url vitalsink https://grafana.example.com/login/generic_oauth
kanidm system oauth2 update-scope-map vitalsink vitalsink_anna openid profile email groups
kanidm system oauth2 show-basic-secret vitalsink
```

Repeat the group and the scope map for every tenant. In `.env`:

```sh
COMPOSE_FILE=compose.yaml:deploy/sso.yaml
GRAFANA_URL=https://grafana.example.com
SSO_NAME=Kanidm
SSO_CLIENT_ID=vitalsink
SSO_AUTH_URL=https://idm.example.com/ui/oauth2
SSO_TOKEN_URL=https://idm.example.com/oauth2/token
SSO_USERINFO_URL=https://idm.example.com/oauth2/openid/vitalsink/userinfo
SSO_GROUPS="vitalsink_anna@idm.example.com:vitalsink-anna:Viewer"
```

Kanidm sends the full group name with its domain.

## 2b. Authentik

1. **Directory, Groups**: create `vitalsink-anna` and add the person.
2. **Applications, Applications, Create with Provider**: name `Health dashboards`, slug `vitalsink`.
3. Provider type **OAuth2/OpenID**, client type **Confidential**, grant type authorization code, redirect URI **Strict** with `https://grafana.example.com/login/generic_oauth`. Choose a signing key. Keep the default scopes `openid`, `email` and `profile`. The groups are part of `profile`.
4. Copy the client ID and the client secret.

These settings were made through the API of Authentik in the test, so names in its web pages may differ slightly. In `.env`:

```sh
COMPOSE_FILE=compose.yaml:deploy/sso.yaml
GRAFANA_URL=https://grafana.example.com
SSO_NAME=Authentik
SSO_CLIENT_ID=<client ID>
SSO_AUTH_URL=https://auth.example.com/application/o/authorize/
SSO_TOKEN_URL=https://auth.example.com/application/o/token/
SSO_USERINFO_URL=https://auth.example.com/application/o/userinfo/
SSO_GROUPS="vitalsink-anna:vitalsink-anna:Viewer"
```

## 2c. Other providers

Take the three addresses from `<issuer>/.well-known/openid-configuration`. The provider must support PKCE with S256 and send the claims `preferred_username` and `groups`, a list of names. Set `SSO_SCOPES` if it needs other scopes than `openid profile email groups`.

## 3. Turn it on

Write the client secret to a file and start again:

```sh
(umask 077; cat > secrets/sso_client_secret)   # paste, Enter, Ctrl+D
chmod 644 secrets/sso_client_secret
just up
```

The file must be readable inside the container. The folder `secrets/` itself is closed to other users.

To turn it off, remove `COMPOSE_FILE` from `.env` and run `just up`.

## The list of groups

`SSO_GROUPS` has entries separated by spaces, each `<group>:vitalsink-<tenant>:Viewer`:

```sh
SSO_GROUPS="family-anna:vitalsink-anna:Viewer family-ben:vitalsink-ben:Viewer parents:vitalsink-anna:Viewer"
```

- Always write `Viewer`. An `Editor` can change dashboards, an `Admin` also the data source and the members.
- **Every tenant in the list must exist.** One wrong name, and Grafana refuses everybody who signs in with the provider. This is on purpose: a typing error locks people out, and never lets anybody in.
- So remove the entry before you delete a tenant, and create a tenant before you add its entry. A new tenant works about a minute after it was created.
- Do not use `*` as a group. It means everybody.

## When something is wrong

| What you see | Reason |
|---|---|
| `IdP did not return a role attribute` | The person has no listed group, or an entry names a tenant that does not exist |
| `Login failed` after switching to another provider | The account from the old provider has the same email address. Delete it in Grafana as administrator: Administration, Users, names starting with `sso:` |
| Redirect error at the provider | The address differs from `GRAFANA_URL` plus `/login/generic_oauth` |
| Certificate error in the log of Grafana | A private certificate authority, see below |

For a private certificate authority, make a file `deploy/sso-ca.yaml` and add it to `COMPOSE_FILE`:

```yaml
services:
  grafana:
    environment:
      GF_AUTH_GENERIC_OAUTH_TLS_CLIENT_CA: /etc/sso-ca.pem
    volumes: ["./secrets/sso-ca.pem:/etc/sso-ca.pem:ro"]
```

## Remove a person at once

Taking somebody out of a group counts at the next sign-in, at most a day later. To end access now, delete the `sso:` account in Grafana as well. A phone keeps sending until its token is revoked: `just admin device revoke <device>`, see [Operating](operating.md).
