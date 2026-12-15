package people_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/people"
	"github.com/clbi/tootithr/internal/platform"
	"github.com/clbi/tootithr/internal/testdb"
)

type mux struct{ *http.ServeMux }

func (m mux) HandleAPI(pattern string, h http.HandlerFunc) { m.HandleFunc(pattern, h) }

// api is the people module behind a fake sign-in.
type api struct {
	t    *testing.T
	pool *pgxpool.Pool
	h    http.Handler
}

func newAPI(t *testing.T) (*api, *dbq.Queries) {
	pool := testdb.New(t)
	m := mux{http.NewServeMux()}
	people.Register(m, platform.Deps{Pool: pool, Log: slog.New(slog.DiscardHandler)})
	return &api{t: t, pool: pool, h: m}, dbq.New(pool)
}

// do sends a request as u and decodes the response into out.
func (a *api) do(u dbq.User, method, path string, body any, out any) int {
	a.t.Helper()
	var b bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&b).Encode(body)
	}
	r := httptest.NewRequest(method, path, &b)
	r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{User: u}))
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if out != nil && w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			a.t.Fatalf("%s %s: %v: %s", method, path, err, w.Body)
		}
	}
	return w.Code
}

func user(t *testing.T, q *dbq.Queries, email string, hr bool) dbq.User {
	t.Helper()
	u, err := q.CreateUserWithRole(context.Background(), dbq.CreateUserWithRoleParams{Email: email, Name: email, IsHr: hr})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestPersonRegister(t *testing.T) {
	a, q := newAPI(t)
	hr := user(t, q, "hr@example.com", true)
	ada := user(t, q, "ada@example.com", false)
	boss := user(t, q, "boss@example.com", false)
	bob := user(t, q, "bob@example.com", false)

	var unit people.OrgUnitView
	if c := a.do(hr, "POST", "/api/v1/org-units", map[string]string{"name": "Utveckling"}, &unit); c != 201 {
		t.Fatalf("create unit: %d", c)
	}
	if c := a.do(ada, "POST", "/api/v1/org-units", map[string]string{"name": "Nej"}, nil); c != 403 {
		t.Errorf("non-HR creates unit: %d", c)
	}

	create := func(body map[string]string) people.PersonView {
		t.Helper()
		var p people.PersonView
		if c := a.do(hr, "POST", "/api/v1/people", body, &p); c != 201 {
			t.Fatalf("create %v: %d", body, c)
		}
		return p
	}
	bossP := create(map[string]string{"email": "boss@example.com", "firstName": "Berit", "lastName": "Chef", "orgUnitId": unit.ID.String()})
	adaP := create(map[string]string{
		"email": "ada@example.com", "firstName": "Ada", "lastName": "Lovelace", "title": "Utvecklare",
		"managerId": bossP.ID.String(), "orgUnitId": unit.ID.String(), "startDate": "2020-01-01",
		"personalNumber": "8112189876", "bankAccount": "1234-5678", "emergencyContact": "Lord Byron 070-1",
	})
	create(map[string]string{"email": "bob@example.com", "firstName": "Bob"})
	create(map[string]string{"email": "gone@example.com", "firstName": "Gone", "startDate": "2010-01-01", "endDate": "2011-01-01"})

	if adaP.Private == nil || adaP.Private.PersonalNumber != "19811218-9876" || *adaP.Private.BirthDate != "1981-12-18" {
		t.Errorf("personal number: %+v", adaP.Private)
	}
	if adaP.ManagerName != "Berit Chef" || adaP.OrgUnitName != "Utveckling" || adaP.Status != "current" {
		t.Errorf("created: %+v", adaP)
	}

	// Duplicates and bad values.
	if c := a.do(hr, "POST", "/api/v1/people", map[string]string{"email": "ADA@example.com"}, nil); c != 409 {
		t.Errorf("duplicate email: %d", c)
	}
	var e struct{ Error struct{ Field string } }
	if c := a.do(hr, "POST", "/api/v1/people", map[string]string{"email": "x@example.com", "personalNumber": "8112189875"}, &e); c != 400 || e.Error.Field != "personalNumber" {
		t.Errorf("bad check digit: %d %+v", c, e)
	}
	if c := a.do(hr, "PATCH", "/api/v1/people/"+bossP.ID.String(), map[string]string{"managerId": adaP.ID.String()}, &e); c != 400 || e.Error.Field != "managerId" {
		t.Errorf("manager loop: %d %+v", c, e)
	}

	get := func(u dbq.User, id string) (int, people.PersonView) {
		var p people.PersonView
		c := a.do(u, "GET", "/api/v1/people/"+id, nil, &p)
		return c, p
	}
	// Ada sees everything about herself; her boss sees employment but no
	// sensitive fields; Bob sees the directory part only.
	if c, p := get(ada, adaP.ID.String()); c != 200 || p.Access != "self" || p.Private == nil || p.HR != nil {
		t.Errorf("self: %d %+v", c, p)
	}
	if c, p := get(boss, adaP.ID.String()); c != 200 || p.Access != "manager" || p.Employment == nil || p.Employment.EmergencyContact == "" || p.Private != nil {
		t.Errorf("manager: %d %+v", c, p)
	}
	if c, p := get(bob, adaP.ID.String()); c != 200 || p.Access != "directory" || p.Employment != nil || p.Private != nil {
		t.Errorf("colleague: %d %+v", c, p)
	}
	if c, p := get(hr, adaP.ID.String()); c != 200 || p.HR == nil || !p.HR.HasAccount {
		t.Errorf("hr: %d %+v", c, p)
	}
	var me people.PersonView
	if c := a.do(ada, "GET", "/api/v1/people/me", nil, &me); c != 200 || me.ID != adaP.ID {
		t.Errorf("me: %d %+v", c, me)
	}
	if c := a.do(hr, "GET", "/api/v1/people/me", nil, nil); c != 404 {
		t.Errorf("HR not in the register: %d", c)
	}

	// The directory hides former staff from everyone but HR.
	var list struct{ People []people.PersonView }
	a.do(bob, "GET", "/api/v1/people", nil, &list)
	if len(list.People) != 3 || list.People[0].Private != nil || list.People[0].Employment != nil {
		t.Errorf("directory for Bob: %+v", list.People)
	}
	a.do(hr, "GET", "/api/v1/people", nil, &list)
	if len(list.People) != 4 {
		t.Errorf("directory for HR: %d people", len(list.People))
	}

	// Ada changes her own contact details, but not her title.
	var upd people.PersonView
	if c := a.do(ada, "PATCH", "/api/v1/people/"+adaP.ID.String(), map[string]string{"privatePhone": " 070-123 ", "city": "London"}, &upd); c != 200 || upd.Private.PrivatePhone != "070-123" {
		t.Errorf("self update: %d %+v", c, upd.Private)
	}
	if c := a.do(ada, "PATCH", "/api/v1/people/"+adaP.ID.String(), map[string]string{"title": "VD"}, &e); c != 400 || e.Error.Field != "title" {
		t.Errorf("self changes title: %d %+v", c, e)
	}
	if c := a.do(boss, "PATCH", "/api/v1/people/"+adaP.ID.String(), map[string]string{"workPhone": "1"}, nil); c != 403 {
		t.Errorf("manager changes report: %d", c)
	}
	if c := a.do(hr, "PATCH", "/api/v1/people/"+adaP.ID.String(), map[string]string{"title": "Arkitekt", "endDate": "2019-01-01"}, &e); c != 400 || e.Error.Field != "endDate" {
		t.Errorf("end before start: %d %+v", c, e)
	}

	// The audit log names the changed fields but never the values.
	var details string
	if err := a.pool.QueryRow(context.Background(), `SELECT details::text FROM audit_log WHERE action = 'person.update' ORDER BY id DESC LIMIT 1`).Scan(&details); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(details, "privatePhone") || strings.Contains(details, "070-123") {
		t.Errorf("audit details: %s", details)
	}

	// A unit with people cannot be deleted.
	if c := a.do(hr, "DELETE", "/api/v1/org-units/"+unit.ID.String(), nil, nil); c != 409 {
		t.Errorf("delete unit in use: %d", c)
	}
	var sub people.OrgUnitView
	a.do(hr, "POST", "/api/v1/org-units", map[string]string{"name": "Backend", "parentId": unit.ID.String()}, &sub)
	if c := a.do(hr, "PATCH", "/api/v1/org-units/"+unit.ID.String(), map[string]string{"parentId": sub.ID.String()}, &e); c != 400 || e.Error.Field != "parentId" {
		t.Errorf("unit loop: %d %+v", c, e)
	}
	if c := a.do(hr, "PATCH", "/api/v1/org-units/"+unit.ID.String(), map[string]string{"headId": bossP.ID.String()}, nil); c != 200 {
		t.Errorf("set head: %d", c)
	}
	var units struct{ Units []people.OrgUnitView }
	a.do(bob, "GET", "/api/v1/org-units", nil, &units)
	if len(units.Units) != 2 || units.Units[1].HeadName != "Berit Chef" || units.Units[1].PeopleCount != 2 {
		t.Errorf("units: %+v", units.Units)
	}
	if c := a.do(hr, "DELETE", "/api/v1/org-units/"+sub.ID.String(), nil, nil); c != 204 {
		t.Errorf("delete empty unit: %d", c)
	}
}

func TestNormalizePersonalNumber(t *testing.T) {
	today := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	for in, want := range map[string]string{
		"811218-9876":   "19811218-9876",
		"19811218-9876": "19811218-9876",
		"198112189876":  "19811218-9876",
		"811218+9876":   "18811218-9876",
		"701063-2391":   "19701063-2391", // coordination number
	} {
		got, _, err := people.NormalizePersonalNumber(in, today)
		if err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "811218-9877", "abc", "8112189", "20991218-9876"} {
		if _, _, err := people.NormalizePersonalNumber(in, today); err == nil {
			t.Errorf("%s: no error", in)
		}
	}
}
