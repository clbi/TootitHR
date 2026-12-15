# TootitHR

HR system for one company of about 200 employees and consultants: people and organisation, absence and leave, onboarding and offboarding, documents, reviews. Single Go binary with an embedded React frontend, backed by Postgres; the platform (sign-in, audit log, backups, settings, deployment, GUI) is built the same way as ProWiki (`clbi/ProWiki`) and was ported from Fidma (`clbi/Fidma`). See `docs/plan.md` and `docs/adr/`.

Never name other HR products in the repository (code, docs, commits, PRs).

## Layout and commands

- `cmd/tootithr`: the binary (`serve`, `migrate`, `backup`, `version`). `internal/`: Go packages. Platform: `auth` (local accounts, OIDC, sessions, roles), `audit`, `backup`, `settings`, `config`, `server`, `httpx`, `db` (goose migrations and sqlc queries compiled into `db/dbq`), `testdb`, `notify` (email), `objstore` (S3), `web` (embedded frontend).
- HR modules: one package per module under `internal/` (for example `internal/employees`), registered in `internal/modules/modules.go`. See `internal/platform` for what a module gets and `docs/plan.md` for the modules and who owns what.
- UI text is Swedish; code, comments and docs are English (deployment guides may be Swedish).
- `internal/apispec/openapi.yaml` is the REST contract for `/api/v1`. Handlers register through `HandleAPI` and write errors with `internal/httpx`. After changing the spec run `npm run gen:api` in `web/` (it writes `web/src/api/schema.gen.ts`); call the API through `web/src/api/client.ts`. Operations marked `x-tootithr-planned` are agreed but not served; a test checks the spec and the routes match both ways.
- Permissions: `auth.Require`, `auth.RequireHR`, `auth.RequireAdmin`. HR staff (`users.is_hr`) see all HR data; admin alone gives no HR access (use `IsHr`, never `IsAdmin`, for HR data); managers see their reports; everyone sees their own. Write every change to HR data to the audit log with `audit.Record` in the same transaction. See `docs/permissions.md`.
- Migrations: `internal/db/migrations/NNNNN_name.sql`. Each module uses its own number range (see `docs/plan.md`) so parallel branches do not collide.
- Frontend: `web/src/platform/` (sign-in, users, settings, backups, audit log), `web/src/ui/` (layout and building blocks in `ui.tsx`), a folder per module under `web/src/`, menu entries in `web/src/nav.ts`, routes in `web/src/modules.tsx`, cards on the start page in `web/src/home.tsx`.
- `make test`, `make lint` and `make build` run what CI runs. Database tests need `TOOTITHR_TEST_DATABASE_URL` (`make db` starts Postgres). After changing `internal/db/queries/` or migrations, run `make sqlc`; CI checks the generated code. In `web/`: `npm test`, `npm run lint` (oxlint), `npm run typecheck`.

## Agent skills

### Issue tracker

Issues are tracked in GitHub Issues for `clbi/TootitHR` (via the `gh` CLI). See `docs/agents/issue-tracker.md`.

### Triage labels

Default vocabulary: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one `CONTEXT.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.
