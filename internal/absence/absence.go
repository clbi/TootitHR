// Package absence is absence and leave (track 2 in docs/plan.md): vacation
// requests approved by the manager, sick leave and VAB reported by the
// person, vacation balances per year and a calendar of who is away.
package absence

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // the image has no zoneinfo

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/audit"
	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/httpx"
	"github.com/clbi/tootithr/internal/notify"
	"github.com/clbi/tootithr/internal/people"
	"github.com/clbi/tootithr/internal/platform"
)

// Stockholm is the time zone that decides what "today" is.
var Stockholm = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Stockholm")
	if err != nil {
		panic(err)
	}
	return loc
}()

// Module serves the absence API.
type Module struct {
	pool    *pgxpool.Pool
	log     *slog.Logger
	baseURL string
	mailer  notify.Mailer
	// now is the clock; tests replace it.
	now func() time.Time
	// send delivers an email; by default in the background, so a slow
	// mail server does not hold up the request.
	send func(to, subject, body string)
}

// New returns the module.
func New(d platform.Deps) *Module {
	m := &Module{pool: d.Pool, log: d.Log, baseURL: strings.TrimSuffix(d.BaseURL, "/"), mailer: d.Mailer, now: time.Now}
	m.send = func(to, subject, body string) {
		if m.mailer == nil || to == "" {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			if err := m.mailer.Send(ctx, to, subject, body); err != nil {
				m.log.Warn("absence: send email", "error", err)
			}
		}()
	}
	return m
}

// Register is the platform.Module of absence.
func Register(r platform.Router, d platform.Deps) []platform.Job {
	New(d).Routes(r)
	return nil
}

// Routes registers the API.
func (m *Module) Routes(r platform.Router) {
	r.HandleAPI("GET /api/v1/absence/kinds", m.handleKinds)
	r.HandleAPI("GET /api/v1/absence/holidays", m.handleHolidays)
	r.HandleAPI("GET /api/v1/absences", m.handleList)
	r.HandleAPI("POST /api/v1/absences", m.handleCreate)
	r.HandleAPI("GET /api/v1/absences/{absenceId}", m.handleGet)
	r.HandleAPI("POST /api/v1/absences/{absenceId}/decision", m.handleDecide)
	r.HandleAPI("POST /api/v1/absences/{absenceId}/cancel", m.handleCancel)
	r.HandleAPI("POST /api/v1/absences/{absenceId}/end", m.handleEnd)
	r.HandleAPI("GET /api/v1/absence/approvals", m.handleApprovals)
	r.HandleAPI("GET /api/v1/absence/balance", m.handleBalance)
	r.HandleAPI("PUT /api/v1/absence/balance/{personId}/{year}", m.handleSetBalance)
}

func (m *Module) today() time.Time { return Day(m.now(), Stockholm) }

// viewer is the signed-in user with what they may see: themselves, the
// persons below them in the reporting line, or everyone (HR and admins).
// It answers the same as people.Access, for many persons at once.
type viewer struct {
	user    dbq.User
	me      dbq.Person
	inReg   bool
	reports map[uuid.UUID]bool
}

func (v viewer) all() bool { return v.user.IsHr || v.user.IsAdmin }

func (v viewer) level(person uuid.UUID) people.Level {
	switch {
	case v.all():
		return people.HR
	case v.inReg && person == v.me.ID:
		return people.Self
	case v.reports[person]:
		return people.Manager
	}
	return people.Directory
}

// reportIDs are the persons below the viewer.
func (v viewer) reportIDs() []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(v.reports))
	for id := range v.reports {
		ids = append(ids, id)
	}
	return ids
}

func (m *Module) viewer(ctx context.Context, db dbq.DBTX, u dbq.User) (viewer, error) {
	v := viewer{user: u, reports: map[uuid.UUID]bool{}}
	me, ok, err := people.Me(ctx, db, u)
	if err != nil {
		return v, err
	}
	v.me, v.inReg = me, ok
	if ok && !v.all() {
		ids, err := dbq.New(db).ReportsOf(ctx, uuid.NullUUID{UUID: me.ID, Valid: true})
		if err != nil {
			return v, err
		}
		for _, id := range ids {
			v.reports[id] = true
		}
	}
	return v, nil
}

