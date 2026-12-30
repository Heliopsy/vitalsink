# Install

Starts the database, the service with the web app, and Grafana.

## Needs

- Linux with rootless Podman 5
- Docker Compose 2.40 or newer. `podman compose` uses it, Docker itself is not needed
- `just`, `openssl` and `git`

Tested on Ubuntu 26.04 only:

```sh
sudo apt install podman just openssl git
sudo apt install --no-install-recommends docker-compose-v2
systemctl --user enable --now podman.socket
```

Without `--no-install-recommends`, the second line also installs Docker. The last one lets Compose talk to Podman.

## Start

```sh
git clone https://github.com/heliopsy/vitalsink.git
cd vitalsink
just up
```

The first run downloads the images, builds the service and creates passwords in `secrets/`. That takes a few minutes. Later runs keep the passwords. The command returns when everything is healthy and prints the addresses.

| Service | Address | Sign-in |
|---|---|---|
| vitalsink | `http://127.0.0.1:8080` | a person and their password, see [web app](web-app.md) |
| Grafana | `http://127.0.0.1:3001` | `admin`, password in `secrets/grafana_password` |
| PostgreSQL | not reachable from outside the containers | |

If something fails, `podman compose logs` shows why. See also [Troubleshooting](troubleshooting.md).

Both ports answer on this machine only. To change them, put this in a file named `.env` and run `just up` again:

```sh
VITALSINK_PORT=8081
GRAFANA_PORT=3002
```

Next steps:

1. Set up [backups](backup.md), before any real data arrives.
2. Set up [private HTTPS](network.md) for the phones.
3. Add people and devices with `just admin`, see [Operating](operating.md).
4. Bring in [old data](backfill.md).
5. Give people access to their charts with `just admin dashboards password <name>`, see [Dashboards](dashboards.md).

## Use the ready image

`just up` builds the image itself. To download the one of a version instead, use the files of the same version and name the image in `.env`, before `just up`:

```sh
git checkout v0.17.0
echo 'VITALSINK_IMAGE=ghcr.io/heliopsy/vitalsink:0.17.0' >> .env
```

It is made for amd64 and arm64. GitHub builds it from the tag and signs where it comes from. To check that, with GitHub CLI 2.49 or newer:

```sh
gh attestation verify oci://ghcr.io/heliopsy/vitalsink:0.17.0 --repo Heliopsy/vitalsink
```

For an update, change both to the new version. The arm64 image was built but not yet tried on such a machine.

## Update

```sh
git pull
just up
```

If the update changes the database, `just up` makes a [backup](backup.md#before-updates) first, and stops if that fails. More in [Updating](upgrading.md).

Each build leaves the image of the one before, about 1.6 GB, some of it shared. `podman image prune` removes all images on this machine that have no name.

## Size

Measured with a year of invented data for five people, 690,000 readings with a pulse every 5 minutes. A real watch can send much more.

| Part | Memory | |
|---|---|---|
| vitalsink | 23 MB | |
| PostgreSQL | 254 MB | 491 MB of data, plus up to about 1 GB for its log |
| Grafana | 266 MB | |

At rest all three together use about 4 percent of one processor core. The summaries and insights of that year took 6 seconds.

## Stop

`just down` stops everything and keeps the data. `podman compose down -v` also deletes the data for good.

## Secrets

Which of them you must keep is in [Backups](backup.md#what-to-keep-and-where). Do not delete the folder: passwords are set in the database and in Grafana on the first start only, so new files do not match old data.

The files are readable by all users inside the folder because the containers run as other users. The folder itself is open to you only, so do not move the files out of it.

## Start after a reboot

Containers stop when you log out or reboot. To keep them running and start them again:

```sh
systemctl --user enable podman-restart.service
loginctl enable-linger
```
