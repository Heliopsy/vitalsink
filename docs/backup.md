# Backups

A backup is one encrypted file with the whole database: people, devices, originals, readings, summaries, logins and access rules. It is made every night, checked and, if you want, copied to another device.

Set this up before you connect a real phone. `just restore-test` proves on your machine that backup and restore work, with synthetic data.

## What to keep, and where

| What | Where it is made | Keep it | Without it |
|---|---|---|---|
| Private backup key | On another device, see below | In a password manager and on paper. **Never on the vitalsink machine or next to the backups** | The backups are useless, nobody can open them |
| Backup files | `backups/` | On another device, see [copy](#copy-to-another-device) | Health data is lost. A phone can only send again what it still has |
| `secrets/garmin_secret`, once you use [Garmin](garmin.md) | By `just up` | With the private backup key | Only the Garmin keys must be entered again, and messages turned on again in each browser. All other data is fine |
| Passwords in `secrets/` | By `just up` | Not needed for a restore | A new install makes new ones |
| `secrets/android/`, if you built the Android app | See [Android](android.md) | Like a password | The app must be installed and paired again |
| `.env` | By you | A copy is handy | Set ports, adapters and the backup target again |

The backup contains none of these keys. The passwords of the database logins are in it as hashes only.

Grafana's own data is not in the backup: its users, the administrator's password, and dashboards you made by hand. Export those you want to keep.

## Set up

Needs `age`, and `rsync` for the copy: `sudo apt install age rsync`.

1. On **another** device, for example your laptop, install [age](https://github.com/FiloSottile/age) and make a key pair:
   ```sh
   age-keygen -o vitalsink-backup.key
   ```
   It prints the public key, which starts with `age1`. Store the file as described above.
2. On the vitalsink machine, pass on the public key only:
   ```sh
   just backup-setup age1...
   ```
   This writes `secrets/backup_recipient` and starts a timer for 3:00 every night. If the machine was off, it runs after the next start.
3. Make the first backup and look at the result:
   ```sh
   just backup
   just admin status
   ```
4. Copy one backup to the device with the private key and check that it opens:
   ```sh
   age -d -i vitalsink-backup.key vitalsink-<time>.sql.gz.age | gzip -t && echo ok
   ```

The timer belongs to your user. It needs `loginctl enable-linger` to run while you are logged out, and the folder must stay where it is. After moving it, run `just backup-setup` again.

## Settings

In `.env`, without quotes:

| Setting | Default | Meaning |
|---|---|---|
| `VITALSINK_BACKUP_COPY_TO` | none | Where copies go |
| `VITALSINK_BACKUP_KEEP` | `14` | How many backups stay. Those before an update count too |
| `VITALSINK_BACKUP_DIR` | `backups` | Folder on this machine |

## Copy to another device

A backup on the same disk does not survive a broken disk. Choose one:

```sh
# A mounted disk or network folder. It must exist and be on another file system
VITALSINK_BACKUP_COPY_TO=/mnt/usb/vitalsink
# A machine you reach with ssh. It needs rsync too
VITALSINK_BACKUP_COPY_TO=backup@nas.example:/volume/vitalsink
```

For ssh, the key must work without a password prompt, and you must have connected once so that the host is known. Test it with `just backup`.

- Every run also sends earlier backups that are missing on the target.
- A failed copy makes the run fail. `status` warns and keeps the time of the last copy that worked. The backup on this machine still counts.
- Old copies are removed from the target together with the local file. Anything else there stays, also files of an earlier install. If the target was away when a local file was removed, its copy stays until you delete it.
- Whoever takes over the vitalsink machine can delete the copies too. Snapshots on the target protect against that.

The copy was tested with a folder. The route over ssh was not tested against a real second machine.

## Is it working?

`just admin status` shows the last backup, its size, the last copy and the last error. It warns when

- no backup succeeded in the last 48 hours, or
- the last backup or its copy failed. The reason is in `journalctl --user -u vitalsink-backup`.

If the database does not run at night, the error cannot be recorded there. It is then only in the journal, until the 48 hours are over.

## Before updates

`just up` makes a backup first if the update changes the database. Without a working backup, copy included, it stops and changes nothing. To go on without one, at your own risk:

```sh
VITALSINK_SKIP_BACKUP=1 just up
```

An install without tenants has nothing to lose and needs no backup.

## Restore

Only into an empty install, one without tenants. Anything else is refused.

1. Follow [install](install.md) up to `git clone`, on the new machine. Use the version of vitalsink that made the backup or a newer one, never an older one. Do not start anything else yet.
2. Bring the backup file. If you use Garmin, put your copy of `garmin_secret` into the folder `secrets/`, with `chmod 700 secrets` and `chmod 644 secrets/garmin_secret`. Do this before the first start, which would otherwise make a new one.
3. Restore. Without the second part you are asked to paste the private key, which is then not written to disk:
   ```sh
   just restore vitalsink-<time>.sql.gz.age [vitalsink-backup.key]
   ```
4. Set up backups on this machine, with the same public key: `just backup-setup age1...`
5. Write your settings into `.env` and run `just up`.
6. Check `just admin status`, then the [private address](network.md). If the phones find the server under the same address, they go on without pairing.
7. Grafana starts empty, so make its users and dashboards again with `just admin dashboards sync`, and new passwords with `just admin dashboards password <name>`. If you copied the private key to this machine, delete it.

The file is checked completely before anything changes. A wrong key or a damaged file changes nothing. If a restore breaks off later, for example by a power cut, the database is empty and you can repeat it.

To go back to an older backup on the same machine, the current data has to go first. **This deletes everything in vitalsink and Grafana**, so make a last backup before it:

```sh
just backup
podman compose down -v
just restore backups/vitalsink-<time>.sql.gz.age
```

**Restore only files you trust.** Encryption hides the content, but everyone who knows the public key can make a valid file, and a restore runs what is in it.

## When the machine dies

1. Everything up to the last copy is safe. Newer data is gone here, but phones and Garmin usually still have it.
2. If the disk might be in other hands, also revoke the devices after the restore with `just admin device revoke <id>` and pair them again. Make new Garmin keys. The disk held `secrets/` and the unencrypted database.
3. [Restore](#restore) on another machine.
4. A device that was revoked after the last backup works again after the restore. Revoke it again. The same goes for deleted tenants.
5. If devices do not send old data again by themselves, start a full sync in their app.

## How it works

`scripts/backup.sh` runs `pg_dump` inside the database container, so its version always matches, and pipes the result through `gzip` and `age`. Nothing unencrypted touches the disk.

The machine has only the public key and cannot read old backups. To check a new one anyway, the script also encrypts it for a second key, which exists only in memory while the script runs. It reads the finished file back from start to end and looks for the last line of the dump. Only then does the file lose the ending `.partial`. Old backups are removed after that, so the newest good one always stays.

A timer on the host does the work, for three reasons. A job inside the service would need a database role that can read all tenants. A fourth container just for waiting is a waste, and one that is started on demand needs a timer anyway.
