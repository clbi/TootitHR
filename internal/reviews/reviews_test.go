package reviews_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/platform"
	"github.com/clbi/tootithr/internal/reviews"
	"github.com/clbi/tootithr/internal/testdb"
)

type mux struct{ *http.ServeMux }

func (m mux) HandleAPI(pattern string, h http.HandlerFunc) { m.HandleFunc(pattern, h) }

type world struct {
	t     *testing.T
	h     http.Handler
	q     *dbq.Queries
	users map[string]dbq.User
	ppl   map[string]dbq.Person
}

func setup(t *testing.T) *world {
	t.Helper()
	ctx := context.Background()
	pool := testdb.New(t)
	m := mux{http.NewServeMux()}
	reviews.Register(m, platform.Deps{Pool: pool, Log: slog.New(slog.DiscardHandler)})
	w := &world{t: t, h: m, q: dbq.New(pool), users: map[string]dbq.User{}, ppl: map[string]dbq.Person{}}
	// ceo > boss > ada, bob; hr is HR staff and not in the register.
	for _, c := range []struct{ name, manager string }{{"ceo", ""}, {"boss", "ceo"}, {"ada", "boss"}, {"bob", "boss"}} {
		var mgr uuid.NullUUID
		if c.manager != "" {
			mgr = uuid.NullUUID{UUID: w.ppl[c.manager].ID, Valid: true}
		}
		p, err := w.q.InsertPerson(ctx, dbq.InsertPersonParams{Email: c.name + "@example.com", FirstName: c.name, EmploymentType: "permanent", ManagerID: mgr})
		if err != nil {
			t.Fatal(err)
		}
		w.ppl[c.name] = p
	}
	for _, name := range []string{"ceo", "boss", "ada", "bob", "hr"} {
		u, err := w.q.CreateUser(ctx, dbq.CreateUserParams{Email: name + "@example.com", Name: name})
		if err != nil {
			t.Fatal(err)
		}
		u.IsHr = name == "hr"
		w.users[name] = u
	}
	return w
}

func (w *world) do(who, method, path, body string) *httptest.ResponseRecorder {
	w.t.Helper()
	r := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{User: w.users[who]}))
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, r)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder, want int) T {
	t.Helper()
	var v T
	if rec.Code != want {
		t.Fatalf("status %d, want %d: %s", rec.Code, want, rec.Body)
	}
	_ = json.NewDecoder(rec.Body).Decode(&v)
	return v
}

