// Package onboarding is on- and offboarding (track 3 in docs/plan.md).
//
// HR keeps templates: lists of tasks, each with who does it (HR, the
// person's manager, the person, or one named person) and when, counted in
// days from the start date (onboarding) or end date (offboarding). A
// checklist is a template applied to one person, with real due dates and
// assignees. Assignees see their open tasks under "Mina uppgifter" and get
// an email reminder when a task is due soon or late (reminders.go).
//
// Who may do what (docs/permissions.md):
//   - HR staff and admins: everything.
//   - Managers: see, start and change checklists of the persons below them
//     in the reporting line, and tick any of their tasks.
//   - The person: sees their own checklists and ticks tasks assigned to
//     them.
//   - Anyone with a task in a checklist sees that checklist and ticks their
//     own tasks.
package onboarding

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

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

// Kinds of templates and checklists.
const (
	KindOnboarding  = "onboarding"
	KindOffboarding = "offboarding"
)

// Assignee roles of a task.
const (
	RoleHR      = "hr"
	RoleManager = "manager"
	RolePerson  = "person"
	RoleOther   = "other"
)

const (
	maxTasks      = 200
	maxTitle      = 200
	maxText       = 4000
	maxOffsetDays = 365
)

// Service serves the on- and offboarding API.
type Service struct {
	pool    *pgxpool.Pool
	log     *slog.Logger
	mailer  notify.Mailer
	baseURL string
	// now is time.Now, replaced in tests.
	now func() time.Time
}

// Register is the module's entry in internal/modules.
func Register(r platform.Router, d platform.Deps) []platform.Job {
	s := &Service{pool: d.Pool, log: d.Log, mailer: d.Mailer, baseURL: d.BaseURL, now: time.Now}
	s.Routes(r)
	return []platform.Job{s.RemindLoop}
}

// Routes registers the API.
func (s *Service) Routes(r platform.Router) {
	r.HandleAPI("GET /api/v1/onboarding/templates", s.listTemplates)
	r.HandleAPI("POST /api/v1/onboarding/templates", s.createTemplate)
	r.HandleAPI("GET /api/v1/onboarding/templates/{templateId}", s.getTemplate)
	r.HandleAPI("PUT /api/v1/onboarding/templates/{templateId}", s.updateTemplate)
	r.HandleAPI("DELETE /api/v1/onboarding/templates/{templateId}", s.deleteTemplate)
	r.HandleAPI("GET /api/v1/onboarding/people", s.listPeople)
	r.HandleAPI("GET /api/v1/onboarding/checklists", s.listChecklists)
	r.HandleAPI("POST /api/v1/onboarding/checklists", s.createChecklist)
	r.HandleAPI("GET /api/v1/onboarding/checklists/{checklistId}", s.getChecklist)
	r.HandleAPI("DELETE /api/v1/onboarding/checklists/{checklistId}", s.deleteChecklist)
	r.HandleAPI("POST /api/v1/onboarding/checklists/{checklistId}/tasks", s.addTask)
	r.HandleAPI("PATCH /api/v1/onboarding/tasks/{taskId}", s.updateTask)
	r.HandleAPI("DELETE /api/v1/onboarding/tasks/{taskId}", s.deleteTask)
	r.HandleAPI("GET /api/v1/onboarding/my-tasks", s.myTasks)
}

// ---- JSON shapes (openapi.yaml) ----

type personRef struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Email string    `json:"email,omitempty"`
	Title string    `json:"title,omitempty"`
}

type templateTaskJSON struct {
	Title            string     `json:"title"`
	Description      string     `json:"description"`
	AssigneeRole     string     `json:"assigneeRole"`
	AssigneePersonID *uuid.UUID `json:"assigneePersonId"`
	AssigneeName     string     `json:"assigneeName,omitempty"`
	OffsetDays       int        `json:"offsetDays"`
}

type templateJSON struct {
	ID          uuid.UUID          `json:"id"`
	Kind        string             `json:"kind"`
	Name        string             `json:"name"`
	Description string             `json:"description"`
	TaskCount   int                `json:"taskCount"`
	UpdatedAt   time.Time          `json:"updatedAt"`
	Tasks       []templateTaskJSON `json:"tasks,omitempty"`
}

type checklistJSON struct {
	ID         uuid.UUID  `json:"id"`
	Kind       string     `json:"kind"`
	Name       string     `json:"name"`
	AnchorDate string     `json:"anchorDate"`
	Person     personRef  `json:"person"`
	TaskCount  int        `json:"taskCount"`
	DoneCount  int        `json:"doneCount"`
	NextDue    *string    `json:"nextDue"`
	CreatedAt  time.Time  `json:"createdAt"`
	CanManage  *bool      `json:"canManage,omitempty"`
	Tasks      []taskJSON `json:"tasks,omitempty"`
}

