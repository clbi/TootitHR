package audit_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/clbi/tootithr/internal/audit"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/testdb"
)

type router struct{ mux *http.ServeMux }

func (r router) HandleAPI(pattern string, h http.HandlerFunc) { r.mux.HandleFunc(pattern, h) }

func TestAuditLogIsForAdminsAndHR(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	q := dbq.New(pool)
	ada, err := q.CreateUser(ctx, dbq.CreateUserParams{Email: "ada@example.com", Name: "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if err := audit.Record(ctx, pool, nil, audit.Entry{Actor: ada.ID, Action: "test.action", TargetType: "person", TargetID: uuid.NewString(),
			Details: map[string]any{"n": i}}); err != nil {
			t.Fatal(err)
		}
	}
	var current *dbq.User
	who := func(*http.Request) (dbq.User, bool) {
		if current == nil {
			return dbq.User{}, false
		}
		return *current, true
	}
	r := router{http.NewServeMux()}
	audit.Register(r, pool, slog.New(slog.DiscardHandler), who)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}

	if w := get("/api/v1/admin/audit"); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}
	current = &dbq.User{ID: uuid.New()}
	if w := get("/api/v1/admin/audit"); w.Code != http.StatusForbidden {
		t.Fatalf("employee: %d", w.Code)
	}
	current = &dbq.User{ID: uuid.New(), IsHr: true}
	w := get("/api/v1/admin/audit?limit=2")
	var body struct {
		Entries []struct {
			ID        int64
			ActorName string
			Action    string
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusOK {
		t.Fatalf("hr: %d %s", w.Code, w.Body)
	}
	if len(body.Entries) != 2 || body.Entries[0].ActorName != "Ada" || body.Entries[0].ID < body.Entries[1].ID {
		t.Fatalf("entries: %+v", body.Entries)
	}
	w = get("/api/v1/admin/audit?before=" + jsonInt(body.Entries[1].ID))
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body.Entries) != 1 {
		t.Fatalf("next page: %s", w.Body)
	}
}

func jsonInt(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "10.0.0.1:1234"
	if got := audit.ClientIP(r); got != "10.0.0.1" {
		t.Errorf("plain: %q", got)
	}
	r.Header.Set("X-Forwarded-For", "203.0.113.7, 10.0.0.1")
	if got := audit.ClientIP(r); got != "203.0.113.7" {
		t.Errorf("forwarded: %q", got)
	}
	r.Header.Set("Fly-Client-IP", "198.51.100.2")
	if got := audit.ClientIP(r); got != "198.51.100.2" {
		t.Errorf("fly: %q", got)
	}
}