// signedIn returns the user and their viewer, or writes an error.
func (m *Module) signedIn(w http.ResponseWriter, r *http.Request) (viewer, bool) {
	p, ok := auth.Require(w, r)
	if !ok {
		return viewer{}, false
	}
	v, err := m.viewer(r.Context(), m.pool, p.User)
	if err != nil {
		m.internal(w, r, "load viewer", err)
		return viewer{}, false
	}
	return v, true
}

func (m *Module) internal(w http.ResponseWriter, r *http.Request, what string, err error) {
	m.log.Error("absence: "+what, "error", err, "request_id", httpx.RequestID(r.Context()))
	httpx.WriteInternal(w, r)
}

func notFound(w http.ResponseWriter, r *http.Request) {
	httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such absence")
}

func notInRegister(w http.ResponseWriter, r *http.Request) {
	httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "you are not in the person register; ask HR to add you")
}

// ---- JSON ----

type absenceJSON struct {
	ID           uuid.UUID  `json:"id"`
	PersonID     uuid.UUID  `json:"personId"`
	PersonName   string     `json:"personName"`
	Kind         string     `json:"kind"`
	StartDate    string     `json:"startDate"`
	EndDate      *string    `json:"endDate"`
	Extent       int16      `json:"extent"`
	Status       string     `json:"status"`
	Note         string     `json:"note"`
	DecisionNote string     `json:"decisionNote"`
	DecidedAt    *time.Time `json:"decidedAt"`
	CreatedAt    time.Time  `json:"createdAt"`
	// Days is the number of working days, weighted by extent. An ongoing
	// absence counts up to today.
	Days      float64 `json:"days"`
	CanDecide bool    `json:"canDecide"`
	CanCancel bool    `json:"canCancel"`
	CanEnd    bool    `json:"canEnd"`
}

func fmtDate(d pgtype.Date) *string {
	if !d.Valid {
		return nil
	}
	s := d.Time.Format(dateLayout)
	return &s
}

