# 0003: HR features are modules; files live in Postgres

Status: accepted (2026-12-15)

## Context
The HR features (person register, absence, onboarding, documents, reviews)
are built in parallel by several agents. They share sign-in, permissions,
the audit log and the GUI, and must not step on each other. HR documents are
personal data that must be in every backup and restore with the rest.

## Decision
- Each feature is a Go package under `internal/` with a `Register` function
  (`platform.Module`), listed in `internal/modules`. It owns its migrations
  (in its own number range), its queries and its routes.
- The frontend mirrors this: a folder per module, entries in `nav.ts` and
  routes in `modules.tsx`.
- Uploaded files are stored in Postgres (`bytea`), not in object storage. A
  company of 200 people has at most a few GB of documents.

## Consequences
- A backup is the database alone; restoring it restores the documents too.
- Parallel branches only meet in a few list files (modules, nav, routes,
  the OpenAPI spec), where merge conflicts are trivial.
- If documents grow large, a later ADR can move them to S3 the way Fidma
  stores assets.
