package people_test

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/clbi/tootithr/internal/people"
	"github.com/clbi/tootithr/internal/platform"
	"github.com/clbi/tootithr/internal/testdb"

	"github.com/clbi/tootithr/internal/db/dbq"
)

type fakeMailer struct {
	mu   sync.Mutex
	sent []string
}

func (m *fakeMailer) Send(_ context.Context, to, subject, body string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, to+"|"+body)
	return nil
}

func TestInvite(t *testing.T) {
	pool := testdb.New(t)
	mailer := &fakeMailer{}
	m := mux{http.NewServeMux()}
	people.Register(m, platform.Deps{Pool: pool, Log: slog.New(slog.DiscardHandler), BaseURL: "https://hr.example.com", Mailer: mailer})
	a := &api{t: t, pool: pool, h: m}
	q := dbq.New(pool)
	hr := user(t, q, "hr@example.com", true)
	bob := user(t, q, "bob@example.com", false)

	var ada, bobP people.PersonView
	a.do(hr, "POST", "/api/v1/people", map[string]string{"email": "ada@example.com", "firstName": "Ada"}, &ada)

	if c := a.do(bob, "POST", "/api/v1/people/"+ada.ID.String()+"/invite", nil, nil); c != 403 {
		t.Errorf("non-HR invites: %d", c)
	}
	var inv people.PersonInvitation
	if c := a.do(hr, "POST", "/api/v1/people/"+ada.ID.String()+"/invite", nil, &inv); c != 200 || inv.Linked || !inv.Emailed || !strings.HasPrefix(inv.SetupURL, "https://hr.example.com/set-password#token=") {
		t.Fatalf("invite: %d %+v", c, inv)
	}
	if len(mailer.sent) != 1 || !strings.HasPrefix(mailer.sent[0], "ada@example.com|Hej Ada!") || !strings.Contains(mailer.sent[0], inv.SetupURL) {
		t.Errorf("mail: %v", mailer.sent)
	}
	var p people.PersonView
	a.do(hr, "GET", "/api/v1/people/"+ada.ID.String(), nil, &p)
	if !p.HR.HasAccount {
		t.Error("not linked to the new account")
	}
	if c := a.do(hr, "POST", "/api/v1/people/"+ada.ID.String()+"/invite", nil, nil); c != 409 {
		t.Errorf("invite twice: %d", c)
	}

	// Bob has an account but no record yet: inviting links it.
	a.do(hr, "POST", "/api/v1/people", map[string]string{"email": "bob@example.com", "firstName": "Bob"}, &bobP)
	inv = people.PersonInvitation{}
	if c := a.do(hr, "POST", "/api/v1/people/"+bobP.ID.String()+"/invite", nil, &inv); c != 200 || !inv.Linked || inv.SetupURL != "" {
		t.Errorf("link: %d %+v", c, inv)
	}
	if got, _ := q.GetPerson(context.Background(), bobP.ID); got.UserID.UUID != bob.ID {
		t.Errorf("bob linked to %v", got.UserID)
	}
}