func pgDate(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func personName(first, last, email string) string {
	if n := strings.TrimSpace(first + " " + last); n != "" {
		return n
	}
	return email
}

// days counts the weighted working days of a between from and to (both
// optional bounds).
func days(a dbq.Absence, today time.Time, from, to *time.Time) float64 {
	start := a.StartDate.Time
	end := today
	if a.EndDate.Valid {
		end = a.EndDate.Time
	}
	if from != nil && start.Before(*from) {
		start = *from
	}
	if to != nil && end.After(*to) {
		end = *to
	}
	if end.Before(start) {
		return 0
	}
	return math.Round(float64(WorkDays(start, end))*float64(a.Extent)) / 100
}

func (m *Module) toJSON(v viewer, a dbq.Absence, name string) absenceJSON {
	k, _ := KindByCode(a.Kind)
	lvl := v.level(a.PersonID)
	today := m.today()
	out := absenceJSON{
		ID: a.ID, PersonID: a.PersonID, PersonName: name, Kind: a.Kind,
		StartDate: a.StartDate.Time.Format(dateLayout), EndDate: fmtDate(a.EndDate),
		Extent: a.Extent, Status: a.Status, Note: a.Note, DecisionNote: a.DecisionNote,
		DecidedAt: a.DecidedAt, CreatedAt: a.CreatedAt, Days: days(a, today, nil, nil),
	}
	if k.HealthRelated && !lvl.CanSeeSensitive() {
		out.Note = ""
	}
	out.CanDecide = a.Status == StatusPending && canDecide(v, a.PersonID)
	out.CanCancel = canCancel(v, a, today)
	out.CanEnd = a.Status == StatusReported && !a.EndDate.Valid && lvl.CanSeeHRData()
	return out
}

// canDecide: the person's manager (at any level) or HR, but never the
// person themselves.
func canDecide(v viewer, person uuid.UUID) bool {
	if v.inReg && v.me.ID == person {
		return false
	}
	l := v.level(person)
	return l == people.Manager || l == people.HR
}

// canCancel: HR at any time; the person while the request is pending or
// before the absence starts.
func canCancel(v viewer, a dbq.Absence, today time.Time) bool {
	if a.Status == StatusCancelled || a.Status == StatusRejected {
		return false
	}
	switch v.level(a.PersonID) {
	case people.HR:
		return true
	case people.Self:
		return a.Status == StatusPending || a.StartDate.Time.After(today) || a.Status == StatusReported
	}
	return false
}

// ---- handlers ----

func (m *Module) handleKinds(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.Require(w, r); !ok {
		return
	}
	httpx.WriteJSON(w, http.StatusOK, Kinds)
}

func (m *Module) handleHolidays(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.Require(w, r); !ok {
		return
	}
	year := m.today().Year()
	if s := r.URL.Query().Get("year"); s != "" {
		y, err := strconv.Atoi(s)
		if err != nil || y < 2000 || y > 2100 {
			httpx.WriteInvalid(w, r, "year", "year must be between 2000 and 2100")
			return
		}
		year = y
	}
	type holidayJSON struct {
		Date string `json:"date"`
		Name string `json:"name"`
	}
	out := []holidayJSON{}
	for d, n := range Holidays(year) {
		out = append(out, holidayJSON{d.Format(dateLayout), n})
	}
	slices.SortFunc(out, func(a, b holidayJSON) int { return strings.Compare(a.Date, b.Date) })
	httpx.WriteJSON(w, http.StatusOK, out)
}

// handleList lists absences in a date range: the caller's own (scope
// self, the default), the caller's and their reports' (team), everyone's
// for HR (all), or one person's (personId).
func (m *Module) handleList(w http.ResponseWriter, r *http.Request) {
	v, ok := m.signedIn(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	today := m.today()
	from, to := today.AddDate(0, 0, -today.Day()+1), today.AddDate(0, 3, 0)
	var err error
	if s := q.Get("from"); s != "" {
		if from, err = ParseDate(s); err != nil {
			httpx.WriteInvalid(w, r, "from", err.Error())
			return
		}
	}
	if s := q.Get("to"); s != "" {
		if to, err = ParseDate(s); err != nil {
			httpx.WriteInvalid(w, r, "to", err.Error())
			return
		}
	}
	if to.Before(from) || to.Sub(from) > 400*24*time.Hour {
		httpx.WriteInvalid(w, r, "to", "to must be after from, at most about a year later")
		return
	}
	params := dbq.ListAbsencesParams{FromDate: pgDate(from), ToDate: pgDate(to), Statuses: []string{}, PersonIds: []uuid.UUID{}}
	if s := q.Get("status"); s != "" {
		params.Statuses = strings.Split(s, ",")
	}
	switch scope := q.Get("scope"); {
	case q.Get("personId") != "":
		id, err := uuid.Parse(q.Get("personId"))
		if err != nil || !v.level(id).CanSeeHRData() {
			httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such person")
			return
		}
		params.PersonIds = []uuid.UUID{id}
	case scope == "" || scope == "self":
		if !v.inReg {
			notInRegister(w, r)
			return
		}
		params.PersonIds = []uuid.UUID{v.me.ID}
	case scope == "team":
		params.PersonIds = v.reportIDs()
		if v.inReg {
			params.PersonIds = append(params.PersonIds, v.me.ID)
		}
		params.AllPeople = v.all()
	case scope == "all":
		if !v.all() {
			httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only HR can list everyone's absence")
			return
		}
		params.AllPeople = true
	default:
		httpx.WriteInvalid(w, r, "scope", "scope must be self, team or all")
		return
	}
	rows, err := dbq.New(m.pool).ListAbsences(r.Context(), params)
	if err != nil {
		m.internal(w, r, "list", err)
		return
	}
	out := make([]absenceJSON, 0, len(rows))
	for _, a := range rows {
		out = append(out, m.toJSON(v, absenceOf(a), personName(a.FirstName, a.LastName, a.Email)))
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"from": from.Format(dateLayout), "to": to.Format(dateLayout), "absences": out})
}

func absenceOf(a dbq.ListAbsencesRow) dbq.Absence {
	return dbq.Absence{ID: a.ID, PersonID: a.PersonID, Kind: a.Kind, StartDate: a.StartDate, EndDate: a.EndDate,
		Extent: a.Extent, Status: a.Status, Note: a.Note, DecisionNote: a.DecisionNote, DecidedBy: a.DecidedBy,
		DecidedAt: a.DecidedAt, CreatedBy: a.CreatedBy, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt}
}

type createRequest struct {
	PersonID  *uuid.UUID `json:"personId"`
	Kind      string     `json:"kind"`
	StartDate string     `json:"startDate"`
	EndDate   *string    `json:"endDate"`
	Extent    *int       `json:"extent"`
	Note      string     `json:"note"`
}

// handleCreate requests or reports an absence. The person requests their
// own; a manager may report sick leave or VAB for a report; HR registers
// any absence for anyone, and what HR registers for someone else needs no
// approval.
func (m *Module) handleCreate(w http.ResponseWriter, r *http.Request) {
	v, ok := m.signedIn(w, r)
	if !ok {
		return
	}
	var req createRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	kind, ok := KindByCode(req.Kind)
	if !ok {
		httpx.WriteInvalid(w, r, "kind", "unknown kind of absence")
		return
	}
	person := v.me.ID
	if req.PersonID != nil {
		person = *req.PersonID
	} else if !v.inReg {
		notInRegister(w, r)
		return
	}
	lvl := v.level(person)
	switch {
	case lvl == people.Self || lvl == people.HR:
	case lvl == people.Manager && !kind.NeedsApproval:
	case lvl == people.Manager:
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only the person or HR can request this kind of absence")
		return
	default:
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such person")
		return
	}
	start, err := ParseDate(req.StartDate)
	if err != nil {
		httpx.WriteInvalid(w, r, "startDate", err.Error())
		return
	}
	var end *time.Time
	if req.EndDate != nil && *req.EndDate != "" {
		e, err := ParseDate(*req.EndDate)
		if err != nil {
			httpx.WriteInvalid(w, r, "endDate", err.Error())
			return
		}
		if e.Before(start) {
			httpx.WriteInvalid(w, r, "endDate", "the end date is before the start date")
			return
		}
		end = &e
	} else if !kind.HealthRelated {
		httpx.WriteInvalid(w, r, "endDate", "give an end date")
		return
	}
	if end != nil && end.Sub(start) > 2*366*24*time.Hour {
		httpx.WriteInvalid(w, r, "endDate", "an absence can be at most two years; register a longer one in parts")
		return
	}
	extent := 100
	if req.Extent != nil {
		extent = *req.Extent
	}
	if extent < 1 || extent > 100 {
		httpx.WriteInvalid(w, r, "extent", "extent is a percentage from 1 to 100")
		return
	}
	if len(req.Note) > 2000 {
		httpx.WriteInvalid(w, r, "note", "the note is too long")
		return
	}
	if end != nil && WorkDays(start, *end) == 0 {
		httpx.WriteInvalid(w, r, "endDate", "the period has no working days")
		return
	}
	status := StatusReported
	var decidedBy uuid.NullUUID
	if kind.NeedsApproval {
		status = StatusPending
		if lvl == people.HR && !(v.inReg && v.me.ID == person) {
			status = StatusApproved
			decidedBy = uuid.NullUUID{UUID: v.user.ID, Valid: true}
		}
	}

	ctx := r.Context()
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		m.internal(w, r, "begin", err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := dbq.New(tx)
	p, err := q.GetPerson(ctx, person)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such person")
		return
	} else if err != nil {
		m.internal(w, r, "get person", err)
		return
	}
	// Serialize requests of one person so the overlap check holds.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('absence'), hashtext($1::text))", person.String()); err != nil {
		m.internal(w, r, "lock", err)
		return
	}
	// An open-ended absence is checked up to today: later absences may
	// still be planned while someone is off sick.
	endForOverlap := start
	if end != nil {
		endForOverlap = *end
	} else if t := m.today(); t.After(start) {
		endForOverlap = t
	}
	overlaps, err := q.OverlappingAbsences(ctx, dbq.OverlappingAbsencesParams{PersonID: person, StartDate: pgDate(start), EndDate: pgDate(endForOverlap), Today: pgDate(m.today())})
	if err != nil {
		m.internal(w, r, "overlaps", err)
		return
	}
	if len(overlaps) > 0 {
		o := overlaps[0]
		k, _ := KindByCode(o.Kind)
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict,
			"overlaps "+strings.ToLower(k.Name)+" from "+o.StartDate.Time.Format(dateLayout))
		return
	}
	var endPG pgtype.Date
	if end != nil {
		endPG = pgDate(*end)
	}
	a, err := q.InsertAbsence(ctx, dbq.InsertAbsenceParams{
		PersonID: person, Kind: kind.Code, StartDate: pgDate(start), EndDate: endPG, Extent: int16(extent),
		Status: status, Note: req.Note, CreatedBy: uuid.NullUUID{UUID: v.user.ID, Valid: true},
	})
	if err != nil {
		m.internal(w, r, "insert", err)
		return
	}
	if decidedBy.Valid {
		if a, err = q.DecideAbsence(ctx, dbq.DecideAbsenceParams{ID: a.ID, Status: StatusApproved, DecidedBy: decidedBy}); err != nil {
			m.internal(w, r, "approve", err)
			return
		}
	}
	if err := audit.Record(ctx, tx, r, audit.Entry{
		Actor: v.user.ID, Action: "absence.create", TargetType: "absence", TargetID: a.ID.String(),
		Details: map[string]any{"personId": person, "kind": a.Kind, "startDate": req.StartDate, "endDate": fmtDate(a.EndDate), "extent": extent, "status": a.Status},
	}); err != nil {
		m.internal(w, r, "audit", err)
		return
	}
	manager, mgrErr := q.ManagerOf(ctx, person)
	if err := tx.Commit(ctx); err != nil {
		m.internal(w, r, "commit", err)
		return
	}
	name := personName(p.FirstName, p.LastName, p.Email)
	if mgrErr == nil && !(v.inReg && v.me.ID == manager.ID) {
		m.notifyManager(manager, name, kind, a)
	}
	httpx.WriteJSON(w, http.StatusCreated, m.toJSON(v, a, name))
}

