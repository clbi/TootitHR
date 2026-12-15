# TootitHR

**HR for a company of a few hundred people.** TootitHR keeps the register of
employees and consultants, the organisation, absence and leave, onboarding
and offboarding, documents and reviews. It ships as a single Go binary with
a Postgres database, the same way as ProWiki. You run it yourself and your
data stays yours; sign-in works with Entra ID, Keycloak or built-in accounts.

Status: the platform (sign-in, roles, audit log, encrypted backups, settings,
deployment) is in place; the HR modules are being built, see
[the plan](docs/plan.md).

## Development

Needs Go 1.26, Node 22 and Docker (for Postgres).

```sh
make build   # frontend and bin/tootithr
make test    # go test and vitest
make lint    # go vet, gofmt, oxlint and tsc
make db      # Postgres in docker compose
make run     # Go server on :8080 against that database
make dev     # Vite dev server with hot reload, proxying to make run
make sqlc    # regenerate internal/db/dbq after changing queries or migrations
```

Database tests run when `TOOTITHR_TEST_DATABASE_URL` is set, for example
`TOOTITHR_TEST_DATABASE_URL=postgres://tootithr:tootithr@localhost:5432/tootithr?sslmode=disable make test-go`.
Each test gets its own schema.

## Running

```sh
docker compose --profile app up --build   # Postgres and TootitHR on http://localhost:8080
```

The binary has four commands: `tootithr serve` (default), `tootithr migrate`,
`tootithr backup` and `tootithr version`. Configuration is read from the environment:

| Variable | Default | |
|---|---|---|
| `TOOTITHR_DATABASE_URL` | (required) | Postgres URL; `DATABASE_URL` is used when unset |
| `TOOTITHR_DATABASE_SCHEMA` | `tootithr` | Schema that holds TootitHR's tables |
| `TOOTITHR_MIGRATE_ON_START` | `true` | Apply migrations when the server starts |
| `TOOTITHR_HTTP_ADDR` | `:8080` | Listen address; `PORT` is used when unset |
| `TOOTITHR_BASE_URL` | `http://localhost:8080` | Public URL, for links and sign-in redirects |
| `TOOTITHR_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `TOOTITHR_LOG_FORMAT` | `json` | `json` or `text` |
| `TOOTITHR_SHUTDOWN_TIMEOUT` | `15s` | Time for requests in flight on SIGTERM |
| `TOOTITHR_DEV_MODE` | `false` | Development helpers (`POST /auth/dev-login`); never in production |
| `TOOTITHR_LOCAL_ACCOUNTS` | on without OIDC | Email and password accounts stored in TootitHR |
| `TOOTITHR_BOOTSTRAP_ADMIN_EMAIL` | | Always an admin; with local accounts the server logs a link to set its password |
| `TOOTITHR_SECRET_KEY` | | Encrypts passwords and keys saved under Settings; without it only plain settings can be saved there |
| `TOOTITHR_SESSION_TTL` | `168h` | How long a session lasts without activity |
| `TOOTITHR_OIDC_PROVIDERS` | | Comma-separated provider ids, each configured as below |

Everything from sign-in (`TOOTITHR_LOCAL_ACCOUNTS`, `TOOTITHR_SESSION_TTL`, the
OIDC providers), email, S3 and backups can instead be set by an admin
under **Settings** in the app. Those settings are saved in Postgres
(secrets encrypted with `TOOTITHR_SECRET_KEY`, which must stay the same) and
take effect at once. An environment variable that is set wins and locks its
setting in the app. The variables in the table above from the database URL
to the secret key stay environment-only, since the server needs them before
it can read the database or to let anyone sign in at all. If the saved
settings stop making a valid configuration (such as after the secret key
changed), the server logs why and starts with the environment alone.

Each OIDC provider `<ID>` is set with `TOOTITHR_OIDC_<ID>_TYPE` (`entra`,
`keycloak` or `generic`; defaults to the id), `_ISSUER` (or `_TENANT_ID` for
Entra), `_CLIENT_ID`, `_CLIENT_SECRET`, and optionally `_NAME`, `_SCOPES` and
`_TRUST_EMAIL`. Register `<TOOTITHR_BASE_URL>/auth/callback/<id>` as the
redirect URI. Example for Entra ID:

```sh
TOOTITHR_OIDC_PROVIDERS=entra
TOOTITHR_OIDC_ENTRA_TENANT_ID=<directory id>
TOOTITHR_OIDC_ENTRA_CLIENT_ID=<application id>
TOOTITHR_OIDC_ENTRA_CLIENT_SECRET=<secret>
```

A sign-in links to an existing user only by a verified email, and a user who
already signs in through one provider is never taken over by another.

Uploaded documents are stored in Postgres, so a backup of the database is
complete. An S3-compatible bucket (`TOOTITHR_S3_ENDPOINT`, `TOOTITHR_S3_REGION`,
`TOOTITHR_S3_BUCKET`, `TOOTITHR_S3_ACCESS_KEY_ID`, `TOOTITHR_S3_SECRET_ACCESS_KEY`,
and optionally `TOOTITHR_S3_PREFIX` and `TOOTITHR_S3_PATH_STYLE`) can hold backups.

Backups: set `TOOTITHR_BACKUP_TARGET` (`folder` with `TOOTITHR_BACKUP_DIR`, or
`s3` for the bucket) and `TOOTITHR_BACKUP_PASSPHRASE` for an encrypted
backup every day at `TOOTITHR_BACKUP_HOUR` (UTC, default 2), keeping
`TOOTITHR_BACKUP_KEEP` (7). `tootithr backup run|list|restore` works from the
command line; see [Backups](docs/backup.md).

Email (invitations, reminders) needs an SMTP server:
`TOOTITHR_SMTP_HOST`, `TOOTITHR_SMTP_FROM` (such as `TootitHR <tootithr@example.com>`),
`TOOTITHR_SMTP_PORT` (587), `TOOTITHR_SMTP_TLS` (`starttls`, `tls` or `none`) and,
if the server wants them, `TOOTITHR_SMTP_USERNAME` and `TOOTITHR_SMTP_PASSWORD`.
Without `TOOTITHR_SMTP_HOST` no email is sent.

`/healthz` answers while the process runs; `/readyz` also checks the
database and fails while the server shuts down.

Deploying: [Fly.io](docs/deploy/fly.md) (production), [own server with Proxmox](docs/deploy/proxmox.md), [Supabase Postgres](docs/deploy/supabase.md).

## Documentation

- [Plan and parallel tracks](docs/plan.md)
- [Architecture decisions](docs/adr/README.md)
- [Glossary](CONTEXT.md)
- [Permissions](docs/permissions.md)
- [Backups](docs/backup.md)
