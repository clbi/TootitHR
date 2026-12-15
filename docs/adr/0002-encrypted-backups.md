# 0002: Encrypted backups made by TootitHR itself

Status: accepted (2026-12-15)

## Context
Managed Postgres often has its own point-in-time recovery, but that does
not cover documents kept in S3, is tied to one provider and is not
under the organisation's own key. The container image holds only the
TootitHR binary, so `pg_dump` is not available. ProWiki solved the same
problem in its ADR 0010; TootitHR ports that design.

## Decision
- TootitHR makes its own logical backup in Go: every table of its schema with
  `COPY ... TO STDOUT` in one repeatable-read, read-only transaction,
  sequence values, and the content of files kept outside Postgres. Tables
  are listed parents first and generated columns are left out.
- The archive is tar, gzip-compressed and encrypted with age using a scrypt
  passphrase recipient (`filippo.io/age`), so the age tool can decrypt a
  backup without TootitHR and tampering or truncation is detected.
- The encrypted stream is uploaded in 32 MB parts to a target, a server
  folder (`TOOTITHR_BACKUP_TARGET=folder`) or the S3 bucket configured for
  files (`s3`), under `backups/<name>/`, followed by an unencrypted
  `index.json` with part sizes and checksums.
- Configuration is environment only, as for the rest of TootitHR:
  `TOOTITHR_BACKUP_PASSPHRASE` (at least 16 characters), `TOOTITHR_BACKUP_HOUR`
  (UTC, daily) and `TOOTITHR_BACKUP_KEEP`. There is no settings UI yet; admins
  see the list and can start a backup through `/api/v1/admin/backups`.
- Runs are rows in `backup_runs`; one runs at a time (advisory lock),
  stale runs fail after ten minutes without progress, and retention deletes
  only the files of successful backups in the current target beyond the
  number to keep. Start, success, failure, deletion and restore go to the
  audit log; failures are also logged at error level.
- `tootithr backup restore` checks the whole backup first, migrates the
  database to the backup's migration, loads all tables in one transaction,
  puts files back in their backend (or into Postgres when that backend is
  not configured, or with `--files-to-db`), and then runs newer migrations.
  `--replace` restores over a database with data, rolling a newer schema
  back with the down migrations first, as in ProWiki.

## Consequences
- Backups work on any Postgres, including Supabase, with no extra tools.
- Losing the passphrase makes the backups useless; it must be kept outside
  TootitHR.
- A restore needs a TootitHR at least as new as the backup, and every
  migration's `Down` section is part of the restore path.
- Backups to the asset bucket share its fate; the docs recommend a folder
  on other storage or a bucket with versioning for real protection.