func (m *Module) link(path string) string {
	if m.baseURL == "" {
		return ""
	}
	return "\n\n" + m.baseURL + path
}

func period(a dbq.Absence) string {
	s := a.StartDate.Time.Format(dateLayout)
	switch {
	case !a.EndDate.Valid:
		s += " och tills vidare"
	case !a.EndDate.Time.Equal(a.StartDate.Time):
		s += " – " + a.EndDate.Time.Format(dateLayout)
	}
	if a.Extent < 100 {
		s += " (" + strconv.Itoa(int(a.Extent)) + " %)"
	}
	return s
}

func (m *Module) notifyManager(manager dbq.Person, name string, kind Kind, a dbq.Absence) {
	switch a.Status {
	case StatusPending:
		m.send(manager.Email, "Ansökan om "+strings.ToLower(kind.Name)+": "+name,
			name+" har ansökt om "+strings.ToLower(kind.Name)+" "+period(a)+".\n\nGodkänn eller avslå ansökan i TootitHR."+m.link("/absence/approvals"))
	case StatusReported:
		m.send(manager.Email, kind.Name+": "+name,
			name+" har anmält "+strings.ToLower(kind.Name)+" från "+period(a)+"."+m.link("/absence/calendar"))
	}
}

// loadForChange locks an absence and returns it with the caller's viewer,
// or writes 404 when the caller may not see it.
func (m *Module) loadForChange(w http.ResponseWriter, r *http.Request, tx pgx.Tx) (viewer, dbq.Absence, bool) {
	p, ok := auth.Require(w, r)
	if !ok {
		return viewer{}, dbq.Absence{}, false
	}
	id, err := uuid.Parse(r.PathValue("absenceId"))
	if err != nil {
		notFound(w, r)
		return viewer{}, dbq.Absence{}, false
	}
	v, err := m.viewer(r.Context(), tx, p.User)
	if err != nil {
		m.internal(w, r, "viewer", err)
		return viewer{}, dbq.Absence{}, false
	}
	a, err := dbq.New(tx).GetAbsenceForUpdate(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !v.level(a.PersonID).CanSeeHRData()) {
		notFound(w, r)
		return viewer{}, dbq.Absence{}, false
	}
	if err != nil {
		m.internal(w, r, "get", err)
		return viewer{}, dbq.Absence{}, false
	}
	return v, a, true
}

