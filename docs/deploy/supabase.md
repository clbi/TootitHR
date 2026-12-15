# Running on Supabase Postgres

TootitHR uses only plain Postgres (no extensions beyond the built-in
`gen_random_uuid()`), and keeps its tables in its own schema, `tootithr` by
default (`TOOTITHR_DATABASE_SCHEMA`), next to Supabase's own schemas.

## Connection string

In the Supabase dashboard open **Connect** and copy one of these:

| Connection | Port | Use it |
|---|---|---|
| Direct connection | 5432 | Yes, if your host has IPv6 (Fly.io does). |
| Session pooler | 5432 | Yes, from IPv4-only hosts. |
| Transaction pooler | 6543 | No; see below. |

Add `sslmode=require`, for example:

```sh
TOOTITHR_DATABASE_URL='postgres://postgres.abcdefgh:PASSWORD@aws-0-eu-north-1.pooler.supabase.com:5432/postgres?sslmode=require'
```

## Why not the transaction pooler

The transaction pooler hands each transaction to a different server
connection. TootitHR relies on per-connection state: the `search_path` that
points at its schema, a session advisory lock while migrating, and prepared
statements that pgx caches per connection. Use the direct connection or the
session pooler; a single TootitHR server needs only a handful of connections.
