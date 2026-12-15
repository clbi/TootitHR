package onboarding

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/testdb"
)

type mux struct{ *http.ServeMux }

func (m mux) HandleAPI(pattern string, h http.HandlerFunc) { m.HandleFunc(pattern, h) }

type fakeMailer struct {
	mu   sync.Mutex
	sent []mail
}

type mail struct{ to, subject, body string }

func (f *fakeMailer) Send(_ context.Context, to, subject, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, mail{to, subject, body})
	return nil
}

type env struct {
	t      *testing.T
	pool   *pgxpool.Pool
	q      *dbq.Queries
	svc    *Service
	mux    mux
	mailer *fakeMailer
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := testdb.New(t)
	m := &fakeMailer{}
	s := &Service{pool: pool, log: slog.New(slog.DiscardHandler), mailer: m, baseURL: "https://hr.example.com", now: time.Now}
	e := &env{t: t, pool: pool, q: dbq.New(pool), svc: s, mux: mux{http.NewServeMux()}, mailer: m}
	s.Routes(e.mux)
	return e
}

func date(s string) pgtype.Date {
	d, ok := parseDate(s)
	if !ok {
		panic(s)
	}
	return d
}

func (e *env) person(email string, manager *dbq.Person, start, end string) dbq.Person {
	e.t.Helper()
	p := dbq.InsertPersonParams{Email: email, FirstName: strings.Split(email, "@")[0], LastName: "Test", EmploymentType: "permanent"}
	if manager != nil {
		p.ManagerID = uuid.NullUUID{UUID: manager.ID, Valid: true}
	}
	if start != "" {
		p.StartDate = date(start)
	}
	if end != "" {
		p.EndDate = date(end)
	}
	out, err := e.q.InsertPerson(context.Background(), p)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *env) user(email string, hr bool) dbq.User {
	e.t.Helper()
	u, err := e.q.CreateUser(context.Background(), dbq.CreateUserParams{Email: email, Name: email})
	if err != nil {
		e.t.Fatal(err)
	}
	if hr {
		if _, err := e.pool.Exec(context.Background(), "UPDATE users SET is_hr = true WHERE id = $1", u.ID); err != nil {
			e.t.Fatal(err)
		}
		u.IsHr = true
	}
	return u
}

// do sends a request as u and decodes the response into out (when not nil).
func (e *env) do(u dbq.User, method, path string, body any, out any) int {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, r)
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{User: u}))
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	if out != nil && rec.Code < 300 {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			e.t.Fatalf("%s %s: %v: %s", method, path, err, rec.Body)
		}
	}
	return rec.Code
}

func (e *env) template(kind string) templateJSON {
	e.t.Helper()
	for _, t := range e.mustTemplates() {
		if t.Kind == kind {
			return t
		}
	}
	e.t.Fatalf("no %s template", kind)
	return templateJSON{}
}

