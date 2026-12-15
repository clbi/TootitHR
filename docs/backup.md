# Backups

TootitHR backs itself up: every table of its schema, documents included
(they are kept in Postgres), compressed and encrypted with your passphrase
([ADR 0002](adr/0002-encrypted-backups.md)). No `pg_dump` is needed.

## Turning backups on

| Variable | Default | Meaning |
|---|---|---|
| `TOOTITHR_BACKUP_TARGET` | (off) | `folder` or `s3` |
| `TOOTITHR_BACKUP_DIR` | | Folder for the `folder` target, such as a mounted volume |
| `TOOTITHR_BACKUP_PASSPHRASE` | | At least 16 characters; needed to restore |
| `TOOTITHR_BACKUP_HOUR` | `2` | Hour of the daily backup, UTC |
| `TOOTITHR_BACKUP_KEEP` | `7` | Successful backups kept; older ones are deleted |

The `s3` target uses the bucket from `TOOTITHR_S3_*`, under `backups/`. Keep
the passphrase somewhere other than the server: without it a backup cannot
be read. Prefer a folder on other storage, or a bucket with versioning, so
that losing the database's host does not take the backups with it.

With several replicas, only one makes each backup. A backup that stops
making progress for ten minutes is marked failed. Failures are logged at
error level and written to the audit log.

## Making and listing backups

- Automatically every day at the configured hour (a missed hour is caught
  up within six hours).
- `tootithr backup run` makes one now, in the foreground.
- Admins can start one with `POST /api/v1/admin/backups` and see recent
  ones with `GET /api/v1/admin/backups`.
- `tootithr backup list` lists recent backups.

Each backup is a folder `backups/tootithr-<date>-<time>-<id>/` holding
`part-00001.age`, `part-00002.age` and so on, and `index.json` with the
parts' checksums.

## Restoring

Stop TootitHR, then run with the same `TOOTITHR_DATABASE_URL` and schema as
the server:

```sh
# from the target, by name
tootithr backup restore --name tootithr-20261215-020000-a1b2c3
# from a copied folder, or one file with the parts joined in order
tootithr backup restore --from ./tootithr-20261215-020000-a1b2c3
```

The passphrase comes from `TOOTITHR_BACKUP_PASSPHRASE` or the first line of
standard input. The whole backup is read and checked before the database
is touched. A database that already has users is refused unless you pass
`--replace`, which overwrites everything in it. Then newer migrations run and
TootitHR can start as usual.

Without TootitHR, a backup can be decrypted with the age tool:
`cat part-*.age | age -d | tar -tzv`.
