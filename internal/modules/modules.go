// Package modules lists the HR modules of TootitHR. Add a new module to
// All; see internal/platform for what a module is.
package modules

import (
	"github.com/clbi/tootithr/internal/absence"
	"github.com/clbi/tootithr/internal/documents"
	"github.com/clbi/tootithr/internal/onboarding"
	"github.com/clbi/tootithr/internal/people"
	"github.com/clbi/tootithr/internal/platform"
	"github.com/clbi/tootithr/internal/reports"
	"github.com/clbi/tootithr/internal/reviews"
)

// All are the modules, in the order their routes are registered.
var All = []platform.Module{
	absence.Register,
	people.Register,
	documents.Register,
	reports.Register,
	onboarding.Register,
	reviews.Register,
}

// Register registers every module and returns their background jobs.
func Register(r platform.Router, d platform.Deps) []platform.Job {
	var jobs []platform.Job
	for _, m := range All {
		jobs = append(jobs, m(r, d)...)
	}
	return jobs
}

// Deps is platform.Deps, so callers need not import both packages.
type Deps = platform.Deps