func (e *env) mustTemplates() []templateJSON {
	rows, err := e.q.ListOnboardingTemplates(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	var out []templateJSON
	for _, r := range rows {
		out = append(out, templateJSON{ID: r.ID, Kind: r.Kind, Name: r.Name, TaskCount: int(r.TaskCount)})
	}
	return out
}

func TestSeededTemplates(t *testing.T) {
	e := newEnv(t)
	if on := e.template(KindOnboarding); on.TaskCount < 5 {
		t.Errorf("onboarding template has %d tasks", on.TaskCount)
	}
	if off := e.template(KindOffboarding); off.TaskCount < 5 {
		t.Errorf("offboarding template has %d tasks", off.TaskCount)
	}
}

func TestTemplatesAreHROnly(t *testing.T) {
	e := newEnv(t)
	hr := e.user("hr@example.com", true)
	ada := e.user("ada@example.com", false)
	boss := e.person("boss@example.com", nil, "", "")

	body := map[string]any{"kind": "onboarding", "name": "Konsult", "description": "", "tasks": []map[string]any{
		{"title": "Avtal", "description": "", "assigneeRole": "hr", "assigneePersonId": nil, "offsetDays": -10},
		{"title": "Dator", "description": "", "assigneeRole": "other", "assigneePersonId": boss.ID, "offsetDays": -5},
	}}
	if code := e.do(ada, "POST", "/api/v1/onboarding/templates", body, nil); code != http.StatusForbidden {
		t.Fatalf("employee created a template: %d", code)
	}
	var created templateJSON
	if code := e.do(hr, "POST", "/api/v1/onboarding/templates", body, &created); code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}
	if len(created.Tasks) != 2 || created.Tasks[1].AssigneeName != "boss Test" || created.Tasks[0].OffsetDays != -10 {
		t.Errorf("created %+v", created)
	}
	// Everyone signed in may read templates, to start checklists.
	var got templateJSON
	if code := e.do(ada, "GET", "/api/v1/onboarding/templates/"+created.ID.String(), nil, &got); code != http.StatusOK || got.Name != "Konsult" {
		t.Errorf("get: %d %+v", code, got)
	}
	bad := map[string]any{"kind": "onboarding", "name": "X", "description": "", "tasks": []map[string]any{
		{"title": "Dator", "description": "", "assigneeRole": "other", "assigneePersonId": nil, "offsetDays": 0},
	}}
	if code := e.do(hr, "PUT", "/api/v1/onboarding/templates/"+created.ID.String(), bad, nil); code != http.StatusBadRequest {
		t.Errorf("other without person: %d", code)
	}
	body["name"] = "Ny konsult"
	body["tasks"] = []map[string]any{{"title": "Avtal", "description": "", "assigneeRole": "hr", "offsetDays": 0}}
	if code := e.do(hr, "PUT", "/api/v1/onboarding/templates/"+created.ID.String(), body, &got); code != http.StatusOK || got.Name != "Ny konsult" || len(got.Tasks) != 1 {
		t.Errorf("update: %d %+v", code, got)
	}
	if code := e.do(hr, "DELETE", "/api/v1/onboarding/templates/"+created.ID.String(), nil, nil); code != http.StatusNoContent {
		t.Errorf("delete: %d", code)
	}
	if code := e.do(hr, "GET", "/api/v1/onboarding/templates/"+created.ID.String(), nil, nil); code != http.StatusNotFound {
		t.Errorf("after delete: %d", code)
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), "SELECT count(*) FROM audit_log WHERE action LIKE 'onboarding.template.%'").Scan(&n)
	if n != 3 {
		t.Errorf("audit entries: %d", n)
	}
}