func (m *Module) handleGet(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.Require(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("absenceId"))
	if err != nil {
		notFound(w, r)
		return
	}
	ctx := r.Context()
	q := dbq.New(m.pool)
	a, err := q.GetAbsence(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		notFound(w, r)
		return
	} else if err != nil {
		m.internal(w, r, "get", err)
		return
	}
	lvl, err := people.Access(ctx, m.pool, p.User, a.PersonID)
	if err != nil {
		m.internal(w, r, "access", err)
		return
	}
	if !lvl.CanSeeHRData() {
		notFound(w, r)
		return
	}
	v, err := m.viewer(ctx, m.pool, p.User)
	if err != nil {
		m.internal(w, r, "viewer", err)
		return
	}
	person, err := q.GetPerson(ctx, a.PersonID)
	if err != nil {
		m.internal(w, r, "person", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, m.toJSON(v, a, personName(person.FirstName, person.LastName, person.Email)))
}

// change runs fn on a locked absence in a transaction and answers with
// the changed absence. fn writes its own error responses and returns
// false to roll back.
func (m *Module) change(w http.ResponseWriter, r *http.Request, fn func(tx pgx.Tx, v viewer, a dbq.Absence) (dbq.Absence, func(), bool)) {
	ctx := r.Context()
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		m.internal(w, r, "begin", err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	v, a, ok := m.loadForChange(w, r, tx)
	if !ok {
		return
	}
	a, after, ok := fn(tx, v, a)
	if !ok {
		return
	}
	person, err := dbq.New(tx).GetPerson(ctx, a.PersonID)
	if err != nil {
		m.internal(w, r, "person", err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		m.internal(w, r, "commit", err)
		return
	}
	if after != nil {
		after()
	}
	httpx.WriteJSON(w, http.StatusOK, m.toJSON(v, a, personName(person.FirstName, person.LastName, person.Email)))
}

func (m *Module) handleDecide(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Approve bool   `json:"approve"`
		Note    string `json:"note"`
	}
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if len(req.Note) > 2000 {
		httpx.WriteInvalid(w, r, "note", "the note is too long")
		return
	}
	m.change(w, r, func(tx pgx.Tx, v viewer, a dbq.Absence) (dbq.Absence, func(), bool) {
		ctx := r.Context()
		if !canDecide(v, a.PersonID) {
			httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only the person's manager or HR can decide")
			return a, nil, false
		}
		if a.Status != StatusPending {
			httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, "the request has already been decided or cancelled")
			return a, nil, false
		}
		status, action := StatusApproved, "absence.approve"
		if !req.Approve {
			status, action = StatusRejected, "absence.reject"
		}
		a, err := dbq.New(tx).DecideAbsence(ctx, dbq.DecideAbsenceParams{ID: a.ID, Status: status, DecisionNote: req.Note, DecidedBy: uuid.NullUUID{UUID: v.user.ID, Valid: true}})
		if err != nil {
			m.internal(w, r, "decide", err)
			return a, nil, false
		}
		if err := audit.Record(ctx, tx, r, audit.Entry{Actor: v.user.ID, Action: action, TargetType: "absence", TargetID: a.ID.String(),
			Details: map[string]any{"personId": a.PersonID, "kind": a.Kind}}); err != nil {
			m.internal(w, r, "audit", err)
			return a, nil, false
		}
		person, err := dbq.New(tx).GetPerson(ctx, a.PersonID)
		if err != nil {
			m.internal(w, r, "person", err)
			return a, nil, false
		}
		decided := a
		return a, func() {
			k, _ := KindByCode(decided.Kind)
			verb := "godkänd"
			if decided.Status == StatusRejected {
				verb = "avslagen"
			}
			body := "Din ansökan om " + strings.ToLower(k.Name) + " " + period(decided) + " är " + verb + "."
			if decided.DecisionNote != "" {
				body += "\n\nKommentar: " + decided.DecisionNote
			}
			m.send(person.Email, "Din ansökan om "+strings.ToLower(k.Name)+" är "+verb, body+m.link("/absence"))
		}, true
	})
}

func (m *Module) handleCancel(w http.ResponseWriter, r *http.Request) {
	m.change(w, r, func(tx pgx.Tx, v viewer, a dbq.Absence) (dbq.Absence, func(), bool) {
		ctx := r.Context()
		if !canCancel(v, a, m.today()) {
			if a.Status == StatusCancelled || a.Status == StatusRejected {
				httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, "the absence is already cancelled or rejected")
			} else {
				httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "ask HR to cancel an absence that has started")
			}
			return a, nil, false
		}
		was := a.Status
		a, err := dbq.New(tx).SetAbsenceStatus(ctx, dbq.SetAbsenceStatusParams{ID: a.ID, Status: StatusCancelled})
		if err != nil {
			m.internal(w, r, "cancel", err)
			return a, nil, false
		}
		if err := audit.Record(ctx, tx, r, audit.Entry{Actor: v.user.ID, Action: "absence.cancel", TargetType: "absence", TargetID: a.ID.String(),
			Details: map[string]any{"personId": a.PersonID, "kind": a.Kind, "was": was}}); err != nil {
			m.internal(w, r, "audit", err)
			return a, nil, false
		}
		return a, nil, true
	})
}

