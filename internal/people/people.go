package people

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/audit"
	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/db"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/httpx"
	"github.com/clbi/tootithr/internal/platform"
)

// service serves the person register's API.
type service struct {
	pool *pgxpool.Pool
	log  *slog.Logger
	d    platform.Deps
	now  func() time.Time
}

// Register adds the person register's routes. It is the module's entry in
// internal/modules.
func Register(r platform.Router, d platform.Deps) []platform.Job {
	s := &service{pool: d.Pool, log: d.Log, d: d, now: time.Now}
	r.HandleAPI("GET /api/v1/people", s.handleList)
	r.HandleAPI("POST /api/v1/people", s.handleCreate)
	r.HandleAPI("POST /api/v1/people/import", s.handleImport)
	r.HandleAPI("GET /api/v1/people/me", s.handleMe)
	r.HandleAPI("GET /api/v1/people/{personId}", s.handleGet)
	r.HandleAPI("PATCH /api/v1/people/{personId}", s.handleUpdate)
	r.HandleAPI("POST /api/v1/people/{personId}/invite", s.handleInvite)
	r.HandleAPI("GET /api/v1/org-units", s.handleListUnits)
	r.HandleAPI("POST /api/v1/org-units", s.handleCreateUnit)
	r.HandleAPI("PATCH /api/v1/org-units/{unitId}", s.handleUpdateUnit)
	r.HandleAPI("DELETE /api/v1/org-units/{unitId}", s.handleDeleteUnit)
	return nil
}

func (s *service) today() time.Time { return s.now() }

func (s *service) internal(w http.ResponseWriter, r *http.Request, what string, err error) {
	s.log.ErrorContext(r.Context(), what, "error", err)
	httpx.WriteInternal(w, r)
}

// handleList is the staff directory: everyone's directory fields. HR sees
// former staff too; others see current and upcoming people only.
func (s *service) handleList(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.Require(w, r)
	if !ok {
		return
	}
	rows, err := dbq.New(s.pool).ListPeople(r.Context())
	if err != nil {
		s.internal(w, r, "list people", err)
		return
	}
	hr := p.User.IsHr || p.User.IsAdmin
	out := make([]PersonView, 0, len(rows))
	for _, row := range rows {
		v := view(row, Directory, s.today())
		if v.Status == "former" && !hr {
			continue
		}
		out = append(out, v)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"people": out})
}

func (s *service) handleMe(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.Require(w, r)
	if !ok {
		return
	}
	me, found, err := Me(r.Context(), s.pool, p.User)
	if err != nil {
		s.internal(w, r, "find own person", err)
		return
	}
	if !found {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "du finns inte i personregistret")
		return
	}
	s.writePerson(w, r, p.User, me.ID, http.StatusOK)
}

func (s *service) handleGet(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.Require(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, "personId")
	if !ok {
		return
	}
	s.writePerson(w, r, p.User, id, http.StatusOK)
}

// writePerson writes the person as u may see them. Former staff are not
// found by people who could not see them in the directory.
func (s *service) writePerson(w http.ResponseWriter, r *http.Request, u dbq.User, id uuid.UUID, status int) {
	ctx := r.Context()
	d, err := dbq.New(s.pool).GetPersonDetails(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "personen finns inte")
		return
	}
	if err != nil {
		s.internal(w, r, "get person", err)
		return
	}
	level, err := Access(ctx, s.pool, u, id)
	if err != nil {
		s.internal(w, r, "check access", err)
		return
	}
	v := view(row(d), level, s.today())
	if v.Status == "former" && level < Manager {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "personen finns inte")
		return
	}
	httpx.WriteJSON(w, status, v)
}

// PersonInput is the body of create and update. A missing field is left as
// it is; an empty string clears a field.
type PersonInput struct {
	Email            *string `json:"email"`
	FirstName        *string `json:"firstName"`
	LastName         *string `json:"lastName"`
	Title            *string `json:"title"`
	EmploymentType   *string `json:"employmentType"`
	OrgUnitID        *string `json:"orgUnitId"`
	ManagerID        *string `json:"managerId"`
	StartDate        *string `json:"startDate"`
	EndDate          *string `json:"endDate"`
	WorkPhone        *string `json:"workPhone"`
	Location         *string `json:"location"`
	EmployeeNumber   *string `json:"employeeNumber"`
	Company          *string `json:"company"`
	EmergencyContact *string `json:"emergencyContact"`
	PersonalNumber   *string `json:"personalNumber"`
	BirthDate        *string `json:"birthDate"`
	PrivateEmail     *string `json:"privateEmail"`
	PrivatePhone     *string `json:"privatePhone"`
	StreetAddress    *string `json:"streetAddress"`
	PostalCode       *string `json:"postalCode"`
	City             *string `json:"city"`
	BankAccount      *string `json:"bankAccount"`
	HRNotes          *string `json:"hrNotes"`
}

