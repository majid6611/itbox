# Encrypted backups

## Why
Backups are copied to storage the customer's files are not otherwise on (a NAS,
AWS, another disk). They were stored as ordinary files. The catalogue says
they are encrypted.

## Approaches
- **A. rclone's `crypt`, wrapped around the destination (chosen).** Files and
  names are encrypted before they leave; browsing, single-file restore and
  older versions keep working.
- B. Sealing each backup into encrypted archives: loses browsing and
  single-file restore.

## Design
- ITBox creates a **backup key** (130 random bits) and shows it until the admin
  confirms it is saved. No backup runs before that.
- On a new server the admin enters the old key before restoring.
- The key is kept in `backup_config`, which is never part of a backup.
- Everything is written under `encrypted/` at the destination.
- Backups made before this are still readable while there is no encrypted one;
  they stay unencrypted until deleted.
- Losing the key with the server makes the backups unreadable. There is no
  recovery copy.
- The Dashboard shows the Backup check as failing until the key is saved.
- Over SFTP, names longer than about 175 bytes don't fit once encrypted.
- Not covered: a stolen or broken-into server has the key.