// handleEnd sets the end date of an ongoing sick leave or VAB: the person
// is back (friskanmälan).
func (m *Module) handleEnd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		EndDate string `json:"endDate"`
	}
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	end, err := ParseDate(req.EndDate)
	if err != nil {
		httpx.WriteInvalid(w, r, "endDate", err.Error())
		return
	}
	m.change(w, r, func(tx pgx.Tx, v viewer, a dbq.Absence) (dbq.Absence, func(), bool) {
		ctx := r.Context()
		if a.Status != StatusReported || a.EndDate.Valid {
			httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, "the absence is not ongoing")
			return a, nil, false
		}
		if end.Before(a.StartDate.Time) {
			httpx.WriteInvalid(w, r, "endDate", "the end date is before the start date")
			return a, nil, false
		}
		later, err := dbq.New(tx).OverlappingAbsences(ctx, dbq.OverlappingAbsencesParams{PersonID: a.PersonID, StartDate: a.StartDate, EndDate: pgDate(end), ExcludeID: a.ID, Today: pgDate(m.today())})
		if err != nil {
			m.internal(w, r, "overlaps", err)
			return a, nil, false
		}
		if len(later) > 0 {
			httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, "overlaps another absence from "+later[0].StartDate.Time.Format(dateLayout))
			return a, nil, false
		}
		a, err = dbq.New(tx).SetAbsenceEnd(ctx, dbq.SetAbsenceEndParams{ID: a.ID, EndDate: pgDate(end)})
		if err != nil {
			m.internal(w, r, "end", err)
			return a, nil, false
		}
		if err := audit.Record(ctx, tx, r, audit.Entry{Actor: v.user.ID, Action: "absence.end", TargetType: "absence", TargetID: a.ID.String(),
			Details: map[string]any{"personId": a.PersonID, "kind": a.Kind, "endDate": req.EndDate}}); err != nil {
			m.internal(w, r, "audit", err)
			return a, nil, false
		}
		return a, nil, true
	})
}

