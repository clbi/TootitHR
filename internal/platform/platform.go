// Package platform is what an HR module gets from the base platform: the
// database, logging, mail and a router to register its API routes on.
//
// A module is a package under internal/ (for example internal/employees)
// with a Register function, listed in internal/modules. It owns its tables
// (its own migration files), its queries and its routes under /api/v1, and
// uses internal/auth for the signed-in user and internal/audit for the
// audit log.
package platform

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/notify"
)

// Router is where a module registers its routes (server.Server).
type Router interface {
	// HandleAPI registers a route under /api/v1, for example
	// "GET /api/v1/employees". Every route must be described in
	// internal/apispec/openapi.yaml; a test checks this.
	HandleAPI(pattern string, h http.HandlerFunc)
}

// Deps are the shared services a module may use.
type Deps struct {
	Pool    *pgxpool.Pool
	Log     *slog.Logger
	BaseURL string
	// Mailer sends email; nil when no SMTP server is set up.
	Mailer notify.Mailer
}

// Job is background work that runs until ctx ends, such as a reminder that
// checks once an hour. It restarts when an admin changes settings.
type Job func(ctx context.Context)

// Module registers routes and returns its background jobs, if any.
type Module func(r Router, d Deps) []Job