type taskJSON struct {
	ID           uuid.UUID  `json:"id"`
	ChecklistID  uuid.UUID  `json:"checklistId"`
	Title        string     `json:"title"`
	Description  string     `json:"description"`
	AssigneeRole string     `json:"assigneeRole"`
	Assignee     *personRef `json:"assignee"`
	DueDate      string     `json:"dueDate"`
	Done         bool       `json:"done"`
	DoneAt       *time.Time `json:"doneAt"`
	DoneByName   string     `json:"doneByName"`
	CanTick      bool       `json:"canTick"`
}

type myTaskJSON struct {
	ID            uuid.UUID `json:"id"`
	ChecklistID   uuid.UUID `json:"checklistId"`
	ChecklistName string    `json:"checklistName"`
	Kind          string    `json:"kind"`
	Person        personRef `json:"person"`
	Title         string    `json:"title"`
	Description   string    `json:"description"`
	AssigneeRole  string    `json:"assigneeRole"`
	DueDate       string    `json:"dueDate"`
}

type onboardingPersonJSON struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Title     string    `json:"title"`
	StartDate *string   `json:"startDate"`
	EndDate   *string   `json:"endDate"`
}

// ---- helpers ----

func fullName(first, last string) string { return strings.TrimSpace(first + " " + last) }

const dateLayout = "2006-01-02"

func dateString(d pgtype.Date) string {
	if !d.Valid {
		return ""
	}
	return d.Time.Format(dateLayout)
}

func datePtr(d pgtype.Date) *string {
	if !d.Valid {
		return nil
	}
	s := dateString(d)
	return &s
}

func toDate(t time.Time) pgtype.Date {
	return pgtype.Date{Time: time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), Valid: true}
}

func parseDate(s string) (pgtype.Date, bool) {
	t, err := time.Parse(dateLayout, s)
	if err != nil || t.Year() < 1900 || t.Year() > 2200 {
		return pgtype.Date{}, false
	}
	return toDate(t), true
}

func addDays(d pgtype.Date, n int) pgtype.Date { return toDate(d.Time.AddDate(0, 0, n)) }

func nullUUID(id *uuid.UUID) uuid.NullUUID {
	if id == nil {
		return uuid.NullUUID{}
	}
	return uuid.NullUUID{UUID: *id, Valid: true}
}

func uuidPtr(id uuid.NullUUID) *uuid.UUID {
	if !id.Valid {
		return nil
	}
	return &id.UUID
}

func pathID(w http.ResponseWriter, r *http.Request, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue(name))
	if err != nil {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "not found")
		return uuid.Nil, false
	}
	return id, true
}

func notFound(w http.ResponseWriter, r *http.Request) {
	httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "not found")
}

func (s *Service) internal(w http.ResponseWriter, r *http.Request, what string, err error) {
	s.log.Error(what, "error", err, "request_id", httpx.RequestID(r.Context()))
	httpx.WriteInternal(w, r)
}

func (s *Service) tx(ctx context.Context, f func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, f)
}

// invalid is a validation error for one request field.
type invalid struct{ field, msg string }

func (e invalid) Error() string { return e.msg }

func writeIfInvalid(w http.ResponseWriter, r *http.Request, err error) bool {
	var v invalid
	if errors.As(err, &v) {
		httpx.WriteInvalid(w, r, v.field, v.msg)
		return true
	}
	return false
}

func validKind(k string) bool { return k == KindOnboarding || k == KindOffboarding }

func validRole(r string) bool {
	return r == RoleHR || r == RoleManager || r == RolePerson || r == RoleOther
}

// viewer is the signed-in user and, if they are in the register, their
// person.
type viewer struct {
	user     dbq.User
	person   dbq.Person
	inPeople bool
}

func (v viewer) hr() bool { return v.user.IsHr || v.user.IsAdmin }

func (v viewer) personID() uuid.NullUUID {
	if !v.inPeople {
		return uuid.NullUUID{}
	}
	return uuid.NullUUID{UUID: v.person.ID, Valid: true}
}

func (s *Service) viewer(w http.ResponseWriter, r *http.Request) (viewer, bool) {
	p, ok := auth.Require(w, r)
	if !ok {
		return viewer{}, false
	}
	me, in, err := people.Me(r.Context(), s.pool, p.User)
	if err != nil {
		s.internal(w, r, "onboarding: who am I", err)
		return viewer{}, false
	}
	return viewer{user: p.User, person: me, inPeople: in}, true
}

// canManagePerson reports whether v may start and change checklists of
// the person: HR, or someone above them in the reporting line.
func (s *Service) canManagePerson(ctx context.Context, v viewer, personID uuid.UUID) (bool, error) {
	if v.hr() {
		return true, nil
	}
	level, err := people.Access(ctx, s.pool, v.user, personID)
	return level == people.Manager, err
}

// ---- templates ----

