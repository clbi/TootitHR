package documents_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/documents"
	"github.com/clbi/tootithr/internal/platform"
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
	documents.Register(m, platform.Deps{Pool: pool, Log: slog.New(slog.DiscardHandler)})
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

func (w *world) do(who string, r *http.Request) *httptest.ResponseRecorder {
	w.t.Helper()
	r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{User: w.users[who]}))
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, r)
	return rec
}

func (w *world) upload(who, person string, fields map[string]string, content string) *httptest.ResponseRecorder {
	w.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	fw, _ := mw.CreateFormFile("file", "../avtal.pdf")
	_, _ = io.WriteString(fw, content)
	_ = mw.Close()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/people/"+w.ppl[person].ID.String()+"/documents", &body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	return w.do(who, r)
}

func (w *world) list(who, query string) []documents.Document {
	w.t.Helper()
	rec := w.do(who, httptest.NewRequest(http.MethodGet, "/api/v1/documents"+query, nil))
	if rec.Code != http.StatusOK {
		w.t.Fatalf("list as %s: %d %s", who, rec.Code, rec.Body)
	}
	var out struct{ Documents []documents.Document }
	_ = json.NewDecoder(rec.Body).Decode(&out)
	return out.Documents
}

func names(docs []documents.Document) string {
	var s []string
	for _, d := range docs {
		s = append(s, d.Name)
	}
	return strings.Join(s, ",")
}