// selfFields are what a person may change on their own record.
var selfFields = map[string]bool{
	"workPhone": true, "emergencyContact": true, "privateEmail": true, "privatePhone": true,
	"streetAddress": true, "postalCode": true, "city": true, "bankAccount": true,
}

// EmploymentTypes are the allowed values of employmentType.
var EmploymentTypes = []string{"permanent", "fixed_term", "probation", "hourly", "consultant"}

// fieldError is an invalid value in a field of the body.
type fieldError struct{ field, msg string }

func (e *fieldError) Error() string { return e.field + ": " + e.msg }

func invalid(field, format string, args ...any) error {
	return &fieldError{field, fmt.Sprintf(format, args...)}
}

// Apply sets the fields given in in on p and returns the names of the
// fields that changed. self limits the fields to those a person may change
// on their own record. It checks formats but not references (unit and
// manager exist, no loops); the caller does that.
func (in PersonInput) Apply(p *dbq.UpdatePersonParams, self bool, today time.Time) (changed []string, err error) {
	set := func(name string, v *string, dst *string, check func(string) (string, error)) {
		if err != nil || v == nil {
			return
		}
		if self && !selfFields[name] {
			err = invalid(name, "det här fältet ändras av HR")
			return
		}
		nv := strings.TrimSpace(*v)
		if check != nil {
			if nv, err = check(nv); err != nil {
				err = invalid(name, "%v", err)
				return
			}
		}
		if nv != *dst {
			*dst = nv
			changed = append(changed, name)
		}
	}
	setUUID := func(name string, v *string, dst *uuid.NullUUID) {
		if err != nil || v == nil {
			return
		}
		if self {
			err = invalid(name, "det här fältet ändras av HR")
			return
		}
		var nv uuid.NullUUID
		if s := strings.TrimSpace(*v); s != "" {
			id, perr := uuid.Parse(s)
			if perr != nil {
				err = invalid(name, "ogiltigt id")
				return
			}
			nv = uuid.NullUUID{UUID: id, Valid: true}
		}
		if nv != *dst {
			*dst = nv
			changed = append(changed, name)
		}
	}
	setDate := func(name string, v *string, dst *pgtype.Date) {
		if err != nil || v == nil {
			return
		}
		if self {
			err = invalid(name, "det här fältet ändras av HR")
			return
		}
		var nv pgtype.Date
		if s := strings.TrimSpace(*v); s != "" {
			t, perr := time.Parse(time.DateOnly, s)
			if perr != nil {
				err = invalid(name, "ange datum som ÅÅÅÅ-MM-DD")
				return
			}
			nv = pgtype.Date{Time: t, Valid: true}
		}
		if nv.Valid != dst.Valid || nv.Time != dst.Time {
			*dst = nv
			changed = append(changed, name)
		}
	}
	email := func(s string) (string, error) {
		a, err := mail.ParseAddress(s)
		if err != nil || a.Address != s {
			return "", errors.New("ange en giltig e-postadress")
		}
		return s, nil
	}
	optEmail := func(s string) (string, error) {
		if s == "" {
			return s, nil
		}
		return email(s)
	}
	employment := func(s string) (string, error) {
		for _, t := range EmploymentTypes {
			if s == t {
				return s, nil
			}
		}
		return "", errors.New("ska vara tillsvidare, visstid, provanställning, timanställd eller konsult")
	}
	var birthFromNumber *time.Time
	personal := func(s string) (string, error) {
		if s == "" {
			return s, nil
		}
		n, birth, err := NormalizePersonalNumber(s, today)
		if err == nil {
			birthFromNumber = &birth
		}
		return n, err
	}

	set("email", in.Email, &p.Email, email)
	set("firstName", in.FirstName, &p.FirstName, nil)
	set("lastName", in.LastName, &p.LastName, nil)
	set("title", in.Title, &p.Title, nil)
	set("employmentType", in.EmploymentType, &p.EmploymentType, employment)
	setUUID("orgUnitId", in.OrgUnitID, &p.OrgUnitID)
	setUUID("managerId", in.ManagerID, &p.ManagerID)
	setDate("startDate", in.StartDate, &p.StartDate)
	setDate("endDate", in.EndDate, &p.EndDate)
	set("workPhone", in.WorkPhone, &p.WorkPhone, nil)
	set("location", in.Location, &p.Location, nil)
	set("employeeNumber", in.EmployeeNumber, &p.EmployeeNumber, nil)
	set("company", in.Company, &p.Company, nil)
	set("emergencyContact", in.EmergencyContact, &p.EmergencyContact, nil)
	set("personalNumber", in.PersonalNumber, &p.PersonalNumber, personal)
	setDate("birthDate", in.BirthDate, &p.BirthDate)
	set("privateEmail", in.PrivateEmail, &p.PrivateEmail, optEmail)
	set("privatePhone", in.PrivatePhone, &p.PrivatePhone, nil)
	set("streetAddress", in.StreetAddress, &p.StreetAddress, nil)
	set("postalCode", in.PostalCode, &p.PostalCode, nil)
	set("city", in.City, &p.City, nil)
	set("bankAccount", in.BankAccount, &p.BankAccount, nil)
	set("hrNotes", in.HRNotes, &p.HrNotes, nil)
	if err != nil {
		return nil, err
	}
	// The date of birth follows from a new personal identity number unless
	// one was given.
	if birthFromNumber != nil && in.BirthDate == nil {
		nv := pgtype.Date{Time: *birthFromNumber, Valid: true}
		if !p.BirthDate.Valid || p.BirthDate.Time != nv.Time {
			p.BirthDate = nv
			changed = append(changed, "birthDate")
		}
	}
	if p.Email == "" {
		return nil, invalid("email", "ange en e-postadress")
	}
	if p.StartDate.Valid && p.EndDate.Valid && p.EndDate.Time.Before(p.StartDate.Time) {
		return nil, invalid("endDate", "slutdatum är före startdatum")
	}
	return changed, nil
}

