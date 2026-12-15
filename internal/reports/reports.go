// Package reports is track 5 in docs/plan.md: staff and absence
// statistics, the staff list and absence list for payroll as CSV or Excel,
// and the data behind the cards on the start page. Reports only read; they never change HR data.
package reports

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"time"
	_ "time/tzdata" // the distroless image has no zoneinfo

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/absence"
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
	r.HandleAPI("GET /api/v1/reports/staff-export", s.export("staff", StaffTable))
	r.HandleAPI("GET /api/v1/reports/absence", s.absence)
	r.HandleAPI("GET /api/v1/reports/absence-export", s.export("absence", func(d exportData, consultants bool) Table {
		return AbsenceTable(d.people, d.ids, d.absences, d.month, d.today, consultants)
	}))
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

// scoped returns the people the caller reports on: everyone for HR and
// admins, everyone below them in the reporting line for a manager. It
// writes 403 for anyone else.
func (s *service) scoped(w http.ResponseWriter, r *http.Request) (all []dbq.ReportPeopleRow, scope string, ok bool) {
	p, ok := auth.Require(w, r)
	if !ok {
		return nil, "", false
	}
	ctx := r.Context()
	q := dbq.New(s.pool)
	all, err := q.ReportPeople(ctx)
	if err != nil {
		s.fail(w, r, err)
		return nil, "", false
	}
	if p.User.IsHr || p.User.IsAdmin {
		return all, "company", true
	}
	me, found, err := people.Me(ctx, s.pool, p.User)
	if err != nil {
		s.fail(w, r, err)
		return nil, "", false
	}
	var below []uuid.UUID
	if found {
		if below, err = q.PeopleBelow(ctx, me.ID); err != nil {
			s.fail(w, r, err)
			return nil, "", false
		}
	}
	if len(below) == 0 {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only HR and managers see reports")
		return nil, "", false
	}
	return only(all, below), "team", true
}

// headcount answers with the staff statistics of the caller's scope.
func (s *service) headcount(w http.ResponseWriter, r *http.Request) {
	asOf, ok := dateParam(w, r, "date", s.today())
	if !ok {
		return
	}
	all, scope, ok := s.scoped(w, r)
	if !ok {
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ComputeHeadcount(all, asOf, scope))
}

// absence answers with the absence of the caller's scope in a period: by
// default this year up to today.
func (s *service) absence(w http.ResponseWriter, r *http.Request) {
	today := s.today()
	to, ok := dateParam(w, r, "to", today)
	if !ok {
		return
	}
	from, ok := dateParam(w, r, "from", time.Date(to.Year(), 1, 1, 0, 0, 0, 0, time.UTC))
	if !ok {
		return
	}
	if to.Before(from) || to.Sub(from) > 3*366*24*time.Hour {
		httpx.WriteInvalid(w, r, "to", "the period must end after it starts and be at most three years")
		return
	}
	all, scope, ok := s.scoped(w, r)
	if !ok {
		return
	}
	// The follow-up list looks a year back, and absent today looks at today.
	load := earlier(from, to.AddDate(-1, 0, 1))
	absences, err := dbq.New(s.pool).ReportAbsences(r.Context(), dbq.ReportAbsencesParams{FromDate: pgDate(load), ToDate: pgDate(later(to, today))})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ComputeAbsence(all, absences, from, to, today, scope))
}

func pgDate(t time.Time) pgtype.Date { return pgtype.Date{Time: day(t), Valid: true} }

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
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

// exportData is what the payroll exports are built from.
type exportData struct {
	people   []dbq.ReportPeopleRow
	ids      map[uuid.UUID]dbq.PayrollIdentityRow
	absences []dbq.ReportAbsencesRow
	month    time.Time
	today    time.Time
}

// export serves a payroll export of a month as CSV or Excel to HR, and
// writes it to the audit log: exports carry personal data out of the
// system.
func (s *service) export(name string, build func(d exportData, consultants bool) Table) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := auth.RequireHR(w, r)
		if !ok {
			return
		}
		qp := r.URL.Query()
		today := s.today()
		month := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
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
		q := dbq.New(s.pool)
		d := exportData{month: month, today: today, ids: map[uuid.UUID]dbq.PayrollIdentityRow{}}
		var err error
		if d.people, err = q.ReportPeople(ctx); err != nil {
			s.fail(w, r, err)
			return
		}
		ids, err := q.PayrollIdentity(ctx)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, id := range ids {
			d.ids[id.ID] = id
		}
		if d.absences, err = q.ReportAbsences(ctx, dbq.ReportAbsencesParams{FromDate: pgDate(month), ToDate: pgDate(month.AddDate(0, 1, -1))}); err != nil {
			s.fail(w, r, err)
			return
		}
		t := build(d, consultants)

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
		if err := audit.Record(ctx, s.pool, r, audit.Entry{
			Actor: p.User.ID, Action: "report.export", TargetType: "report", TargetID: name,
			Details: map[string]any{"month": month.Format("2006-01"), "format": format, "consultants": consultants, "rows": len(t.Rows)},
		}); err != nil {
			s.fail(w, r, err)
			return
		}
		file := map[string]string{"staff": "personal", "absence": "franvaro"}[name]
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.%s"`, file, month.Format("2006-01"), format))
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(buf.Bytes())
	}
}

// StaffTable is the staff list of the month that starts on month: everyone
// who works some day of the month, with who starts and ends and their
// working days of absence per kind.
func StaffTable(d exportData, consultants bool) Table {
	from := day(d.month)
	to := from.AddDate(0, 1, -1)
	cols := []string{"Anställningsnummer", "Personnummer", "Förnamn", "Efternamn", "E-post", "Befattning", "Anställningsform", "Avdelning", "Chef", "Startdatum", "Slutdatum", "Händelse under månaden"}
	for _, k := range absence.Kinds {
		cols = append(cols, k.Name+" (dagar)")
	}
	t := Table{Sheet: "Personal " + from.Format("2006-01"), Columns: cols, Rows: [][]any{}}

	days := map[uuid.UUID]map[string]float64{}
	for _, a := range d.absences {
		span, ok := clip(a, from, to, d.today)
		if !ok {
			continue
		}
		if days[a.PersonID] == nil {
			days[a.PersonID] = map[string]float64{}
		}
		days[a.PersonID][a.Kind] += span.days
	}

	for _, p := range d.people {
		if !consultants && p.EmploymentType == "consultant" {
			continue
		}
		if !activeBetween(p, from, to) {
			continue
		}
		var start, end any
		if v, ok := dateOf(p.StartDate); ok {
			start = v
		}
		if v, ok := dateOf(p.EndDate); ok {
			end = v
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
		id := d.ids[p.ID]
		row := []any{id.EmployeeNumber, id.PersonalNumber, p.FirstName, p.LastName, p.Email, p.Title, typeLabel(p.EmploymentType), p.UnitName, p.ManagerName, start, end, event}
		for _, k := range absence.Kinds {
			if n := days[p.ID][k.Code]; n > 0 {
				row = append(row, round1(n))
			} else {
				row = append(row, nil)
			}
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}