func TestChecklistFlow(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	hr := e.user("hr@example.com", true)
	ceo := e.person("ceo@example.com", nil, "", "")
	boss := e.person("boss@example.com", &ceo, "", "")
	ada := e.person("ada@example.com", &boss, "2027-02-01", "")
	bob := e.person("bob@example.com", &boss, "", "")
	adaU, bossU, ceoU, bobU := e.user("ada@example.com", false), e.user("boss@example.com", false), e.user("ceo@example.com", false), e.user("bob@example.com", false)
	tmpl := e.template(KindOnboarding)

	// A colleague cannot start a checklist for Ada; her manager can.
	req := map[string]any{"personId": ada.ID, "templateId": tmpl.ID}
	if code := e.do(bobU, "POST", "/api/v1/onboarding/checklists", req, nil); code != http.StatusBadRequest {
		t.Fatalf("colleague started a checklist: %d", code)
	}
	var c checklistJSON
	if code := e.do(bossU, "POST", "/api/v1/onboarding/checklists", req, &c); code != http.StatusCreated {
		t.Fatalf("manager could not start a checklist: %d", code)
	}
	if c.AnchorDate != "2027-02-01" || c.TaskCount != tmpl.TaskCount || c.CanManage == nil || !*c.CanManage {
		t.Fatalf("checklist %+v", c)
	}
	var first, personTask, managerTask, hrTask *taskJSON
	for i := range c.Tasks {
		task := &c.Tasks[i]
		if first == nil {
			first = task
		}
		switch task.AssigneeRole {
		case RolePerson:
			personTask = task
		case RoleManager:
			managerTask = task
		case RoleHR:
			hrTask = task
		}
	}
	if first.DueDate != "2027-01-11" { // 21 days before the start date
		t.Errorf("first due %s", first.DueDate)
	}
	if personTask.Assignee == nil || personTask.Assignee.ID != ada.ID || managerTask.Assignee == nil || managerTask.Assignee.ID != boss.ID || hrTask.Assignee != nil {
		t.Errorf("assignees: person %+v manager %+v hr %+v", personTask.Assignee, managerTask.Assignee, hrTask.Assignee)
	}

	// Who sees the checklist.
	for _, c2 := range []struct {
		name string
		u    dbq.User
		want int
	}{{"ada", adaU, 200}, {"boss", bossU, 200}, {"ceo", ceoU, 200}, {"hr", hr, 200}, {"bob", bobU, 404}} {
		if code := e.do(c2.u, "GET", "/api/v1/onboarding/checklists/"+c.ID.String(), nil, nil); code != c2.want {
			t.Errorf("%s sees checklist: %d, want %d", c2.name, code, c2.want)
		}
		var list []checklistJSON
		e.do(c2.u, "GET", "/api/v1/onboarding/checklists", nil, &list)
		if (len(list) == 1) != (c2.want == 200) {
			t.Errorf("%s lists %d checklists", c2.name, len(list))
		}
	}

	// Ada ticks her own task but not her manager's, and cannot change tasks.
	var after checklistJSON
	if code := e.do(adaU, "PATCH", "/api/v1/onboarding/tasks/"+personTask.ID.String(), map[string]any{"done": true}, &after); code != http.StatusOK || after.DoneCount != 1 {
		t.Errorf("ada ticks own task: %d %d", code, after.DoneCount)
	}
	if code := e.do(adaU, "PATCH", "/api/v1/onboarding/tasks/"+managerTask.ID.String(), map[string]any{"done": true}, nil); code != http.StatusForbidden {
		t.Errorf("ada ticks manager task: %d", code)
	}
	if code := e.do(adaU, "PATCH", "/api/v1/onboarding/tasks/"+personTask.ID.String(), map[string]any{"dueDate": "2027-03-01"}, nil); code != http.StatusForbidden {
		t.Errorf("ada moves a due date: %d", code)
	}
	if code := e.do(bobU, "PATCH", "/api/v1/onboarding/tasks/"+personTask.ID.String(), map[string]any{"done": false}, nil); code != http.StatusNotFound {
		t.Errorf("bob ticks: %d", code)
	}

	// The manager hands a task to Bob, who then sees the checklist and the task.
	if code := e.do(bossU, "PATCH", "/api/v1/onboarding/tasks/"+managerTask.ID.String(), map[string]any{"assigneeRole": "other", "assigneePersonId": bob.ID, "dueDate": "2027-01-20"}, &after); code != http.StatusOK {
		t.Fatalf("reassign: %d", code)
	}
	var mine []myTaskJSON
	e.do(bobU, "GET", "/api/v1/onboarding/my-tasks", nil, &mine)
	if len(mine) != 1 || mine[0].ID != managerTask.ID || mine[0].DueDate != "2027-01-20" || mine[0].Person.ID != ada.ID {
		t.Errorf("bob's tasks %+v", mine)
	}
	if code := e.do(bobU, "PATCH", "/api/v1/onboarding/tasks/"+managerTask.ID.String(), map[string]any{"done": true}, nil); code != http.StatusOK {
		t.Errorf("bob ticks his task: %d", code)
	}

	// HR sees unassigned tasks as theirs.
	e.do(hr, "GET", "/api/v1/onboarding/my-tasks", nil, &mine)
	if len(mine) == 0 || mine[0].AssigneeRole != RoleHR {
		t.Errorf("hr tasks %+v", mine)
	}

	// Adding and removing tasks.
	if code := e.do(bossU, "POST", "/api/v1/onboarding/checklists/"+c.ID.String()+"/tasks", map[string]any{"title": "Lunch med teamet", "dueDate": "2027-02-01", "assigneeRole": "manager"}, &after); code != http.StatusCreated || after.TaskCount != c.TaskCount+1 {
		t.Errorf("add task: %d %d", code, after.TaskCount)
	}
	if code := e.do(bossU, "POST", "/api/v1/onboarding/checklists/"+c.ID.String()+"/tasks", map[string]any{"title": "Utan datum"}, nil); code != http.StatusBadRequest {
		t.Errorf("task without due date: %d", code)
	}
	if code := e.do(adaU, "DELETE", "/api/v1/onboarding/tasks/"+hrTask.ID.String(), nil, nil); code != http.StatusForbidden {
		t.Errorf("ada removes a task: %d", code)
	}
	if code := e.do(hr, "DELETE", "/api/v1/onboarding/tasks/"+hrTask.ID.String(), nil, nil); code != http.StatusNoContent {
		t.Errorf("hr removes a task: %d", code)
	}

	// Offboarding needs an end date or an explicit anchor date.
	off := e.template(KindOffboarding)
	if code := e.do(hr, "POST", "/api/v1/onboarding/checklists", map[string]any{"personId": bob.ID, "templateId": off.ID}, nil); code != http.StatusBadRequest {
		t.Errorf("offboarding without end date: %d", code)
	}
	if code := e.do(hr, "POST", "/api/v1/onboarding/checklists", map[string]any{"personId": bob.ID, "templateId": off.ID, "anchorDate": "2027-06-30"}, &after); code != http.StatusCreated || after.AnchorDate != "2027-06-30" {
		t.Errorf("offboarding with anchor: %d %+v", code, after.AnchorDate)
	}

	// Removing a checklist.
	if code := e.do(adaU, "DELETE", "/api/v1/onboarding/checklists/"+c.ID.String(), nil, nil); code != http.StatusForbidden {
		t.Errorf("ada removes her checklist: %d", code)
	}
	if code := e.do(bossU, "DELETE", "/api/v1/onboarding/checklists/"+c.ID.String(), nil, nil); code != http.StatusNoContent {
		t.Errorf("manager removes checklist: %d", code)
	}
	var n int
	_ = e.pool.QueryRow(ctx, "SELECT count(*) FROM audit_log WHERE action LIKE 'onboarding.%'").Scan(&n)
	if n < 8 {
		t.Errorf("audit entries: %d", n)
	}
}

