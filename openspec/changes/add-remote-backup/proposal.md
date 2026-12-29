## Why

A backup on the same machine does not survive its loss, and copies work only to a mounted folder or over ssh today. In a cluster neither is at hand. Some data cannot be fetched again: Garmin puts the detailed pulse of older days away, and phones keep only a limited time.

## Status

Proposal only. Comes first among the proposals.

## What Changes

1. Encrypted backups can go to any storage with the S3 interface, for example Backblaze B2, Garage or Ceph.
2. A schedule for Kubernetes next to the one for a single machine.
3. A regular test that a stored backup opens and restores.

## Capabilities

### New Capabilities

- `remote-backup`: encrypted copies in object storage, their age and their test

### Modified Capabilities

None. `operations` keeps the backup on the machine and its restore.

## Impact

- The storage provider learns when a backup is made and how large it is. It cannot read it.
- Only the public key is on the server. Who loses the private key loses all backups, so setup has to check once that the owner has it.
- The access key should write new files but not delete or overwrite old ones. Old backups are removed by a rule of the storage.
- One new outbound host, which the operator chooses. Off until it is set.
- A restore test with real data needs the private key, so it cannot run on the server. The regular test covers size, age and checksum there, and the full restore runs where the key is.
