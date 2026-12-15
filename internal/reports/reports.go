// Package reports is track 5 in docs/plan.md: staff statistics, the
// staff list for payroll as CSV or Excel, and the data behind the cards on
// the start page. Reports only read; they never change HR data.
package reports

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"time"
	_ "time/tzdata" // the distroless image has no zoneinfo

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/audit"
	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/httpx"
	"github.com/clbi/tootithr/internal/people"
	"github.com/clbi/tootithr/internal/platform"
)

// Stockholm is the company's time zone; "today" in reports is a day there.
var Stockholm = mustZone("Europe/Stockholm")

func mustZone(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

type service struct {
	pool *pgxpool.Pool
	log  *slog.Logger
	now  func() time.Time
}

// Register registers the report routes.
func Register(r platform.Router, d platform.Deps) []platform.Job {
	s := &service{pool: d.Pool, log: d.Log, now: time.Now}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	s.routes(r)
	return nil
}

func (s *service) routes(r platform.Router) {
	r.HandleAPI("GET /api/v1/reports/headcount", s.headcount)
	r.HandleAPI("GET /api/v1/reports/new-colleagues", s.newColleagues)
	r.HandleAPI("GET /api/v1/reports/staff-export", s.staffExport)
}

func (s *service) today() time.Time { return day(s.now().In(Stockholm)) }

func (s *service) fail(w http.ResponseWriter, r *http.Request, err error) {
	s.log.ErrorContext(r.Context(), "reports", "err", err, "path", r.URL.Path)
	httpx.WriteInternal(w, r)
}

// dateParam reads an optional YYYY-MM-DD query parameter.
func dateParam(w http.ResponseWriter, r *http.Request, name string, def time.Time) (time.Time, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, true
	}
	t, err := time.Parse(time.DateOnly, v)
	if err != nil {
		httpx.WriteInvalid(w, r, name, "use the form YYYY-MM-DD")
		return time.Time{}, false
	}
	return t, true
}

// headcount answers with the statistics of the whole company for HR and of
// everyone below them in the reporting line for a manager.
func (s *service) headcount(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.Require(w, r)
	if !ok {
		return
	}
	asOf, ok := dateParam(w, r, "date", s.today())
	if !ok {
		return
	}
	ctx := r.Context()
	q := dbq.New(s.pool)
	all, err := q.ReportPeople(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	scope := "company"
	if !p.User.IsHr && !p.User.IsAdmin {
		scope = "team"
		me, found, err := people.Me(ctx, s.pool, p.User)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		var below []uuid.UUID
		if found {
			if below, err = q.PeopleBelow(ctx, me.ID); err != nil {
				s.fail(w, r, err)
				return
			}
		}
		if len(below) == 0 {
			httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only HR and managers see staff statistics")
			return
		}
		all = only(all, below)
	}
	httpx.WriteJSON(w, http.StatusOK, ComputeHeadcount(all, asOf, scope))
}

func only(all []dbq.ReportPeopleRow, ids []uuid.UUID) []dbq.ReportPeopleRow {
	keep := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		keep[id] = true
	}
	out := all[:0:0]
	for _, p := range all {
		if keep[p.ID] {
			out = append(out, p)
		}
	}
	return out
}

// newColleagues is directory information, so everyone signed in sees it.
func (s *service) newColleagues(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.Require(w, r); !ok {
		return
	}
	all, err := dbq.New(s.pool).ReportPeople(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"people": NewColleagues(all, s.today())})
}

// staffExport is the staff list of a month for payroll: everyone who
// works for the company some day of the month, with who starts and ends.
func (s *service) staffExport(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.RequireHR(w, r)
	if !ok {
		return
	}
	qp := r.URL.Query()
	month := s.today()
	month = time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, time.UTC)
	if v := qp.Get("month"); v != "" {
		m, err := time.Parse("2006-01", v)
		if err != nil {
			httpx.WriteInvalid(w, r, "month", "use the form YYYY-MM")
			return
		}
		month = m
	}
	format := qp.Get("format")
	if format == "" {
		format = "xlsx"
	}
	if format != "csv" && format != "xlsx" {
		httpx.WriteInvalid(w, r, "format", "use csv or xlsx")
		return
	}
	consultants := qp.Get("consultants") == "true"

	ctx := r.Context()
	all, err := dbq.New(s.pool).ReportPeople(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	t := StaffTable(all, month, consultants)

	var buf bytes.Buffer
	contentType := "text/csv; charset=utf-8"
	if format == "csv" {
		err = t.WriteCSV(&buf)
	} else {
		contentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
		err = t.WriteXLSX(&buf)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Exports carry personal data out of the system, so they are logged.
	if err := audit.Record(ctx, s.pool, r, audit.Entry{
		Actor: p.User.ID, Action: "report.export", TargetType: "report", TargetID: "staff",
		Details: map[string]any{"month": month.Format("2006-01"), "format": format, "consultants": consultants, "rows": len(t.Rows)},
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="personal-%s.%s"`, month.Format("2006-01"), format))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(buf.Bytes())
}

// StaffTable is the staff list of the month that starts on month.
func StaffTable(all []dbq.ReportPeopleRow, month time.Time, consultants bool) Table {
	from := day(month)
	to := from.AddDate(0, 1, -1)
	t := Table{
		Sheet:   "Personal " + from.Format("2006-01"),
		Columns: []string{"Förnamn", "Efternamn", "E-post", "Befattning", "Anställningsform", "Avdelning", "Chef", "Startdatum", "Slutdatum", "Händelse under månaden"},
		Rows:    [][]any{},
	}
	for _, p := range all {
		if !consultants && p.EmploymentType == "consultant" {
			continue
		}
		if !activeBetween(p, from, to) {
			continue
		}
		var start, end any
		if d, ok := dateOf(p.StartDate); ok {
			start = d
		}
		if d, ok := dateOf(p.EndDate); ok {
			end = d
		}
		event := ""
		switch {
		case within(p.StartDate, from, to) && within(p.EndDate, from, to):
			event = "Börjar och slutar"
		case within(p.StartDate, from, to):
			event = "Börjar"
		case within(p.EndDate, from, to):
			event = "Slutar"
		}
		t.Rows = append(t.Rows, []any{p.FirstName, p.LastName, p.Email, p.Title, typeLabel(p.EmploymentType), p.UnitName, p.ManagerName, start, end, event})
	}
	return t
}