func TestReminders(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.user("hr@example.com", true)
	boss := e.person("boss@example.com", nil, "", "")
	ada := e.person("ada@example.com", &boss, "", "")
	c, err := e.q.InsertChecklist(ctx, dbq.InsertChecklistParams{PersonID: ada.ID, Kind: KindOnboarding, Name: "Ny medarbetare", AnchorDate: date("2027-02-01")})
	if err != nil {
		t.Fatal(err)
	}
	task := func(title, role string, assignee *dbq.Person, due string) {
		var a uuid.NullUUID
		if assignee != nil {
			a = uuid.NullUUID{UUID: assignee.ID, Valid: true}
		}
		if _, err := e.q.InsertChecklistTask(ctx, dbq.InsertChecklistTaskParams{ChecklistID: c.ID, Position: 1, Title: title, AssigneeRole: role, AssigneePersonID: a, DueDate: date(due)}); err != nil {
			t.Fatal(err)
		}
	}
	task("Beställ dator", RoleManager, &boss, "2027-01-20")         // late
	task("Planera första veckan", RoleManager, &boss, "2027-01-28") // due in 2 days
	task("Skapa konton", RoleHR, nil, "2027-01-27")                 // tomorrow
	task("Uppföljning", RoleManager, &boss, "2027-03-01")           // later

	// Before 07:00 Swedish time nothing is sent.
	e.svc.now = func() time.Time { return time.Date(2027, 1, 26, 5, 0, 0, 0, stockholm) }
	if n, err := e.svc.Remind(ctx); err != nil || n != 0 {
		t.Fatalf("early: %d %v", n, err)
	}
	e.svc.now = func() time.Time { return time.Date(2027, 1, 26, 8, 0, 0, 0, stockholm) }
	if n, err := e.svc.Remind(ctx); err != nil || n != 2 {
		t.Fatalf("remind: %d %v", n, err)
	}
	byTo := map[string]mail{}
	for _, m := range e.mailer.sent {
		byTo[m.to] = m
	}
	bm := byTo["boss@example.com"]
	if !strings.Contains(bm.subject, "2 uppgifter") || !strings.Contains(bm.subject, "1 försenade") ||
		!strings.Contains(bm.body, "Beställ dator") || !strings.Contains(bm.body, "Planera första veckan") || strings.Contains(bm.body, "Uppföljning") ||
		!strings.Contains(bm.body, "https://hr.example.com/onboarding/checklists/"+c.ID.String()) {
		t.Errorf("boss mail: %+v", bm)
	}
	if hm := byTo["hr@example.com"]; !strings.Contains(hm.subject, "Skapa konton") || !strings.Contains(hm.body, "ada Test") {
		t.Errorf("hr mail: %+v", hm)
	}
	// Once a day.
	if n, _ := e.svc.Remind(ctx); n != 0 {
		t.Errorf("second run sent %d", n)
	}
	e.svc.now = func() time.Time { return time.Date(2027, 1, 27, 9, 0, 0, 0, stockholm) }
	if n, _ := e.svc.Remind(ctx); n != 2 {
		t.Errorf("next day sent %d", n)
	}
}

func TestPeopleToChoose(t *testing.T) {
	e := newEnv(t)
	boss := e.person("boss@example.com", nil, "", "")
	e.person("ada@example.com", &boss, "2027-02-01", "")
	e.person("it@example.com", nil, "2020-01-01", "")
	bossU := e.user("boss@example.com", false)
	var list []onboardingPersonJSON
	e.do(bossU, "GET", "/api/v1/onboarding/people", nil, &list)
	if len(list) != 1 || list[0].StartDate == nil || *list[0].StartDate != "2027-02-01" {
		t.Errorf("reports: %+v", list)
	}
	e.do(bossU, "GET", "/api/v1/onboarding/people?scope=everyone&q=it", nil, &list)
	if len(list) != 1 || list[0].Email != "it@example.com" || list[0].StartDate != nil {
		t.Errorf("everyone: %+v", list)
	}
}