func TestReviews(t *testing.T) {
	w := setup(t)
	ada := w.ppl["ada"].ID.String()

	// Planning: managers and HR, not the person or a colleague.
	if rec := w.do("ada", "POST", "/reviews", `{"personId":"`+ada+`"}`); rec.Code != http.StatusForbidden {
		t.Errorf("ada plans her own: %d", rec.Code)
	}
	if rec := w.do("bob", "POST", "/reviews", `{"personId":"`+ada+`"}`); rec.Code != http.StatusNotFound {
		t.Errorf("colleague plans: %d", rec.Code)
	}
	rev := decode[reviews.Review](t, w.do("boss", "POST", "/reviews", `{"personId":"`+ada+`","scheduledAt":"2027-01-20T09:00:00Z"}`), http.StatusCreated)
	if rev.Kind != "development" || rev.Status != "planned" || rev.HolderName != "boss" || !rev.CanManage || rev.ManagerNotes == nil {
		t.Errorf("planned: %+v", rev)
	}
	salary := decode[reviews.Review](t, w.do("hr", "POST", "/reviews", `{"personId":"`+ada+`","kind":"salary"}`), http.StatusCreated)
	if salary.HolderName != "boss" {
		t.Errorf("HR's review is held by the person's manager: %+v", salary)
	}
	path := "/reviews/" + rev.ID.String()

	// Texts: each writes their own part.
	decode[reviews.Review](t, w.do("ada", "PATCH", path, `{"preparation":"Vill leda mer"}`), http.StatusOK)
	if rec := w.do("ada", "PATCH", path, `{"notes":"x"}`); rec.Code != http.StatusForbidden {
		t.Errorf("ada writes notes: %d", rec.Code)
	}
	if rec := w.do("boss", "PATCH", path, `{"preparation":"x"}`); rec.Code != http.StatusForbidden {
		t.Errorf("boss writes the preparation: %d", rec.Code)
	}
	if rec := w.do("boss", "PATCH", path, `{"holderId":""}`); rec.Code != http.StatusForbidden {
		t.Errorf("boss changes the holder: %d", rec.Code)
	}
	got := decode[reviews.Review](t, w.do("boss", "PATCH", path, `{"notes":"Bra år","managerNotes":"Löneläge lågt","status":"held"}`), http.StatusOK)
	if got.Status != "held" || got.Notes != "Bra år" || got.Preparation != "Vill leda mer" {
		t.Errorf("after notes: %+v", got)
	}

	// The person never sees the managers' notes.
	mine := decode[reviews.Review](t, w.do("ada", "GET", path, ""), http.StatusOK)
	if mine.ManagerNotes != nil || mine.CanManage || !mine.CanPrepare || mine.Notes != "Bra år" {
		t.Errorf("ada's view: %+v", mine)
	}
	if rec := w.do("ada", "GET", path, ""); strings.Contains(rec.Body.String(), "Löneläge") {
		t.Error("manager notes leak to the person")
	}
	top := decode[reviews.Review](t, w.do("ceo", "GET", path, ""), http.StatusOK)
	if top.ManagerNotes == nil || *top.ManagerNotes != "Löneläge lågt" {
		t.Errorf("manager's manager: %+v", top)
	}
	if rec := w.do("bob", "GET", path, ""); rec.Code != http.StatusNotFound {
		t.Errorf("colleague reads: %d", rec.Code)
	}

	// Lists.
	count := func(who, query string) int {
		t.Helper()
		out := decode[struct{ Reviews []reviews.Summary }](t, w.do(who, "GET", "/reviews"+query, ""), http.StatusOK)
		return len(out.Reviews)
	}
	if count("hr", "") != 2 || count("ada", "") != 2 || count("bob", "") != 0 || count("ceo", "") != 2 || count("boss", "?status=held") != 1 {
		t.Error("review lists")
	}
	if rec := w.do("bob", "GET", "/reviews?personId="+ada, ""); rec.Code != http.StatusNotFound {
		t.Errorf("colleague filters: %d", rec.Code)
	}
	people := decode[struct{ People []reviews.PersonRef }](t, w.do("boss", "GET", "/reviews/people", ""), http.StatusOK)
	if len(people.People) != 2 {
		t.Errorf("boss plans for %+v", people.People)
	}

	// Goals: the person, managers and HR keep them up to date.
	goal := decode[reviews.Goal](t, w.do("boss", "POST", "/goals", `{"personId":"`+ada+`","reviewId":"`+rev.ID.String()+`","title":"Leda ett projekt","dueDate":"2027-06-30"}`), http.StatusCreated)
	if goal.DueDate == nil || *goal.DueDate != "2027-06-30" || goal.Status != "open" {
		t.Errorf("goal: %+v", goal)
	}
	decode[reviews.Goal](t, w.do("ada", "POST", "/goals", `{"personId":"`+ada+`","title":"Gå en kurs"}`), http.StatusCreated)
	if rec := w.do("ada", "POST", "/goals", `{"personId":"`+ada+`","reviewId":"`+uuid.NewString()+`","title":"x"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown review: %d", rec.Code)
	}
	if rec := w.do("bob", "POST", "/goals", `{"personId":"`+ada+`","title":"x"}`); rec.Code != http.StatusNotFound {
		t.Errorf("colleague adds a goal: %d", rec.Code)
	}
	done := decode[reviews.Goal](t, w.do("ada", "PATCH", "/goals/"+goal.ID.String(), `{"status":"done","progress":"Klart i maj"}`), http.StatusOK)
	if done.Status != "done" || done.Progress != "Klart i maj" {
		t.Errorf("done: %+v", done)
	}
	if rec := w.do("bob", "PATCH", "/goals/"+goal.ID.String(), `{"status":"open"}`); rec.Code != http.StatusNotFound {
		t.Errorf("colleague changes a goal: %d", rec.Code)
	}
	goals := decode[struct{ Goals []reviews.Goal }](t, w.do("ada", "GET", "/goals", ""), http.StatusOK)
	if len(goals.Goals) != 2 || goals.Goals[0].Title != "Gå en kurs" {
		t.Errorf("ada's goals, open first: %+v", goals.Goals)
	}
	// The review shows its own goals (also done ones) and other open goals.
	withGoals := decode[reviews.Review](t, w.do("ada", "GET", path, ""), http.StatusOK)
	if len(withGoals.Goals) != 2 {
		t.Errorf("review goals: %+v", withGoals.Goals)
	}
	salaryView := decode[reviews.Review](t, w.do("ada", "GET", "/reviews/"+salary.ID.String(), ""), http.StatusOK)
	if len(salaryView.Goals) != 1 {
		t.Errorf("other review shows open goals only: %+v", salaryView.Goals)
	}

	// Deleting a review keeps its goals.
	if rec := w.do("ada", "DELETE", path, ""); rec.Code != http.StatusForbidden {
		t.Errorf("ada deletes: %d", rec.Code)
	}
	if rec := w.do("boss", "DELETE", path, ""); rec.Code != http.StatusNoContent {
		t.Errorf("boss deletes: %d", rec.Code)
	}
	if g, err := w.q.GetGoal(context.Background(), goal.ID); err != nil || g.ReviewID.Valid {
		t.Errorf("goal after delete: %+v %v", g, err)
	}
	if rec := w.do("ada", "DELETE", "/goals/"+goal.ID.String(), ""); rec.Code != http.StatusNoContent {
		t.Errorf("ada deletes a goal: %d", rec.Code)
	}

	// The audit log names changed fields, never the texts.
	rows, err := w.q.ListAudit(context.Background(), dbq.ListAuditParams{MaxRows: 100})
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]int{}
	for _, a := range rows {
		actions[a.Action]++
		if strings.Contains(string(a.Details), "Löneläge") || strings.Contains(string(a.Details), "leda mer") {
			t.Errorf("text in audit: %s", a.Details)
		}
	}
	if actions["review.create"] != 2 || actions["review.update"] != 2 || actions["review.delete"] != 1 ||
		actions["goal.create"] != 2 || actions["goal.update"] != 1 || actions["goal.delete"] != 1 {
		t.Errorf("audit: %v", actions)
	}
}