func (s *service) handleCreate(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.RequireHR(w, r)
	if !ok {
		return
	}
	var in PersonInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	params := dbq.UpdatePersonParams{EmploymentType: "permanent"}
	changed, err := in.Apply(&params, false, s.today())
	if s.writeInputError(w, r, err) {
		return
	}
	var id uuid.UUID
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if err := checkReferences(r.Context(), tx, uuid.Nil, params); err != nil {
			return err
		}
		var err error
		if id, err = dbq.New(tx).CreatePerson(r.Context(), dbq.CreatePersonParams(withoutID(params))); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, r, audit.Entry{Actor: p.User.ID, Action: "person.create", TargetType: "person", TargetID: id.String(),
			Details: map[string]any{"name": DisplayName(params.FirstName, params.LastName, params.Email), "fields": changed}})
	})
	if s.writeWriteError(w, r, "create person", err) {
		return
	}
	s.writePerson(w, r, p.User, id, http.StatusCreated)
}

func (s *service) handleUpdate(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.Require(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, "personId")
	if !ok {
		return
	}
	var in PersonInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		level, err := Access(ctx, tx, p.User, id)
		if err != nil {
			return err
		}
		q := dbq.New(tx)
		cur, err := q.GetPerson(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if level == Directory && Status(cur.StartDate, cur.EndDate, s.today()) == "former" {
			return errNotFound
		}
		if level != Self && level != HR {
			return errForbidden
		}
		params := paramsOf(cur)
		changed, err := in.Apply(&params, level == Self, s.today())
		if err != nil {
			return err
		}
		if len(changed) == 0 {
			return nil
		}
		if err := checkReferences(ctx, tx, id, params); err != nil {
			return err
		}
		if err := q.UpdatePerson(ctx, params); err != nil {
			return err
		}
		return audit.Record(ctx, tx, r, audit.Entry{Actor: p.User.ID, Action: "person.update", TargetType: "person", TargetID: id.String(),
			Details: map[string]any{"name": DisplayName(params.FirstName, params.LastName, params.Email), "fields": changed}})
	})
	if s.writeWriteError(w, r, "update person", err) {
		return
	}
	s.writePerson(w, r, p.User, id, http.StatusOK)
}

var (
	errNotFound  = errors.New("not found")
	errForbidden = errors.New("forbidden")
)

// checkReferences checks that the unit and manager exist and that the
// manager is not the person or someone who reports to them.
func checkReferences(ctx context.Context, tx dbq.DBTX, id uuid.UUID, p dbq.UpdatePersonParams) error {
	q := dbq.New(tx)
	if p.OrgUnitID.Valid {
		if _, err := q.GetOrgUnit(ctx, p.OrgUnitID.UUID); errors.Is(err, pgx.ErrNoRows) {
			return invalid("orgUnitId", "avdelningen finns inte")
		} else if err != nil {
			return err
		}
	}
	if p.ManagerID.Valid {
		if _, err := q.GetPerson(ctx, p.ManagerID.UUID); errors.Is(err, pgx.ErrNoRows) {
			return invalid("managerId", "personen finns inte")
		} else if err != nil {
			return err
		}
		if id != uuid.Nil {
			loop, err := q.ManagerCycle(ctx, dbq.ManagerCycleParams{ManagerID: p.ManagerID.UUID, PersonID: id})
			if err != nil {
				return err
			}
			if loop {
				return invalid("managerId", "chefen kan inte vara personen själv eller någon under personen")
			}
		}
	}
	return nil
}

