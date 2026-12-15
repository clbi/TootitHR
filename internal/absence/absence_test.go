package absence

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/platform"
	"github.com/clbi/tootithr/internal/testdb"
)

type mux struct{ *http.ServeMux }

func (m mux) HandleAPI(pattern string, h http.HandlerFunc) { m.HandleFunc(pattern, h) }

type mail struct{ to, subject, body string }

type harness struct {
	t     *testing.T
	pool  *pgxpool.Pool
	mux   mux
	mu    sync.Mutex
	mails []mail
}

func newHarness(t *testing.T) (*harness, *dbq.Queries) {
	pool := testdb.New(t)
	h := &harness{t: t, pool: pool, mux: mux{http.NewServeMux()}}
	m := New(platform.Deps{Pool: pool, Log: slog.New(slog.DiscardHandler), BaseURL: "https://hr.example.com"})
	m.now = func() time.Time { return time.Date(2026, 12, 15, 9, 0, 0, 0, Stockholm) }
	m.send = func(to, subject, body string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.mails = append(h.mails, mail{to, subject, body})
	}
	m.Routes(h.mux)
	return h, dbq.New(pool)
}

// takeMails returns and forgets the mails sent so far.
func (h *harness) takeMails() []mail {
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.mails
	h.mails = nil
	return m
}

func (h *harness) do(u dbq.User, method, path string, body any) (int, map[string]any) {
	h.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{User: u}))
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	var out map[string]any
	if strings.HasPrefix(strings.TrimSpace(rec.Body.String()), "{") {
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
	}
	return rec.Code, out
}

func (h *harness) list(u dbq.User, query string) []map[string]any {
	h.t.Helper()
	code, out := h.do(u, "GET", "/api/v1/absences?"+query, nil)
	if code != http.StatusOK {
		h.t.Fatalf("list %s: %d %v", query, code, out)
	}
	var res []map[string]any
	for _, a := range out["absences"].([]any) {
		res = append(res, a.(map[string]any))
	}
	return res
}