// handleApprovals lists the requests the caller can decide: those of
// their reports, or all for HR.
func (m *Module) handleApprovals(w http.ResponseWriter, r *http.Request) {
	v, ok := m.signedIn(w, r)
	if !ok {
		return
	}
	rows, err := dbq.New(m.pool).PendingAbsences(r.Context(), dbq.PendingAbsencesParams{AllPeople: v.all(), PersonIds: v.reportIDs()})
	if err != nil {
		m.internal(w, r, "pending", err)
		return
	}
	out := []absenceJSON{}
	for _, a := range rows {
		if !canDecide(v, a.PersonID) {
			continue
		}
		out = append(out, m.toJSON(v, absenceOf(dbq.ListAbsencesRow(a)), personName(a.FirstName, a.LastName, a.Email)))
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"absences": out})
}

// Balance is a person's vacation days in a year.
type Balance struct {
	PersonID     uuid.UUID `json:"personId"`
	Year         int       `json:"year"`
	EntitledDays int       `json:"entitledDays"`
	CarriedDays  int       `json:"carriedDays"`
	// UsedDays are approved vacation days in the year (taken or planned);
	// PendingDays are requested and not yet decided.
	UsedDays    float64 `json:"usedDays"`
	PendingDays float64 `json:"pendingDays"`
	// RemainingDays = entitled + carried - used; AvailableDays also
	// subtracts pending requests.
	RemainingDays float64 `json:"remainingDays"`
	AvailableDays float64 `json:"availableDays"`
	// Set reports whether HR has set the entitlement for the year.
	Set bool `json:"set"`
}

