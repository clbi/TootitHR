# 0001: Same stack as ProWiki

Status: accepted (2026-12-15)

## Context
TootitHR is built by the same person and the same agents as ProWiki. ProWiki's
stack works well for this: one small container, Postgres only, fast CI, and
many solved problems (OIDC, audit log, backups, settings in the app). Fidma
already ported that platform into a clean skeleton.

## Decision
- Backend in Go 1.26, one binary, standard library `net/http` routing,
  `pgx`, `goose` migrations embedded, `sqlc`, `slog`.
- Frontend in React 19 + TypeScript + Vite + Tailwind, TanStack Query and
  Router, lucide icons, embedded with `go:embed`.
- Container: multi-stage build, static binary in distroless, non-root.
- PostgreSQL as the only runtime dependency; Supabase works.
- The platform code (auth, audit, backups, settings, S3, email) is copied
  from Fidma and ProWiki and adapted, not shared as a module. The two products can then
  change at their own pace.

## Consequences
- Agents that know ProWiki can work in TootitHR at once.
- Fixes in copied code must be ported by hand between the repos.