func paramsOf(p dbq.Person) dbq.UpdatePersonParams {
	return dbq.UpdatePersonParams{
		ID: p.ID, Email: p.Email, FirstName: p.FirstName, LastName: p.LastName, Title: p.Title,
		EmploymentType: p.EmploymentType, OrgUnitID: p.OrgUnitID, ManagerID: p.ManagerID,
		StartDate: p.StartDate, EndDate: p.EndDate, WorkPhone: p.WorkPhone, Location: p.Location,
		EmployeeNumber: p.EmployeeNumber, Company: p.Company, EmergencyContact: p.EmergencyContact,
		PersonalNumber: p.PersonalNumber, BirthDate: p.BirthDate, PrivateEmail: p.PrivateEmail,
		PrivatePhone: p.PrivatePhone, StreetAddress: p.StreetAddress, PostalCode: p.PostalCode, City: p.City,
		BankAccount: p.BankAccount, HrNotes: p.HrNotes,
	}
}

// createParams is UpdatePersonParams without the id, which has the same
// fields as CreatePersonParams.
type createParams struct {
	Email            string        `json:"email"`
	FirstName        string        `json:"firstName"`
	LastName         string        `json:"lastName"`
	Title            string        `json:"title"`
	EmploymentType   string        `json:"employmentType"`
	OrgUnitID        uuid.NullUUID `json:"orgUnitId"`
	ManagerID        uuid.NullUUID `json:"managerId"`
	StartDate        pgtype.Date   `json:"startDate"`
	EndDate          pgtype.Date   `json:"endDate"`
	WorkPhone        string        `json:"workPhone"`
	Location         string        `json:"location"`
	EmployeeNumber   string        `json:"employeeNumber"`
	Company          string        `json:"company"`
	EmergencyContact string        `json:"emergencyContact"`
	PersonalNumber   string        `json:"personalNumber"`
	BirthDate        pgtype.Date   `json:"birthDate"`
	PrivateEmail     string        `json:"privateEmail"`
	PrivatePhone     string        `json:"privatePhone"`
	StreetAddress    string        `json:"streetAddress"`
	PostalCode       string        `json:"postalCode"`
	City             string        `json:"city"`
	BankAccount      string        `json:"bankAccount"`
	HrNotes          string        `json:"hrNotes"`
}

func withoutID(p dbq.UpdatePersonParams) createParams {
	return createParams{
		p.Email, p.FirstName, p.LastName, p.Title, p.EmploymentType, p.OrgUnitID, p.ManagerID, p.StartDate, p.EndDate,
		p.WorkPhone, p.Location, p.EmployeeNumber, p.Company, p.EmergencyContact, p.PersonalNumber, p.BirthDate,
		p.PrivateEmail, p.PrivatePhone, p.StreetAddress, p.PostalCode, p.City, p.BankAccount, p.HrNotes,
	}
}

// writeInputError writes a fieldError as 400 and reports whether err was
// one.
func (s *service) writeInputError(w http.ResponseWriter, r *http.Request, err error) bool {
	var fe *fieldError
	if errors.As(err, &fe) {
		httpx.WriteInvalid(w, r, fe.field, fe.msg)
		return true
	}
	return false
}

// writeWriteError writes the response for an error from a change and
// reports whether there was one.
func (s *service) writeWriteError(w http.ResponseWriter, r *http.Request, what string, err error) bool {
	if err == nil {
		return false
	}
	if s.writeInputError(w, r, err) {
		return true
	}
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, errNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "personen finns inte")
	case errors.Is(err, errForbidden):
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "bara HR kan ändra den här personen")
	case errors.As(err, &pgErr) && pgErr.Code == "23505" && strings.Contains(pgErr.ConstraintName, "employee_number"):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, "en annan person har det här anställningsnumret")
	case errors.As(err, &pgErr) && pgErr.Code == "23505" && strings.Contains(pgErr.ConstraintName, "email"):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, "en annan person har den här e-postadressen")
	case errors.As(err, &pgErr) && pgErr.Code == "23505" && strings.Contains(pgErr.ConstraintName, "name"):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, "det finns redan en avdelning med det namnet här")
	default:
		s.internal(w, r, what, err)
	}
	return true
}

func pathID(w http.ResponseWriter, r *http.Request, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue(name))
	if err != nil {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "finns inte")
		return uuid.Nil, false
	}
	return id, true
}
