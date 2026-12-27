# Install

**Early foundation.** It starts the database, the service and an empty Grafana. It cannot receive or store health data yet, and there are no dashboards. Backups do not exist yet either.

## Needs

Linux with rootless Podman 5, a Compose provider for `podman compose`, `just` and `openssl`. Tested on Ubuntu only.

## Start

```sh
just up
```

The first run builds the image and creates passwords in `secrets/`. Later runs keep them. The command returns when everything is healthy.

| Service | Address | Sign-in |
|---|---|---|
| vitalsink | `http://127.0.0.1:8080/readyz` | none, answers `ok` |
| Grafana | `http://127.0.0.1:3001` | `admin`, password in `secrets/grafana_password` |
| PostgreSQL | not reachable from outside the containers | |

Both ports answer on this machine only. To change them, put this in a file named `.env`:

```sh
VITALSINK_PORT=8081
GRAFANA_PORT=3002
```

Add people and devices with `just admin`, see [Operating](operating.md).

## Stop

`just down` stops everything and keeps the data. `podman compose down -v` also deletes the data for good.

## Secrets

Keep a copy of `secrets/` somewhere safe. Passwords are set in the database and in Grafana on the first start only, so new files do not match old data.

The files are readable by all users inside the folder because the containers run as other users. The folder itself is open to you only, so do not move the files out of it.

## Start after a reboot

```sh
systemctl --user enable podman-restart.service
loginctl enable-linger
```
