// Package reviews holds reviews and goals (track 4 in docs/plan.md).
//
// A review is a scheduled conversation between a person and the manager
// who holds it: a development review (medarbetarsamtal), a salary review
// (lönesamtal) or a follow-up. It has three texts:
//
//   - preparation: written by the person before the conversation; their
//     managers and HR read it.
//   - notes: written by the holder (or HR), shared with the person.
//   - managerNotes: for managers and HR only, never shown to the person.
//
// Managers (anyone above the person in the reporting line) and HR plan,
// change and delete reviews. Goals belong to a person, usually set in a
// review; the person, their managers and HR all keep them up to date.
// Every change is written to the audit log, with the names of the changed
// fields but never the texts.
package reviews

import (
	"errors"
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
	"github.com/clbi/tootithr/internal/people"
	"github.com/clbi/tootithr/internal/platform"
)

var (
	kinds        = []string{"development", "salary", "follow_up"}
	statuses     = []string{"planned", "held", "cancelled"}
	goalStatuses = []string{"open", "done", "dropped"}
)

// maxText is the longest note, preparation or goal description.
const maxText = 50000

// Register adds the routes of reviews and goals.
func Register(r platform.Router, d platform.Deps) []platform.Job {
	s := &service{pool: d.Pool, log: d.Log}
	r.HandleAPI("GET /api/v1/reviews", s.handleList)
	r.HandleAPI("POST /api/v1/reviews", s.handleCreate)
	r.HandleAPI("GET /api/v1/reviews/people", s.handlePeople)
	r.HandleAPI("GET /api/v1/reviews/{reviewId}", s.handleGet)
	r.HandleAPI("PATCH /api/v1/reviews/{reviewId}", s.handleUpdate)
	r.HandleAPI("DELETE /api/v1/reviews/{reviewId}", s.handleDelete)
	r.HandleAPI("GET /api/v1/goals", s.handleListGoals)
	r.HandleAPI("POST /api/v1/goals", s.handleCreateGoal)
	r.HandleAPI("PATCH /api/v1/goals/{goalId}", s.handleUpdateGoal)
	r.HandleAPI("DELETE /api/v1/goals/{goalId}", s.handleDeleteGoal)
	return nil
}

type service struct {
	pool *pgxpool.Pool
	log  *slog.Logger
}

