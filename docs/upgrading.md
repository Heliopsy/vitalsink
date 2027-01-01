# Updating

What changed is in the [changelog](../CHANGELOG.md).

After 0.19.0 the license changed from MIT to AGPL-3.0. To run vitalsink for yourself or others, nothing changes. If you changed the code and others use your version, offer them your source, and let the links on the page **About** lead to it.

## Built on your machine

```sh
git pull
just up
```

## With the ready image

Use the files and the image of the same version. Change both:

```sh
git fetch --tags
git checkout v0.17.0
```

In `.env`:

```sh
VITALSINK_IMAGE=ghcr.io/heliopsy/vitalsink:0.17.0
```

Then run `just up`. How to check where an image comes from is in [Install](install.md#use-the-ready-image).

## What happens

1. If the update changes the database, `just up` makes a [backup](backup.md#before-updates) first. It stops if that fails.
2. The database is changed. This happens once, before the new version starts.
3. If the new version reads more from old data, a job reads the stored originals again in the background. Values appear bit by bit, and nothing is stored twice.

## Check it

```sh
just admin version
just admin status
```

`status` shows failed messages and jobs. The first run of each job is soon after the start.

## Going back

An older version may not understand a database that a newer one has changed. There is no way to undo such a change. To go back, [restore](backup.md#restore) the backup from before the update, with the files of the old version. Data that arrived since then is missing, until the sources send it again.