func (s *Service) listTemplates(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.Require(w, r); !ok {
		return
	}
	rows, err := dbq.New(s.pool).ListOnboardingTemplates(r.Context())
	if err != nil {
		s.internal(w, r, "list onboarding templates", err)
		return
	}
	out := make([]templateJSON, 0, len(rows))
	for _, t := range rows {
		out = append(out, templateJSON{ID: t.ID, Kind: t.Kind, Name: t.Name, Description: t.Description, TaskCount: int(t.TaskCount), UpdatedAt: t.UpdatedAt})
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Service) loadTemplate(ctx context.Context, db dbq.DBTX, id uuid.UUID) (templateJSON, error) {
	q := dbq.New(db)
	t, err := q.GetOnboardingTemplate(ctx, id)
	if err != nil {
		return templateJSON{}, err
	}
	tasks, err := q.ListOnboardingTemplateTasks(ctx, id)
	if err != nil {
		return templateJSON{}, err
	}
	out := templateJSON{ID: t.ID, Kind: t.Kind, Name: t.Name, Description: t.Description, TaskCount: len(tasks), UpdatedAt: t.UpdatedAt, Tasks: []templateTaskJSON{}}
	for _, tt := range tasks {
		out.Tasks = append(out.Tasks, templateTaskJSON{
			Title: tt.Title, Description: tt.Description, AssigneeRole: tt.AssigneeRole,
			AssigneePersonID: uuidPtr(tt.AssigneePersonID), AssigneeName: tt.AssigneeName, OffsetDays: int(tt.OffsetDays),
		})
	}
	return out, nil
}

func (s *Service) getTemplate(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.Require(w, r); !ok {
		return
	}
	id, ok := pathID(w, r, "templateId")
	if !ok {
		return
	}
	t, err := s.loadTemplate(r.Context(), s.pool, id)
	if errors.Is(err, pgx.ErrNoRows) {
		notFound(w, r)
		return
	}
	if err != nil {
		s.internal(w, r, "get onboarding template", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, t)
}

type templateBody struct {
	Kind        string             `json:"kind"`
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Tasks       []templateTaskJSON `json:"tasks"`
}

func (b *templateBody) check() error {
	b.Name = strings.TrimSpace(b.Name)
	switch {
	case !validKind(b.Kind):
		return invalid{"kind", "kind must be onboarding or offboarding"}
	case b.Name == "" || len(b.Name) > maxTitle:
		return invalid{"name", "give a name of at most 200 characters"}
	case len(b.Description) > maxText:
		return invalid{"description", "the description is too long"}
	case len(b.Tasks) > maxTasks:
		return invalid{"tasks", "a template has at most 200 tasks"}
	}
	for i := range b.Tasks {
		t := &b.Tasks[i]
		t.Title = strings.TrimSpace(t.Title)
		field := fmt.Sprintf("tasks[%d]", i)
		switch {
		case t.Title == "" || len(t.Title) > maxTitle:
			return invalid{field + ".title", "every task needs a title of at most 200 characters"}
		case len(t.Description) > maxText:
			return invalid{field + ".description", "the description is too long"}
		case !validRole(t.AssigneeRole):
			return invalid{field + ".assigneeRole", "assigneeRole must be hr, manager, person or other"}
		case t.AssigneeRole == RoleOther && t.AssigneePersonID == nil:
			return invalid{field + ".assigneePersonId", "choose who does the task"}
		case t.OffsetDays < -maxOffsetDays || t.OffsetDays > maxOffsetDays:
			return invalid{field + ".offsetDays", "offsetDays must be between -365 and 365"}
		}
		if t.AssigneeRole != RoleOther {
			t.AssigneePersonID = nil
		}
	}
	return nil
}

// saveTemplateTasks replaces the tasks of template id.
func saveTemplateTasks(ctx context.Context, q *dbq.Queries, id uuid.UUID, tasks []templateTaskJSON) error {
	if err := q.DeleteOnboardingTemplateTasks(ctx, id); err != nil {
		return err
	}
	for i, t := range tasks {
		if t.AssigneePersonID != nil {
			if _, err := q.GetPerson(ctx, *t.AssigneePersonID); errors.Is(err, pgx.ErrNoRows) {
				return invalid{fmt.Sprintf("tasks[%d].assigneePersonId", i), "no such person"}
			} else if err != nil {
				return err
			}
		}
		if err := q.InsertOnboardingTemplateTask(ctx, dbq.InsertOnboardingTemplateTaskParams{
			TemplateID: id, Position: int32(i + 1), Title: t.Title, Description: t.Description,
			AssigneeRole: t.AssigneeRole, AssigneePersonID: nullUUID(t.AssigneePersonID), OffsetDays: int32(t.OffsetDays),
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) createTemplate(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.RequireHR(w, r)
	if !ok {
		return
	}
	var body templateBody
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if err := body.check(); err != nil {
		writeIfInvalid(w, r, err)
		return
	}
	var out templateJSON
	err := s.tx(r.Context(), func(tx pgx.Tx) error {
		q := dbq.New(tx)
		t, err := q.InsertOnboardingTemplate(r.Context(), dbq.InsertOnboardingTemplateParams{Kind: body.Kind, Name: body.Name, Description: body.Description})
		if err != nil {
			return err
		}
		if err := saveTemplateTasks(r.Context(), q, t.ID, body.Tasks); err != nil {
			return err
		}
		if err := audit.Record(r.Context(), tx, r, audit.Entry{Actor: p.User.ID, Action: "onboarding.template.create", TargetType: "onboarding_template", TargetID: t.ID.String(),
			Details: map[string]any{"name": t.Name, "kind": t.Kind, "tasks": len(body.Tasks)}}); err != nil {
			return err
		}
		out, err = s.loadTemplate(r.Context(), tx, t.ID)
		return err
	})
	if writeIfInvalid(w, r, err) {
		return
	}
	if err != nil {
		s.internal(w, r, "create onboarding template", err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, out)
}

func (s *Service) updateTemplate(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.RequireHR(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, "templateId")
	if !ok {
		return
	}
	var body templateBody
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if err := body.check(); err != nil {
		writeIfInvalid(w, r, err)
		return
	}
	var out templateJSON
	err := s.tx(r.Context(), func(tx pgx.Tx) error {
		q := dbq.New(tx)
		t, err := q.UpdateOnboardingTemplate(r.Context(), dbq.UpdateOnboardingTemplateParams{ID: id, Kind: body.Kind, Name: body.Name, Description: body.Description})
		if err != nil {
			return err
		}
		if err := saveTemplateTasks(r.Context(), q, id, body.Tasks); err != nil {
			return err
		}
		if err := audit.Record(r.Context(), tx, r, audit.Entry{Actor: p.User.ID, Action: "onboarding.template.update", TargetType: "onboarding_template", TargetID: id.String(),
			Details: map[string]any{"name": t.Name, "kind": t.Kind, "tasks": len(body.Tasks)}}); err != nil {
			return err
		}
		out, err = s.loadTemplate(r.Context(), tx, id)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		notFound(w, r)
		return
	}
	if writeIfInvalid(w, r, err) {
		return
	}
	if err != nil {
		s.internal(w, r, "update onboarding template", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Service) deleteTemplate(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.RequireHR(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, "templateId")
	if !ok {
		return
	}
	err := s.tx(r.Context(), func(tx pgx.Tx) error {
		q := dbq.New(tx)
		t, err := q.GetOnboardingTemplate(r.Context(), id)
		if err != nil {
			return err
		}
		if _, err := q.DeleteOnboardingTemplate(r.Context(), id); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, r, audit.Entry{Actor: p.User.ID, Action: "onboarding.template.delete", TargetType: "onboarding_template", TargetID: id.String(),
			Details: map[string]any{"name": t.Name}})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		notFound(w, r)
		return
	}
	if err != nil {
		s.internal(w, r, "delete onboarding template", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- people to start checklists for ----

func (s *Service) listPeople(w http.ResponseWriter, r *http.Request) {
	v, ok := s.viewer(w, r)
	if !ok {
		return
	}
	// scope=everyone lists everybody, to choose who does a task; that is
	// the staff directory, so dates are left out for all but HR.
	everyone := r.URL.Query().Get("scope") == "everyone"
	if !v.hr() && !v.inPeople && !everyone {
		httpx.WriteJSON(w, http.StatusOK, []onboardingPersonJSON{})
		return
	}
	rows, err := dbq.New(s.pool).OnboardingPeople(r.Context(), dbq.OnboardingPeopleParams{
		SeeAll: v.hr() || everyone, Viewer: v.personID(), Q: strings.TrimSpace(r.URL.Query().Get("q")),
	})
	if err != nil {
		s.internal(w, r, "list onboarding people", err)
		return
	}
	out := make([]onboardingPersonJSON, 0, len(rows))
	for _, p := range rows {
		pj := onboardingPersonJSON{ID: p.ID, Name: fullName(p.FirstName, p.LastName), Email: p.Email, Title: p.Title}
		if v.hr() || !everyone {
			pj.StartDate, pj.EndDate = datePtr(p.StartDate), datePtr(p.EndDate)
		}
		out = append(out, pj)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// ---- checklists ----

func (s *Service) listChecklists(w http.ResponseWriter, r *http.Request) {
	v, ok := s.viewer(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	state := q.Get("state")
	if state == "" {
		state = "open"
	}
	if state != "open" && state != "done" && state != "all" {
		httpx.WriteInvalid(w, r, "state", "state must be open, done or all")
		return
	}
	var personID uuid.NullUUID
	if pid := q.Get("personId"); pid != "" {
		id, err := uuid.Parse(pid)
		if err != nil {
			httpx.WriteInvalid(w, r, "personId", "personId is not a valid id")
			return
		}
		personID = uuid.NullUUID{UUID: id, Valid: true}
	}
	rows, err := dbq.New(s.pool).ListChecklists(r.Context(), dbq.ListChecklistsParams{SeeAll: v.hr(), Viewer: v.personID(), PersonID: personID, State: state})
	if err != nil {
		s.internal(w, r, "list checklists", err)
		return
	}
	out := make([]checklistJSON, 0, len(rows))
	for _, c := range rows {
		out = append(out, checklistJSON{
			ID: c.ID, Kind: c.Kind, Name: c.Name, AnchorDate: dateString(c.AnchorDate),
			Person:    personRef{ID: c.PersonID, Name: fullName(c.FirstName, c.LastName), Email: c.PersonEmail, Title: c.PersonTitle},
			TaskCount: int(c.TaskCount), DoneCount: int(c.DoneCount), NextDue: datePtr(c.NextDue), CreatedAt: c.CreatedAt,
		})
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

type createChecklistBody struct {
	PersonID   uuid.UUID `json:"personId"`
	TemplateID uuid.UUID `json:"templateId"`
	AnchorDate string    `json:"anchorDate"`
	Name       string    `json:"name"`
}

// resolveAssignee is who does a task with role for person p.
func resolveAssignee(role string, other uuid.NullUUID, p dbq.Person) uuid.NullUUID {
	switch role {
	case RoleManager:
		return p.ManagerID
	case RolePerson:
		return uuid.NullUUID{UUID: p.ID, Valid: true}
	case RoleOther:
		return other
	}
	return uuid.NullUUID{}
}

func (s *Service) createChecklist(w http.ResponseWriter, r *http.Request) {
	v, ok := s.viewer(w, r)
	if !ok {
		return
	}
	var body createChecklistBody
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	ctx := r.Context()
	q := dbq.New(s.pool)
	person, err := q.GetPerson(ctx, body.PersonID)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteInvalid(w, r, "personId", "no such person")
		return
	}
	if err != nil {
		s.internal(w, r, "create checklist: person", err)
		return
	}
	allowed, err := s.canManagePerson(ctx, v, person.ID)
	if err != nil {
		s.internal(w, r, "create checklist: access", err)
		return
	}
	if !allowed {
		httpx.WriteInvalid(w, r, "personId", "you can start checklists only for persons who report to you")
		return
	}
	tmpl, err := q.GetOnboardingTemplate(ctx, body.TemplateID)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteInvalid(w, r, "templateId", "no such template")
		return
	}
	if err != nil {
		s.internal(w, r, "create checklist: template", err)
		return
	}
	var anchor pgtype.Date
	switch {
	case body.AnchorDate != "":
		if anchor, ok = parseDate(body.AnchorDate); !ok {
			httpx.WriteInvalid(w, r, "anchorDate", "anchorDate must be a date (YYYY-MM-DD)")
			return
		}
	case tmpl.Kind == KindOnboarding && person.StartDate.Valid:
		anchor = person.StartDate
	case tmpl.Kind == KindOffboarding && person.EndDate.Valid:
		anchor = person.EndDate
	default:
		what := "start date"
		if tmpl.Kind == KindOffboarding {
			what = "end date"
		}
		httpx.WriteInvalid(w, r, "anchorDate", "the person has no "+what+"; give anchorDate")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = tmpl.Name
	}
	if len(name) > maxTitle {
		httpx.WriteInvalid(w, r, "name", "the name is too long")
		return
	}
	var id uuid.UUID
	err = s.tx(ctx, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		c, err := q.InsertChecklist(ctx, dbq.InsertChecklistParams{
			PersonID: person.ID, TemplateID: uuid.NullUUID{UUID: tmpl.ID, Valid: true}, Kind: tmpl.Kind, Name: name,
			AnchorDate: anchor, CreatedBy: uuid.NullUUID{UUID: v.user.ID, Valid: true},
		})
		if err != nil {
			return err
		}
		id = c.ID
		tasks, err := q.ListOnboardingTemplateTasks(ctx, tmpl.ID)
		if err != nil {
			return err
		}
		for _, t := range tasks {
			if _, err := q.InsertChecklistTask(ctx, dbq.InsertChecklistTaskParams{
				ChecklistID: c.ID, Position: t.Position, Title: t.Title, Description: t.Description,
				AssigneeRole: t.AssigneeRole, AssigneePersonID: resolveAssignee(t.AssigneeRole, t.AssigneePersonID, person),
				DueDate: addDays(anchor, int(t.OffsetDays)),
			}); err != nil {
				return err
			}
		}
		return audit.Record(ctx, tx, r, audit.Entry{Actor: v.user.ID, Action: "onboarding.checklist.create", TargetType: "checklist", TargetID: c.ID.String(),
			Details: map[string]any{"personId": person.ID, "kind": c.Kind, "name": c.Name, "template": tmpl.Name, "anchorDate": dateString(anchor), "tasks": len(tasks)}})
	})
	if err != nil {
		s.internal(w, r, "create checklist", err)
		return
	}
	s.writeChecklist(w, r, v, id, http.StatusCreated)
}

// checklistAccess is what v may do with checklist c and its tasks.
type checklistAccess struct {
	see, manage bool
}

func (s *Service) access(ctx context.Context, v viewer, c dbq.GetChecklistRow, tasks []dbq.ListChecklistTasksRow) (checklistAccess, error) {
	if v.hr() {
		return checklistAccess{see: true, manage: true}, nil
	}
	level, err := people.Access(ctx, s.pool, v.user, c.PersonID)
	if err != nil {
		return checklistAccess{}, err
	}
	a := checklistAccess{see: level.CanSeeHRData(), manage: level == people.Manager}
	if !a.see && v.inPeople {
		for _, t := range tasks {
			if t.AssigneePersonID.Valid && t.AssigneePersonID.UUID == v.person.ID {
				a.see = true
				break
			}
		}
	}
	return a, nil
}

func (a checklistAccess) canTick(v viewer, assignee uuid.NullUUID) bool {
	return a.manage || (v.inPeople && assignee.Valid && assignee.UUID == v.person.ID)
}

// load reads a checklist with its tasks and what v may do with it.
// pgx.ErrNoRows means it does not exist or v may not see it.
func (s *Service) load(ctx context.Context, v viewer, id uuid.UUID) (dbq.GetChecklistRow, []dbq.ListChecklistTasksRow, checklistAccess, error) {
	q := dbq.New(s.pool)
	c, err := q.GetChecklist(ctx, id)
	if err != nil {
		return c, nil, checklistAccess{}, err
	}
	tasks, err := q.ListChecklistTasks(ctx, id)
	if err != nil {
		return c, nil, checklistAccess{}, err
	}
	a, err := s.access(ctx, v, c, tasks)
	if err != nil {
		return c, nil, a, err
	}
	if !a.see {
		return c, nil, a, pgx.ErrNoRows
	}
	return c, tasks, a, nil
}

func (s *Service) writeChecklist(w http.ResponseWriter, r *http.Request, v viewer, id uuid.UUID, status int) {
	c, tasks, a, err := s.load(r.Context(), v, id)
	if errors.Is(err, pgx.ErrNoRows) {
		notFound(w, r)
		return
	}
	if err != nil {
		s.internal(w, r, "get checklist", err)
		return
	}
	manage := a.manage
	out := checklistJSON{
		ID: c.ID, Kind: c.Kind, Name: c.Name, AnchorDate: dateString(c.AnchorDate),
		Person:    personRef{ID: c.PersonID, Name: fullName(c.FirstName, c.LastName), Email: c.PersonEmail, Title: c.PersonTitle},
		TaskCount: len(tasks), CreatedAt: c.CreatedAt, CanManage: &manage, Tasks: []taskJSON{},
	}
	for _, t := range tasks {
		if t.DoneAt != nil {
			out.DoneCount++
		} else if out.NextDue == nil {
			d := dateString(t.DueDate)
			out.NextDue = &d
		}
		tj := taskJSON{
			ID: t.ID, ChecklistID: t.ChecklistID, Title: t.Title, Description: t.Description, AssigneeRole: t.AssigneeRole,
			DueDate: dateString(t.DueDate), Done: t.DoneAt != nil, DoneAt: t.DoneAt, DoneByName: t.DoneByName,
			CanTick: a.canTick(v, t.AssigneePersonID),
		}
		if t.AssigneePersonID.Valid {
			tj.Assignee = &personRef{ID: t.AssigneePersonID.UUID, Name: t.AssigneeName}
		}
		out.Tasks = append(out.Tasks, tj)
	}
	httpx.WriteJSON(w, status, out)
}

func (s *Service) getChecklist(w http.ResponseWriter, r *http.Request) {
	v, ok := s.viewer(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, "checklistId")
	if !ok {
		return
	}
	s.writeChecklist(w, r, v, id, http.StatusOK)
}

func (s *Service) deleteChecklist(w http.ResponseWriter, r *http.Request) {
	v, ok := s.viewer(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, "checklistId")
	if !ok {
		return
	}
	c, _, a, err := s.load(r.Context(), v, id)
	if errors.Is(err, pgx.ErrNoRows) {
		notFound(w, r)
		return
	}
	if err != nil {
		s.internal(w, r, "delete checklist", err)
		return
	}
	if !a.manage {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only HR and the person's managers can remove a checklist")
		return
	}
	err = s.tx(r.Context(), func(tx pgx.Tx) error {
		if _, err := dbq.New(tx).DeleteChecklist(r.Context(), id); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, r, audit.Entry{Actor: v.user.ID, Action: "onboarding.checklist.delete", TargetType: "checklist", TargetID: id.String(),
			Details: map[string]any{"personId": c.PersonID, "name": c.Name}})
	})
	if err != nil {
		s.internal(w, r, "delete checklist", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- tasks ----

type taskBody struct {
	Title            *string    `json:"title"`
	Description      *string    `json:"description"`
	AssigneeRole     *string    `json:"assigneeRole"`
	AssigneePersonID *uuid.UUID `json:"assigneePersonId"`
	DueDate          *string    `json:"dueDate"`
	Done             *bool      `json:"done"`
}

func (b taskBody) changesPlan() bool {
	return b.Title != nil || b.Description != nil || b.AssigneeRole != nil || b.AssigneePersonID != nil || b.DueDate != nil
}

// plan is the editable part of a task.
type plan struct {
	title, description, role string
	assignee                 uuid.NullUUID
	due                      pgtype.Date
}

// apply changes p by b for a task in a checklist of person.
func (b taskBody) apply(ctx context.Context, q *dbq.Queries, p *plan, person dbq.Person) error {
	if b.Title != nil {
		p.title = strings.TrimSpace(*b.Title)
	}
	if p.title == "" || len(p.title) > maxTitle {
		return invalid{"title", "give a title of at most 200 characters"}
	}
	if b.Description != nil {
		p.description = *b.Description
	}
	if len(p.description) > maxText {
		return invalid{"description", "the description is too long"}
	}
	if b.DueDate != nil {
		d, ok := parseDate(*b.DueDate)
		if !ok {
			return invalid{"dueDate", "dueDate must be a date (YYYY-MM-DD)"}
		}
		p.due = d
	}
	if !p.due.Valid {
		return invalid{"dueDate", "give a due date"}
	}
	if b.AssigneeRole != nil || b.AssigneePersonID != nil {
		if b.AssigneeRole != nil {
			p.role = *b.AssigneeRole
		}
		if !validRole(p.role) {
			return invalid{"assigneeRole", "assigneeRole must be hr, manager, person or other"}
		}
		if p.role == RoleOther {
			if b.AssigneePersonID == nil {
				return invalid{"assigneePersonId", "choose who does the task"}
			}
			if _, err := q.GetPerson(ctx, *b.AssigneePersonID); errors.Is(err, pgx.ErrNoRows) {
				return invalid{"assigneePersonId", "no such person"}
			} else if err != nil {
				return err
			}
		}
		p.assignee = resolveAssignee(p.role, nullUUID(b.AssigneePersonID), person)
	}
	return nil
}

func (s *Service) addTask(w http.ResponseWriter, r *http.Request) {
	v, ok := s.viewer(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, "checklistId")
	if !ok {
		return
	}
	var body taskBody
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	ctx := r.Context()
	c, _, a, err := s.load(ctx, v, id)
	if errors.Is(err, pgx.ErrNoRows) {
		notFound(w, r)
		return
	}
	if err != nil {
		s.internal(w, r, "add checklist task", err)
		return
	}
	if !a.manage {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only HR and the person's managers can add tasks")
		return
	}
	if body.AssigneeRole == nil {
		role := RoleHR
		body.AssigneeRole = &role
	}
	err = s.tx(ctx, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		person, err := q.GetPerson(ctx, c.PersonID)
		if err != nil {
			return err
		}
		var p plan
		if err := body.apply(ctx, q, &p, person); err != nil {
			return err
		}
		pos, err := q.NextChecklistTaskPosition(ctx, id)
		if err != nil {
			return err
		}
		t, err := q.InsertChecklistTask(ctx, dbq.InsertChecklistTaskParams{
			ChecklistID: id, Position: pos, Title: p.title, Description: p.description,
			AssigneeRole: p.role, AssigneePersonID: p.assignee, DueDate: p.due,
		})
		if err != nil {
			return err
		}
		if err := q.TouchChecklist(ctx, id); err != nil {
			return err
		}
		return audit.Record(ctx, tx, r, audit.Entry{Actor: v.user.ID, Action: "onboarding.task.create", TargetType: "checklist", TargetID: id.String(),
			Details: map[string]any{"taskId": t.ID, "title": t.Title, "assigneeRole": t.AssigneeRole, "dueDate": dateString(t.DueDate)}})
	})
	if writeIfInvalid(w, r, err) {
		return
	}
	if err != nil {
		s.internal(w, r, "add checklist task", err)
		return
	}
	s.writeChecklist(w, r, v, id, http.StatusCreated)
}

// loadTask reads a task and its checklist as seen by v.
func (s *Service) loadTask(w http.ResponseWriter, r *http.Request, v viewer) (dbq.ChecklistTask, dbq.GetChecklistRow, checklistAccess, bool) {
	id, ok := pathID(w, r, "taskId")
	if !ok {
		return dbq.ChecklistTask{}, dbq.GetChecklistRow{}, checklistAccess{}, false
	}
	t, err := dbq.New(s.pool).GetChecklistTask(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		notFound(w, r)
		return t, dbq.GetChecklistRow{}, checklistAccess{}, false
	}
	if err != nil {
		s.internal(w, r, "get checklist task", err)
		return t, dbq.GetChecklistRow{}, checklistAccess{}, false
	}
	c, _, a, err := s.load(r.Context(), v, t.ChecklistID)
	if errors.Is(err, pgx.ErrNoRows) {
		notFound(w, r)
		return t, c, a, false
	}
	if err != nil {
		s.internal(w, r, "get checklist task", err)
		return t, c, a, false
	}
	return t, c, a, true
}

func (s *Service) updateTask(w http.ResponseWriter, r *http.Request) {
	v, ok := s.viewer(w, r)
	if !ok {
		return
	}
	var body taskBody
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	t, c, a, ok := s.loadTask(w, r, v)
	if !ok {
		return
	}
	if body.changesPlan() && !a.manage {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only HR and the person's managers can change a task")
		return
	}
	if body.Done != nil && !a.canTick(v, t.AssigneePersonID) {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "you can tick only your own tasks")
		return
	}
	ctx := r.Context()
	err := s.tx(ctx, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		details := map[string]any{"taskId": t.ID, "title": t.Title}
		if body.changesPlan() {
			person, err := q.GetPerson(ctx, c.PersonID)
			if err != nil {
				return err
			}
			p := plan{title: t.Title, description: t.Description, role: t.AssigneeRole, assignee: t.AssigneePersonID, due: t.DueDate}
			if err := body.apply(ctx, q, &p, person); err != nil {
				return err
			}
			nt, err := q.UpdateChecklistTaskPlan(ctx, dbq.UpdateChecklistTaskPlanParams{
				ID: t.ID, Title: p.title, Description: p.description, DueDate: p.due, AssigneeRole: p.role, AssigneePersonID: p.assignee,
			})
			if err != nil {
				return err
			}
			details["title"] = nt.Title
			details["dueDate"] = dateString(nt.DueDate)
			details["assigneeRole"] = nt.AssigneeRole
			if nt.AssigneePersonID.Valid {
				details["assigneePersonId"] = nt.AssigneePersonID.UUID
			}
		}
		if body.Done != nil {
			if _, err := q.SetChecklistTaskDone(ctx, dbq.SetChecklistTaskDoneParams{ID: t.ID, Done: *body.Done, DoneBy: uuid.NullUUID{UUID: v.user.ID, Valid: true}}); err != nil {
				return err
			}
			details["done"] = *body.Done
		}
		if err := q.TouchChecklist(ctx, c.ID); err != nil {
			return err
		}
		return audit.Record(ctx, tx, r, audit.Entry{Actor: v.user.ID, Action: "onboarding.task.update", TargetType: "checklist", TargetID: c.ID.String(), Details: details})
	})
	if writeIfInvalid(w, r, err) {
		return
	}
	if err != nil {
		s.internal(w, r, "update checklist task", err)
		return
	}
	s.writeChecklist(w, r, v, c.ID, http.StatusOK)
}

func (s *Service) deleteTask(w http.ResponseWriter, r *http.Request) {
	v, ok := s.viewer(w, r)
	if !ok {
		return
	}
	t, c, a, ok := s.loadTask(w, r, v)
	if !ok {
		return
	}
	if !a.manage {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only HR and the person's managers can remove a task")
		return
	}
	err := s.tx(r.Context(), func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if _, err := q.DeleteChecklistTask(r.Context(), t.ID); err != nil {
			return err
		}
		if err := q.TouchChecklist(r.Context(), c.ID); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, r, audit.Entry{Actor: v.user.ID, Action: "onboarding.task.delete", TargetType: "checklist", TargetID: c.ID.String(),
			Details: map[string]any{"taskId": t.ID, "title": t.Title}})
	})
	if err != nil {
		s.internal(w, r, "delete checklist task", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) myTasks(w http.ResponseWriter, r *http.Request) {
	v, ok := s.viewer(w, r)
	if !ok {
		return
	}
	rows, err := dbq.New(s.pool).MyChecklistTasks(r.Context(), dbq.MyChecklistTasksParams{Viewer: v.personID(), IsHr: v.hr()})
	if err != nil {
		s.internal(w, r, "my checklist tasks", err)
		return
	}
	out := make([]myTaskJSON, 0, len(rows))
	for _, t := range rows {
		out = append(out, myTaskJSON{
			ID: t.ID, ChecklistID: t.ChecklistID, ChecklistName: t.ChecklistName, Kind: t.Kind,
			Person: personRef{ID: t.PersonID, Name: fullName(t.FirstName, t.LastName)},
			Title:  t.Title, Description: t.Description, AssigneeRole: t.AssigneeRole, DueDate: dateString(t.DueDate),
		})
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