// Summary is a review in lists.
type Summary struct {
	ID          uuid.UUID  `json:"id"`
	PersonID    uuid.UUID  `json:"personId"`
	PersonName  string     `json:"personName"`
	HolderID    *uuid.UUID `json:"holderId,omitempty"`
	HolderName  string     `json:"holderName"`
	Kind        string     `json:"kind"`
	Status      string     `json:"status"`
	ScheduledAt *time.Time `json:"scheduledAt,omitempty"`
	GoalCount   int32      `json:"goalCount"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

// Review is one review with its texts.
type Review struct {
	Summary
	Preparation string `json:"preparation"`
	Notes       string `json:"notes"`
	// ManagerNotes is left out for the person themselves.
	ManagerNotes *string `json:"managerNotes,omitempty"`
	// CanManage: the caller plans and writes notes (managers and HR).
	CanManage bool `json:"canManage"`
	// CanPrepare: the caller is the person and writes the preparation.
	CanPrepare bool   `json:"canPrepare"`
	Goals      []Goal `json:"goals"`
}

// Goal is one of a person's goals.
type Goal struct {
	ID          uuid.UUID  `json:"id"`
	PersonID    uuid.UUID  `json:"personId"`
	ReviewID    *uuid.UUID `json:"reviewId,omitempty"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	DueDate     *string    `json:"dueDate,omitempty"`
	Status      string     `json:"status"`
	Progress    string     `json:"progress"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

func nullID(id uuid.NullUUID) *uuid.UUID {
	if !id.Valid {
		return nil
	}
	v := id.UUID
	return &v
}

func toGoal(g dbq.Goal) Goal {
	out := Goal{
		ID: g.ID, PersonID: g.PersonID, ReviewID: nullID(g.ReviewID), Title: g.Title,
		Description: g.Description, Status: g.Status, Progress: g.Progress, UpdatedAt: g.UpdatedAt,
	}
	if g.DueDate.Valid {
		d := g.DueDate.Time.Format(time.DateOnly)
		out.DueDate = &d
	}
	return out
}

func toReview(r dbq.GetReviewRow, level people.Level, goals []dbq.Goal) Review {
	out := Review{
		Summary: Summary{
			ID: r.ID, PersonID: r.PersonID, PersonName: r.PersonName, HolderID: nullID(r.HolderID),
			HolderName: r.HolderName, Kind: r.Kind, Status: r.Status, ScheduledAt: r.ScheduledAt, UpdatedAt: r.UpdatedAt,
		},
		Preparation: r.Preparation,
		Notes:       r.Notes,
		CanManage:   canManage(level),
		CanPrepare:  level == people.Self,
		Goals:       []Goal{},
	}
	if level != people.Self {
		notes := r.ManagerNotes
		out.ManagerNotes = &notes
	}
	for _, g := range goals {
		if g.ReviewID.Valid && g.ReviewID.UUID == r.ID || g.Status == "open" {
			out.Goals = append(out.Goals, toGoal(g))
		}
	}
	out.GoalCount = int32(len(out.Goals))
	return out
}

// canManage: managers and HR plan reviews and write their notes.
func canManage(l people.Level) bool { return l == people.Manager || l == people.HR }

// viewer is what list queries need to know about the caller.
type viewer struct {
	all     bool
	me      uuid.UUID
	found   bool
	reports []uuid.UUID
}

func (s *service) viewer(r *http.Request, u dbq.User) (viewer, error) {
	v := viewer{all: u.IsHr || u.IsAdmin, reports: []uuid.UUID{}}
	me, found, err := people.Me(r.Context(), s.pool, u)
	if err != nil {
		return v, err
	}
	v.me, v.found = me.ID, found
	if found && !v.all {
		v.reports, err = dbq.New(s.pool).ReportIDs(r.Context(), me.ID)
	}
	return v, err
}

// personAccess parses a person id and returns the caller's level for it.
// A person the caller may not see beyond the directory is 404.
func (s *service) personAccess(w http.ResponseWriter, r *http.Request, u dbq.User, raw string) (dbq.Person, people.Level, bool) {
	notFound := func() {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "person not found")
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		notFound()
		return dbq.Person{}, 0, false
	}
	level, err := people.Access(r.Context(), s.pool, u, id)
	if err != nil {
		s.internal(w, r, "check access", err)
		return dbq.Person{}, 0, false
	}
	if !level.CanSeeHRData() {
		notFound()
		return dbq.Person{}, 0, false
	}
	p, err := dbq.New(s.pool).GetPerson(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		notFound()
		return p, 0, false
	}
	if err != nil {
		s.internal(w, r, "get person", err)
		return p, 0, false
	}
	return p, level, true
}

func (s *service) handleList(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.Require(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	params := dbq.ListReviewsParams{}
	if v := query.Get("personId"); v != "" {
		person, _, ok := s.personAccess(w, r, p.User, v)
		if !ok {
			return
		}
		params.PersonID = uuid.NullUUID{UUID: person.ID, Valid: true}
	}
	if v := query.Get("status"); v != "" {
		if !contains(statuses, v) {
			httpx.WriteInvalid(w, r, "status", "unknown status")
			return
		}
		params.Status = pgtype.Text{String: v, Valid: true}
	}
	v, err := s.viewer(r, p.User)
	if err != nil {
		s.internal(w, r, "find viewer", err)
		return
	}
	params.SeeAll, params.Me, params.Reports = v.all, v.me, v.reports
	rows, err := dbq.New(s.pool).ListReviews(r.Context(), params)
	if err != nil {
		s.internal(w, r, "list reviews", err)
		return
	}
	out := make([]Summary, 0, len(rows))
	for _, row := range rows {
		out = append(out, Summary{
			ID: row.ID, PersonID: row.PersonID, PersonName: row.PersonName, HolderID: nullID(row.HolderID),
			HolderName: row.HolderName, Kind: row.Kind, Status: row.Status, ScheduledAt: row.ScheduledAt,
			GoalCount: row.GoalCount, UpdatedAt: row.UpdatedAt,
		})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"reviews": out})
}

// PersonRef is a person one can plan reviews for.
type PersonRef struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Email string    `json:"email"`
	Self  bool      `json:"self"`
}

// handlePeople lists whom the caller can plan reviews for: their reports,
// or everyone for HR.
func (s *service) handlePeople(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.Require(w, r)
	if !ok {
		return
	}
	v, err := s.viewer(r, p.User)
	if err != nil {
		s.internal(w, r, "find viewer", err)
		return
	}
	rows, err := dbq.New(s.pool).PeopleNamed(r.Context(), dbq.PeopleNamedParams{SeeAll: v.all, Ids: v.reports})
	if err != nil {
		s.internal(w, r, "list people", err)
		return
	}
	out := make([]PersonRef, 0, len(rows))
	for _, row := range rows {
		out = append(out, PersonRef{ID: row.ID, Name: row.Name, Email: row.Email, Self: v.found && row.ID == v.me})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"people": out})
}

type createRequest struct {
	PersonID    string     `json:"personId"`
	Kind        string     `json:"kind"`
	ScheduledAt *time.Time `json:"scheduledAt"`
	HolderID    *string    `json:"holderId"`
}

func (s *service) handleCreate(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.Require(w, r)
	if !ok {
		return
	}
	var req createRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	person, level, ok := s.personAccess(w, r, p.User, req.PersonID)
	if !ok {
		return
	}
	if !canManage(level) {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only managers and HR plan reviews")
		return
	}
	if req.Kind == "" {
		req.Kind = "development"
	}
	if !contains(kinds, req.Kind) {
		httpx.WriteInvalid(w, r, "kind", "unknown kind of review")
		return
	}
	ctx := r.Context()
	holder := person.ManagerID
	if level == people.Manager {
		me, _, err := people.Me(ctx, s.pool, p.User)
		if err != nil {
			s.internal(w, r, "find person", err)
			return
		}
		holder = uuid.NullUUID{UUID: me.ID, Valid: true}
	} else if req.HolderID != nil {
		var ok bool
		if holder, ok = s.parseHolder(w, r, *req.HolderID); !ok {
			return
		}
	}
	var id uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		id, err = dbq.New(tx).InsertReview(ctx, dbq.InsertReviewParams{
			PersonID: person.ID, HolderID: holder, Kind: req.Kind, ScheduledAt: req.ScheduledAt,
			CreatedBy: uuid.NullUUID{UUID: p.User.ID, Valid: true},
		})
		if err != nil {
			return err
		}
		return audit.Record(ctx, tx, r, audit.Entry{
			Actor: p.User.ID, Action: "review.create", TargetType: "review", TargetID: id.String(),
			Details: map[string]any{"personId": person.ID, "kind": req.Kind, "scheduledAt": req.ScheduledAt},
		})
	})
	if err != nil {
		s.internal(w, r, "create review", err)
		return
	}
	s.writeReview(w, r, id, level, http.StatusCreated)
}

// parseHolder checks a holder id from HR: empty clears it, otherwise it
// must be a person in the register.
func (s *service) parseHolder(w http.ResponseWriter, r *http.Request, raw string) (uuid.NullUUID, bool) {
	if raw == "" {
		return uuid.NullUUID{}, true
	}
	id, err := uuid.Parse(raw)
	if err == nil {
		_, err = dbq.New(s.pool).GetPerson(r.Context(), id)
	}
	if err != nil {
		httpx.WriteInvalid(w, r, "holderId", "the holder is not in the person register")
		return uuid.NullUUID{}, false
	}
	return uuid.NullUUID{UUID: id, Valid: true}, true
}

func (s *service) writeReview(w http.ResponseWriter, r *http.Request, id uuid.UUID, level people.Level, status int) {
	q := dbq.New(s.pool)
	rev, err := q.GetReview(r.Context(), id)
	if err != nil {
		s.internal(w, r, "get review", err)
		return
	}
	goals, err := q.ListGoals(r.Context(), rev.PersonID)
	if err != nil {
		s.internal(w, r, "list goals", err)
		return
	}
	httpx.WriteJSON(w, status, toReview(rev, level, goals))
}

// load returns the review in the path and the caller's level for its
// person, or writes 404.
func (s *service) load(w http.ResponseWriter, r *http.Request) (dbq.User, dbq.GetReviewRow, people.Level, bool) {
	p, ok := auth.Require(w, r)
	if !ok {
		return dbq.User{}, dbq.GetReviewRow{}, 0, false
	}
	notFound := func() {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "review not found")
	}
	id, err := uuid.Parse(r.PathValue("reviewId"))
	if err != nil {
		notFound()
		return p.User, dbq.GetReviewRow{}, 0, false
	}
	rev, err := dbq.New(s.pool).GetReview(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		notFound()
		return p.User, rev, 0, false
	}
	if err != nil {
		s.internal(w, r, "get review", err)
		return p.User, rev, 0, false
	}
	level, err := people.Access(r.Context(), s.pool, p.User, rev.PersonID)
	if err != nil {
		s.internal(w, r, "check access", err)
		return p.User, rev, 0, false
	}
	if !level.CanSeeHRData() {
		notFound()
		return p.User, rev, 0, false
	}
	return p.User, rev, level, true
}

func (s *service) handleGet(w http.ResponseWriter, r *http.Request) {
	_, rev, level, ok := s.load(w, r)
	if ok {
		s.writeReview(w, r, rev.ID, level, http.StatusOK)
	}
}

type updateRequest struct {
	Kind         *string `json:"kind"`
	Status       *string `json:"status"`
	HolderID     *string `json:"holderId"`
	ScheduledAt  *string `json:"scheduledAt"`
	Preparation  *string `json:"preparation"`
	Notes        *string `json:"notes"`
	ManagerNotes *string `json:"managerNotes"`
}

func (s *service) handleUpdate(w http.ResponseWriter, r *http.Request) {
	u, rev, level, ok := s.load(w, r)
	if !ok {
		return
	}
	var req updateRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	forbidden := func(msg string) {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, msg)
	}
	managerFields := req.Kind != nil || req.Status != nil || req.HolderID != nil || req.ScheduledAt != nil || req.Notes != nil || req.ManagerNotes != nil
	if managerFields && !canManage(level) {
		forbidden("only managers and HR change the review and its notes")
		return
	}
	if req.Preparation != nil && level != people.Self {
		forbidden("only the person writes their preparation")
		return
	}
	if req.HolderID != nil && level != people.HR {
		forbidden("only HR changes who holds a review")
		return
	}
	p := dbq.UpdateReviewParams{
		ID: rev.ID, HolderID: rev.HolderID, Kind: rev.Kind, Status: rev.Status, ScheduledAt: rev.ScheduledAt,
		Preparation: rev.Preparation, Notes: rev.Notes, ManagerNotes: rev.ManagerNotes,
	}
	var changed []string
	setText := func(field string, dst *string, v *string) bool {
		if v == nil || *v == *dst {
			return true
		}
		if len(*v) > maxText {
			httpx.WriteInvalid(w, r, field, "the text is too long")
			return false
		}
		*dst = *v
		changed = append(changed, field)
		return true
	}
	setEnum := func(field string, dst *string, v *string, allowed []string) bool {
		if v == nil || *v == *dst {
			return true
		}
		if !contains(allowed, *v) {
			httpx.WriteInvalid(w, r, field, "unknown "+field)
			return false
		}
		*dst = *v
		changed = append(changed, field)
		return true
	}
	if !setEnum("kind", &p.Kind, req.Kind, kinds) || !setEnum("status", &p.Status, req.Status, statuses) ||
		!setText("preparation", &p.Preparation, req.Preparation) || !setText("notes", &p.Notes, req.Notes) ||
		!setText("managerNotes", &p.ManagerNotes, req.ManagerNotes) {
		return
	}
	if req.HolderID != nil {
		holder, ok := s.parseHolder(w, r, *req.HolderID)
		if !ok {
			return
		}
		if holder != p.HolderID {
			p.HolderID = holder
			changed = append(changed, "holderId")
		}
	}
	if req.ScheduledAt != nil {
		var at *time.Time
		if *req.ScheduledAt != "" {
			t, err := time.Parse(time.RFC3339, *req.ScheduledAt)
			if err != nil {
				httpx.WriteInvalid(w, r, "scheduledAt", "scheduledAt is not a date and time")
				return
			}
			at = &t
		}
		if !sameTime(at, p.ScheduledAt) {
			p.ScheduledAt = at
			changed = append(changed, "scheduledAt")
		}
	}
	if len(changed) > 0 {
		ctx := r.Context()
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if err := dbq.New(tx).UpdateReview(ctx, p); err != nil {
				return err
			}
			details := map[string]any{"personId": rev.PersonID, "fields": changed}
			if req.Status != nil {
				details["status"] = p.Status
			}
			return audit.Record(ctx, tx, r, audit.Entry{
				Actor: u.ID, Action: "review.update", TargetType: "review", TargetID: rev.ID.String(), Details: details,
			})
		})
		if err != nil {
			s.internal(w, r, "update review", err)
			return
		}
	}
	s.writeReview(w, r, rev.ID, level, http.StatusOK)
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func (s *service) handleDelete(w http.ResponseWriter, r *http.Request) {
	u, rev, level, ok := s.load(w, r)
	if !ok {
		return
	}
	if !canManage(level) {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only managers and HR delete reviews")
		return
	}
	ctx := r.Context()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := dbq.New(tx).DeleteReview(ctx, rev.ID); err != nil {
			return err
		}
		return audit.Record(ctx, tx, r, audit.Entry{
			Actor: u.ID, Action: "review.delete", TargetType: "review", TargetID: rev.ID.String(),
			Details: map[string]any{"personId": rev.PersonID, "kind": rev.Kind},
		})
	})
	if err != nil {
		s.internal(w, r, "delete review", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *service) handleListGoals(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.Require(w, r)
	if !ok {
		return
	}
	raw := r.URL.Query().Get("personId")
	if raw == "" {
		v, err := s.viewer(r, p.User)
		if err != nil {
			s.internal(w, r, "find viewer", err)
			return
		}
		if !v.found {
			httpx.WriteJSON(w, http.StatusOK, map[string]any{"goals": []Goal{}})
			return
		}
		raw = v.me.String()
	}
	person, _, ok := s.personAccess(w, r, p.User, raw)
	if !ok {
		return
	}
	rows, err := dbq.New(s.pool).ListGoals(r.Context(), person.ID)
	if err != nil {
		s.internal(w, r, "list goals", err)
		return
	}
	out := make([]Goal, 0, len(rows))
	for _, g := range rows {
		out = append(out, toGoal(g))
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"goals": out})
}

type goalRequest struct {
	PersonID    string  `json:"personId"`
	ReviewID    *string `json:"reviewId"`
	Title       *string `json:"title"`
	Description *string `json:"description"`
	DueDate     *string `json:"dueDate"`
	Status      *string `json:"status"`
	Progress    *string `json:"progress"`
}

func parseDate(s string) (pgtype.Date, error) {
	if s == "" {
		return pgtype.Date{}, nil
	}
	t, err := time.Parse(time.DateOnly, s)
	return pgtype.Date{Time: t, Valid: err == nil}, err
}

func (s *service) handleCreateGoal(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.Require(w, r)
	if !ok {
		return
	}
	var req goalRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	person, _, ok := s.personAccess(w, r, p.User, req.PersonID)
	if !ok {
		return
	}
	ctx := r.Context()
	params := dbq.InsertGoalParams{PersonID: person.ID, CreatedBy: uuid.NullUUID{UUID: p.User.ID, Valid: true}}
	if req.Title == nil || strings.TrimSpace(*req.Title) == "" {
		httpx.WriteInvalid(w, r, "title", "the goal needs a title")
		return
	}
	params.Title = strings.TrimSpace(*req.Title)
	if req.Description != nil {
		if len(*req.Description) > maxText {
			httpx.WriteInvalid(w, r, "description", "the text is too long")
			return
		}
		params.Description = *req.Description
	}
	if req.DueDate != nil {
		var err error
		if params.DueDate, err = parseDate(*req.DueDate); err != nil {
			httpx.WriteInvalid(w, r, "dueDate", "dueDate is not a date (YYYY-MM-DD)")
			return
		}
	}
	if req.ReviewID != nil && *req.ReviewID != "" {
		id, err := uuid.Parse(*req.ReviewID)
		var rev dbq.GetReviewRow
		if err == nil {
			rev, err = dbq.New(s.pool).GetReview(ctx, id)
		}
		if err != nil || rev.PersonID != person.ID {
			httpx.WriteInvalid(w, r, "reviewId", "no such review for this person")
			return
		}
		params.ReviewID = uuid.NullUUID{UUID: id, Valid: true}
	}
	var g dbq.Goal
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if g, err = dbq.New(tx).InsertGoal(ctx, params); err != nil {
			return err
		}
		return audit.Record(ctx, tx, r, audit.Entry{
			Actor: p.User.ID, Action: "goal.create", TargetType: "goal", TargetID: g.ID.String(),
			Details: map[string]any{"personId": person.ID, "reviewId": nullID(g.ReviewID)},
		})
	})
	if err != nil {
		s.internal(w, r, "create goal", err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, toGoal(g))
}

// loadGoal returns the goal in the path if the caller may see its person.
func (s *service) loadGoal(w http.ResponseWriter, r *http.Request) (dbq.User, dbq.Goal, bool) {
	p, ok := auth.Require(w, r)
	if !ok {
		return dbq.User{}, dbq.Goal{}, false
	}
	notFound := func() {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "goal not found")
	}
	id, err := uuid.Parse(r.PathValue("goalId"))
	if err != nil {
		notFound()
		return p.User, dbq.Goal{}, false
	}
	g, err := dbq.New(s.pool).GetGoal(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		notFound()
		return p.User, g, false
	}
	if err != nil {
		s.internal(w, r, "get goal", err)
		return p.User, g, false
	}
	level, err := people.Access(r.Context(), s.pool, p.User, g.PersonID)
	if err != nil {
		s.internal(w, r, "check access", err)
		return p.User, g, false
	}
	if !level.CanSeeHRData() {
		notFound()
		return p.User, g, false
	}
	return p.User, g, true
}

func (s *service) handleUpdateGoal(w http.ResponseWriter, r *http.Request) {
	u, g, ok := s.loadGoal(w, r)
	if !ok {
		return
	}
	var req goalRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if req.PersonID != "" || req.ReviewID != nil {
		httpx.WriteInvalid(w, r, "personId", "a goal cannot move to another person or review")
		return
	}
	p := dbq.UpdateGoalParams{ID: g.ID, Title: g.Title, Description: g.Description, DueDate: g.DueDate, Status: g.Status, Progress: g.Progress}
	var changed []string
	if req.Title != nil && strings.TrimSpace(*req.Title) != p.Title {
		if strings.TrimSpace(*req.Title) == "" {
			httpx.WriteInvalid(w, r, "title", "the goal needs a title")
			return
		}
		p.Title = strings.TrimSpace(*req.Title)
		changed = append(changed, "title")
	}
	for _, f := range []struct {
		name string
		dst  *string
		v    *string
	}{{"description", &p.Description, req.Description}, {"progress", &p.Progress, req.Progress}} {
		if f.v != nil && *f.v != *f.dst {
			if len(*f.v) > maxText {
				httpx.WriteInvalid(w, r, f.name, "the text is too long")
				return
			}
			*f.dst = *f.v
			changed = append(changed, f.name)
		}
	}
	if req.Status != nil && *req.Status != p.Status {
		if !contains(goalStatuses, *req.Status) {
			httpx.WriteInvalid(w, r, "status", "unknown status")
			return
		}
		p.Status = *req.Status
		changed = append(changed, "status")
	}
	if req.DueDate != nil {
		d, err := parseDate(*req.DueDate)
		if err != nil {
			httpx.WriteInvalid(w, r, "dueDate", "dueDate is not a date (YYYY-MM-DD)")
			return
		}
		if d != p.DueDate {
			p.DueDate = d
			changed = append(changed, "dueDate")
		}
	}
	if len(changed) == 0 {
		httpx.WriteJSON(w, http.StatusOK, toGoal(g))
		return
	}
	ctx := r.Context()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if g, err = dbq.New(tx).UpdateGoal(ctx, p); err != nil {
			return err
		}
		details := map[string]any{"personId": g.PersonID, "fields": changed}
		if req.Status != nil {
			details["status"] = g.Status
		}
		return audit.Record(ctx, tx, r, audit.Entry{
			Actor: u.ID, Action: "goal.update", TargetType: "goal", TargetID: g.ID.String(), Details: details,
		})
	})
	if err != nil {
		s.internal(w, r, "update goal", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toGoal(g))
}

func (s *service) handleDeleteGoal(w http.ResponseWriter, r *http.Request) {
	u, g, ok := s.loadGoal(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := dbq.New(tx).DeleteGoal(ctx, g.ID); err != nil {
			return err
		}
		return audit.Record(ctx, tx, r, audit.Entry{
			Actor: u.ID, Action: "goal.delete", TargetType: "goal", TargetID: g.ID.String(),
			Details: map[string]any{"personId": g.PersonID},
		})
	})
	if err != nil {
		s.internal(w, r, "delete goal", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *service) internal(w http.ResponseWriter, r *http.Request, what string, err error) {
	s.log.Error(what, "error", err, "request_id", httpx.RequestID(r.Context()))
	httpx.WriteInternal(w, r)
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