func TestDocuments(t *testing.T) {
	w := setup(t)
	created := func(rec *httptest.ResponseRecorder) documents.Document {
		t.Helper()
		if rec.Code != http.StatusCreated {
			t.Fatalf("upload: %d %s", rec.Code, rec.Body)
		}
		var d documents.Document
		_ = json.NewDecoder(rec.Body).Decode(&d)
		return d
	}
	contract := created(w.upload("hr", "ada", map[string]string{"category": "contract", "name": "Anställningsavtal"}, "%PDF-1.4 avtal"))
	secret := created(w.upload("hr", "ada", map[string]string{"visibility": "hr", "name": "Utredning"}, "hemligt"))
	notes := created(w.upload("boss", "ada", map[string]string{"visibility": "person", "category": "review", "name": "Samtal"}, "anteckningar"))
	own := created(w.upload("ada", "ada", nil, "intyg"))

	if contract.Category != "contract" || contract.Visibility != "person" || contract.PersonName != "ada" {
		t.Errorf("contract: %+v", contract)
	}
	if notes.Visibility != "manager" {
		t.Errorf("a manager's upload is for managers: %+v", notes)
	}
	if own.Name != "avtal.pdf" || own.Category != "other" {
		t.Errorf("default name and category: %+v", own)
	}

	// Who sees what.
	if got := names(w.list("hr", "")); got != "avtal.pdf,Samtal,Utredning,Anställningsavtal" {
		t.Errorf("hr sees %s", got)
	}
	if got := names(w.list("ada", "")); got != "avtal.pdf,Samtal,Anställningsavtal" {
		t.Errorf("ada sees %s", got)
	}
	if got := names(w.list("ceo", "")); got != "Samtal" {
		t.Errorf("manager's manager sees %s", got)
	}
	if got := names(w.list("bob", "")); got != "" {
		t.Errorf("colleague sees %s", got)
	}
	if got := names(w.list("hr", "?personId="+w.ppl["bob"].ID.String())); got != "" {
		t.Errorf("filter: %s", got)
	}
	if rec := w.do("bob", httptest.NewRequest(http.MethodGet, "/api/v1/documents?personId="+w.ppl["ada"].ID.String(), nil)); rec.Code != http.StatusNotFound {
		t.Errorf("colleague filtering by ada: %d", rec.Code)
	}

	get := func(who string, d documents.Document, suffix string) *httptest.ResponseRecorder {
		return w.do(who, httptest.NewRequest(http.MethodGet, "/api/v1/documents/"+d.ID.String()+suffix, nil))
	}
	for _, c := range []struct {
		who  string
		doc  documents.Document
		want int
	}{
		{"ada", contract, 200}, {"ada", secret, 404}, {"boss", contract, 404}, {"boss", notes, 200},
		{"bob", contract, 404}, {"hr", secret, 200},
	} {
		if rec := get(c.who, c.doc, "/content"); rec.Code != c.want {
			t.Errorf("%s downloads %s: %d, want %d", c.who, c.doc.Name, rec.Code, c.want)
		}
	}
	rec := get("ada", contract, "/content?inline=1")
	if rec.Body.String() != "%PDF-1.4 avtal" || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "inline") {
		t.Errorf("download: %q %v", rec.Body, rec.Header())
	}
	if rec := get("ada", own, "/content?inline=1"); rec.Header().Get("Content-Type") != "text/plain" {
		t.Errorf("sniffed type of a declared octet-stream: %v", rec.Header())
	}

	// Uploads that are not allowed.
	if rec := w.upload("ada", "ada", map[string]string{"visibility": "hr"}, "x"); rec.Code != http.StatusBadRequest {
		t.Errorf("ada files for HR only: %d", rec.Code)
	}
	if rec := w.upload("bob", "ada", nil, "x"); rec.Code != http.StatusNotFound {
		t.Errorf("colleague uploads: %d", rec.Code)
	}
	if rec := w.upload("hr", "ada", map[string]string{"category": "secret"}, "x"); rec.Code != http.StatusBadRequest {
		t.Errorf("bad category: %d", rec.Code)
	}

	// Whom one can file documents for.
	for who, want := range map[string]string{"hr": "ada,bob,boss,ceo", "boss": "ada,bob,boss", "bob": "bob"} {
		rec := w.do(who, httptest.NewRequest(http.MethodGet, "/api/v1/documents/people", nil))
		var out struct{ People []documents.Person }
		_ = json.NewDecoder(rec.Body).Decode(&out)
		var got []string
		for _, p := range out.People {
			got = append(got, p.Name)
		}
		if strings.Join(got, ",") != want {
			t.Errorf("%s files for %v, want %s", who, got, want)
		}
	}

	// Changes and deletes.
	patch := func(who string, d documents.Document, body string) int {
		r := httptest.NewRequest(http.MethodPatch, "/api/v1/documents/"+d.ID.String(), strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		return w.do(who, r).Code
	}
	if c := patch("ada", own, `{"name":"x"}`); c != http.StatusForbidden {
		t.Errorf("ada renames: %d", c)
	}
	if c := patch("hr", secret, `{"visibility":"person","name":"Utredning 2"}`); c != http.StatusOK {
		t.Errorf("hr changes: %d", c)
	}
	if rec := get("ada", secret, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Utredning 2") {
		t.Errorf("after change: %d %s", rec.Code, rec.Body)
	}
	del := func(who string, d documents.Document) int {
		return w.do(who, httptest.NewRequest(http.MethodDelete, "/api/v1/documents/"+d.ID.String(), nil)).Code
	}
	if c := del("ada", contract); c != http.StatusForbidden {
		t.Errorf("ada deletes HR's upload: %d", c)
	}
	if c := del("ada", own); c != http.StatusNoContent {
		t.Errorf("ada deletes her own: %d", c)
	}
	if c := del("hr", notes); c != http.StatusNoContent {
		t.Errorf("hr deletes: %d", c)
	}
	if got := names(w.list("ada", "")); got != "Utredning 2,Anställningsavtal" {
		t.Errorf("after deletes ada sees %s", got)
	}

	// Everything is in the audit log; contents never are.
	rows, err := w.q.ListAudit(context.Background(), dbq.ListAuditParams{TargetType: "document", MaxRows: 100})
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, a := range rows {
		count[a.Action]++
		if strings.Contains(string(a.Details), "PDF-1.4") || strings.Contains(string(a.Details), "hemligt") {
			t.Errorf("contents in audit: %s", a.Details)
		}
	}
	if count["document.upload"] != 4 || count["document.download"] != 5 || count["document.update"] != 1 || count["document.delete"] != 2 {
		t.Errorf("audit: %v", count)
	}
}

func TestTooLarge(t *testing.T) {
	w := setup(t)
	if rec := w.upload("hr", "ada", nil, strings.Repeat("x", documents.MaxFileSize+1)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("too large: %d %s", rec.Code, rec.Body)
	}
}