func TestAbsenceFlow(t *testing.T) {
	ctx := context.Background()
	h, q := newHarness(t)
	person := func(email string, manager *dbq.Person) dbq.Person {
		var m uuid.NullUUID
		if manager != nil {
			m = uuid.NullUUID{UUID: manager.ID, Valid: true}
		}
		p, err := q.InsertPerson(ctx, dbq.InsertPersonParams{Email: email, FirstName: strings.Split(email, "@")[0], LastName: "Test", EmploymentType: "permanent", ManagerID: m})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	user := func(email string, hr bool) dbq.User {
		u, err := q.CreateUser(ctx, dbq.CreateUserParams{Email: email, Name: email})
		if err != nil {
			t.Fatal(err)
		}
		u.IsHr = hr
		return u
	}
	ceoP := person("ceo@example.com", nil)
	bossP := person("boss@example.com", &ceoP)
	adaP := person("ada@example.com", &bossP)
	bobP := person("bob@example.com", &bossP)
	ada, bob, boss, ceo, hr := user("ada@example.com", false), user("bob@example.com", false), user("boss@example.com", false), user("ceo@example.com", false), user("hr@example.com", true)

	// Ada requests a week of vacation; her manager is told.
	code, vac := h.do(ada, "POST", "/api/v1/absences", map[string]any{"kind": "vacation", "startDate": "2027-01-11", "endDate": "2027-01-15", "note": "Fjällen"})
	if code != http.StatusCreated || vac["status"] != "pending" || vac["days"] != 5.0 || vac["personId"] != adaP.ID.String() {
		t.Fatalf("create: %d %v", code, vac)
	}
	if m := h.takeMails(); len(m) != 1 || m[0].to != "boss@example.com" || !strings.Contains(m[0].body, "ada Test") || !strings.Contains(m[0].body, "/absence/approvals") {
		t.Errorf("mail to manager: %+v", m)
	}
	vacURL := "/api/v1/absences/" + vac["id"].(string)

	if code, _ := h.do(bob, "GET", vacURL, nil); code != http.StatusNotFound {
		t.Errorf("colleague sees absence: %d", code)
	}
	if code, a := h.do(ceo, "GET", vacURL, nil); code != http.StatusOK || a["canDecide"] != true || a["note"] != "Fjällen" {
		t.Errorf("manager's manager: %d %v", code, a)
	}
	if code, _ := h.do(ada, "POST", "/api/v1/absences", map[string]any{"kind": "leave", "startDate": "2027-01-15", "endDate": "2027-01-20"}); code != http.StatusConflict {
		t.Errorf("overlap: %d", code)
	}
	for _, c := range []struct {
		body map[string]any
		want string
	}{
		{map[string]any{"kind": "nap", "startDate": "2027-02-01", "endDate": "2027-02-01"}, "kind"},
		{map[string]any{"kind": "vacation", "startDate": "2027-02-01"}, "endDate"},
		{map[string]any{"kind": "vacation", "startDate": "2027-02-05", "endDate": "2027-02-01"}, "endDate"},
		{map[string]any{"kind": "vacation", "startDate": "2027-02-06", "endDate": "2027-02-07"}, "endDate"}, // a weekend
		{map[string]any{"kind": "vacation", "startDate": "2027-02-01", "endDate": "2027-02-01", "extent": 0}, "extent"},
	} {
		if code, out := h.do(ada, "POST", "/api/v1/absences", c.body); code != http.StatusBadRequest || out["error"].(map[string]any)["field"] != c.want {
			t.Errorf("invalid %v: %d %v", c.body, code, out)
		}
	}

	// Decisions: not by the person, not by a colleague; by the manager once.
	if code, _ := h.do(ada, "POST", vacURL+"/decision", map[string]any{"approve": true}); code != http.StatusForbidden {
		t.Errorf("self approval: %d", code)
	}
	if code, _ := h.do(bob, "POST", vacURL+"/decision", map[string]any{"approve": true}); code != http.StatusNotFound {
		t.Errorf("colleague approval: %d", code)
	}
	code, vac = h.do(boss, "POST", vacURL+"/decision", map[string]any{"approve": true, "note": "Trevlig resa"})
	if code != http.StatusOK || vac["status"] != "approved" {
		t.Fatalf("approve: %d %v", code, vac)
	}
	if m := h.takeMails(); len(m) != 1 || m[0].to != "ada@example.com" || !strings.Contains(m[0].subject, "godkänd") || !strings.Contains(m[0].body, "Trevlig resa") {
		t.Errorf("mail to person: %+v", m)
	}
	if code, _ := h.do(boss, "POST", vacURL+"/decision", map[string]any{"approve": false}); code != http.StatusConflict {
		t.Errorf("second decision: %d", code)
	}

	// Balance: 5 of 25 days used in 2027.
	code, bal := h.do(ada, "GET", "/api/v1/absence/balance?year=2027", nil)
	if code != http.StatusOK || bal["usedDays"] != 5.0 || bal["remainingDays"] != 20.0 || bal["set"] != false {
		t.Errorf("balance: %d %v", code, bal)
	}
	if code, _ := h.do(ada, "PUT", "/api/v1/absence/balance/"+adaP.ID.String()+"/2027", map[string]any{"entitledDays": 30, "carriedDays": 3}); code != http.StatusForbidden {
		t.Errorf("person sets balance: %d", code)
	}
	code, bal = h.do(hr, "PUT", "/api/v1/absence/balance/"+adaP.ID.String()+"/2027", map[string]any{"entitledDays": 30, "carriedDays": 3})
	if code != http.StatusOK || bal["remainingDays"] != 28.0 || bal["set"] != true {
		t.Errorf("hr sets balance: %d %v", code, bal)
	}
	if code, _ := h.do(bob, "GET", "/api/v1/absence/balance?personId="+adaP.ID.String(), nil); code != http.StatusNotFound {
		t.Errorf("colleague's balance: %d", code)
	}

	// Ada calls in sick from today, open-ended. The note is hers and HR's.
	code, sick := h.do(ada, "POST", "/api/v1/absences", map[string]any{"kind": "sick", "startDate": "2026-12-15", "note": "Feber"})
	if code != http.StatusCreated || sick["status"] != "reported" || sick["endDate"] != nil || sick["days"] != 1.0 {
		t.Fatalf("sick: %d %v", code, sick)
	}
	if m := h.takeMails(); len(m) != 1 || m[0].to != "boss@example.com" || !strings.HasPrefix(m[0].subject, "Sjukfrånvaro") {
		t.Errorf("sick mail: %+v", m)
	}
	team := h.list(boss, "scope=team&from=2026-12-01&to=2027-01-31")
	if len(team) != 2 {
		t.Fatalf("team: %v", team)
	}
	for _, a := range team {
		if a["kind"] == "sick" && (a["note"] != "" || a["canEnd"] != true) {
			t.Errorf("manager's view of sick leave: %v", a)
		}
	}
	if own := h.list(ada, "from=2026-12-01&to=2026-12-31"); len(own) != 1 || own[0]["note"] != "Feber" {
		t.Errorf("own: %v", own)
	}
	if got := h.list(bob, "scope=team&from=2026-12-01&to=2027-01-31"); len(got) != 0 {
		t.Errorf("colleague's team view: %v", got)
	}
	if code, _ := h.do(ada, "GET", "/api/v1/absences?scope=all", nil); code != http.StatusForbidden {
		t.Errorf("scope all: %d", code)
	}
	if all := h.list(hr, "scope=all&from=2026-12-01&to=2027-01-31"); len(all) != 2 {
		t.Errorf("hr all: %v", all)
	}
	sickURL := "/api/v1/absences/" + sick["id"].(string)
	if code, out := h.do(ada, "POST", sickURL+"/end", map[string]any{"endDate": "2026-12-16"}); code != http.StatusOK || out["endDate"] != "2026-12-16" || out["days"] != 2.0 {
		t.Errorf("end: %d %v", code, out)
	}
	if code, _ := h.do(ada, "POST", sickURL+"/end", map[string]any{"endDate": "2026-12-17"}); code != http.StatusConflict {
		t.Errorf("end twice: %d", code)
	}

	// The manager reports VAB for a report, but cannot request vacation for them.
	if code, _ := h.do(boss, "POST", "/api/v1/absences", map[string]any{"personId": bobP.ID, "kind": "vacation", "startDate": "2027-02-01", "endDate": "2027-02-02"}); code != http.StatusForbidden {
		t.Errorf("manager requests vacation: %d", code)
	}
	if code, out := h.do(boss, "POST", "/api/v1/absences", map[string]any{"personId": bobP.ID, "kind": "vab", "startDate": "2026-12-17", "endDate": "2026-12-17", "extent": 50}); code != http.StatusCreated || out["days"] != 0.5 {
		t.Errorf("manager reports vab: %d %v", code, out)
	}
	if m := h.takeMails(); len(m) != 0 {
		t.Errorf("manager mailed about their own report: %+v", m)
	}
	if code, _ := h.do(ada, "POST", "/api/v1/absences", map[string]any{"personId": bobP.ID, "kind": "sick", "startDate": "2026-12-18"}); code != http.StatusNotFound {
		t.Errorf("colleague reports sick: %d", code)
	}
	// HR registers vacation for Bob: approved at once.
	if code, out := h.do(hr, "POST", "/api/v1/absences", map[string]any{"personId": bobP.ID, "kind": "vacation", "startDate": "2027-03-01", "endDate": "2027-03-05"}); code != http.StatusCreated || out["status"] != "approved" {
		t.Errorf("hr registers: %d %v", code, out)
	}

	// Approvals: Bob's request waits for Boss and the CEO above.
	if code, _ := h.do(bob, "POST", "/api/v1/absences", map[string]any{"kind": "parental", "startDate": "2027-04-01", "endDate": "2027-06-30", "extent": 20}); code != http.StatusCreated {
		t.Fatalf("parental: %d", code)
	}
	for _, c := range []struct {
		u    dbq.User
		want int
	}{{boss, 1}, {ceo, 1}, {ada, 0}, {bob, 0}, {hr, 1}} {
		code, out := h.do(c.u, "GET", "/api/v1/absence/approvals", nil)
		if code != http.StatusOK || len(out["absences"].([]any)) != c.want {
			t.Errorf("approvals for %s: %d %v", c.u.Email, code, out)
		}
	}

	// Ada cancels her approved vacation before it starts.
	if code, out := h.do(ada, "POST", vacURL+"/cancel", nil); code != http.StatusOK || out["status"] != "cancelled" {
		t.Errorf("cancel: %d %v", code, out)
	}
	if code, _ := h.do(ada, "POST", vacURL+"/cancel", nil); code != http.StatusConflict {
		t.Errorf("cancel twice: %d", code)
	}
	if code, bal := h.do(ada, "GET", "/api/v1/absence/balance?year=2027", nil); code != http.StatusOK || bal["usedDays"] != 0.0 {
		t.Errorf("balance after cancel: %v", bal)
	}

	// Everything was audited.
	var n int
	if err := h.pool.QueryRow(ctx, "SELECT count(*) FROM audit_log WHERE action LIKE 'absence.%' OR action = 'vacation_balance.update'").Scan(&n); err != nil || n != 9 {
		t.Errorf("audit entries: %d %v", n, err)
	}
}