// VacationBalance computes a person's balance for a year.
func VacationBalance(ctx context.Context, db dbq.DBTX, person uuid.UUID, year int, today time.Time) (Balance, error) {
	q := dbq.New(db)
	b := Balance{PersonID: person, Year: year, EntitledDays: DefaultVacationDays}
	row, err := q.GetVacationBalance(ctx, dbq.GetVacationBalanceParams{PersonID: person, Year: int32(year)})
	switch {
	case err == nil:
		b.EntitledDays, b.CarriedDays, b.Set = int(row.EntitledDays), int(row.CarriedDays), true
	case !errors.Is(err, pgx.ErrNoRows):
		return b, err
	}
	rows, err := q.VacationInYear(ctx, dbq.VacationInYearParams{PersonID: person, Year: int32(year)})
	if err != nil {
		return b, err
	}
	from, to := date(year, 1, 1), date(year, 12, 31)
	for _, a := range rows {
		d := days(a, today, &from, &to)
		if a.Status == StatusApproved {
			b.UsedDays += d
		} else {
			b.PendingDays += d
		}
	}
	b.RemainingDays = float64(b.EntitledDays+b.CarriedDays) - b.UsedDays
	b.AvailableDays = b.RemainingDays - b.PendingDays
	return b, nil
}

func (m *Module) handleBalance(w http.ResponseWriter, r *http.Request) {
	v, ok := m.signedIn(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	person := v.me.ID
	if s := q.Get("personId"); s != "" {
		id, err := uuid.Parse(s)
		if err != nil || !v.level(id).CanSeeHRData() {
			httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such person")
			return
		}
		person = id
	} else if !v.inReg {
		notInRegister(w, r)
		return
	}
	year := m.today().Year()
	if s := q.Get("year"); s != "" {
		y, err := strconv.Atoi(s)
		if err != nil || y < 2000 || y > 2100 {
			httpx.WriteInvalid(w, r, "year", "year must be between 2000 and 2100")
			return
		}
		year = y
	}
	b, err := VacationBalance(r.Context(), m.pool, person, year, m.today())
	if err != nil {
		m.internal(w, r, "balance", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, b)
}

func (m *Module) handleSetBalance(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.RequireHR(w, r)
	if !ok {
		return
	}
	person, err := uuid.Parse(r.PathValue("personId"))
	if err != nil {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such person")
		return
	}
	year, err := strconv.Atoi(r.PathValue("year"))
	if err != nil || year < 2000 || year > 2100 {
		httpx.WriteInvalid(w, r, "year", "year must be between 2000 and 2100")
		return
	}
	var req struct {
		EntitledDays int `json:"entitledDays"`
		CarriedDays  int `json:"carriedDays"`
	}
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if req.EntitledDays < 0 || req.EntitledDays > 100 {
		httpx.WriteInvalid(w, r, "entitledDays", "entitled days must be from 0 to 100")
		return
	}
	if req.CarriedDays < 0 || req.CarriedDays > 200 {
		httpx.WriteInvalid(w, r, "carriedDays", "carried days must be from 0 to 200")
		return
	}
	ctx := r.Context()
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		m.internal(w, r, "begin", err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := dbq.New(tx)
	if _, err := q.GetPerson(ctx, person); errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such person")
		return
	} else if err != nil {
		m.internal(w, r, "person", err)
		return
	}
	if _, err := q.UpsertVacationBalance(ctx, dbq.UpsertVacationBalanceParams{
		PersonID: person, Year: int32(year), EntitledDays: int32(req.EntitledDays), CarriedDays: int32(req.CarriedDays),
		UpdatedBy: uuid.NullUUID{UUID: p.User.ID, Valid: true},
	}); err != nil {
		m.internal(w, r, "upsert balance", err)
		return
	}
	if err := audit.Record(ctx, tx, r, audit.Entry{Actor: p.User.ID, Action: "vacation_balance.update", TargetType: "person", TargetID: person.String(),
		Details: map[string]any{"year": year, "entitledDays": req.EntitledDays, "carriedDays": req.CarriedDays}}); err != nil {
		m.internal(w, r, "audit", err)
		return
	}
	b, err := VacationBalance(ctx, tx, person, year, m.today())
	if err != nil {
		m.internal(w, r, "balance", err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		m.internal(w, r, "commit", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, b)
}
