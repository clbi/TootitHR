package people_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/people"
	"github.com/clbi/tootithr/internal/testdb"
)

func TestAccess(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	q := dbq.New(pool)
	add := func(email string, manager *dbq.Person) dbq.Person {
		t.Helper()
		var m uuid.NullUUID
		if manager != nil {
			m = uuid.NullUUID{UUID: manager.ID, Valid: true}
		}
		p, err := q.InsertPerson(ctx, dbq.InsertPersonParams{Email: email, FirstName: email, EmploymentType: "permanent", ManagerID: m})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	ceo := add("ceo@example.com", nil)
	boss := add("boss@example.com", &ceo)
	ada := add("ada@example.com", &boss)
	bob := add("bob@example.com", &boss)

	user := func(email string, hr bool) dbq.User {
		u, err := q.CreateUser(ctx, dbq.CreateUserParams{Email: email, Name: email})
		if err != nil {
			t.Fatal(err)
		}
		u.IsHr = hr
		return u
	}
	adaUser, bossUser, ceoUser, hrUser := user("ADA@example.com", false), user("boss@example.com", false), user("ceo@example.com", false), user("hr@example.com", true)
	adminUser := user("admin@example.com", false)
	adminUser.IsAdmin = true

	for _, c := range []struct {
		name   string
		u      dbq.User
		person uuid.UUID
		want   people.Level
	}{
		{"self", adaUser, ada.ID, people.Self},
		{"colleague", adaUser, bob.ID, people.Directory},
		{"report", adaUser, boss.ID, people.Directory},
		{"manager", bossUser, ada.ID, people.Manager},
		{"manager's manager", ceoUser, ada.ID, people.Manager},
		{"hr", hrUser, ada.ID, people.HR},
		{"admin is not HR", adminUser, ada.ID, people.Directory},
	} {
		got, err := people.Access(ctx, pool, c.u, c.person)
		if err != nil || got != c.want {
			t.Errorf("%s: %v %v, want %v", c.name, got, err, c.want)
		}
	}
	// The first lookup linked Ada's account to her record.
	if p, _ := q.GetPerson(ctx, ada.ID); p.UserID.UUID != adaUser.ID {
		t.Errorf("not linked: %+v", p.UserID)
	}
	if people.Manager.CanSeeSensitive() || !people.Self.CanSeeSensitive() || people.Directory.CanSeeHRData() {
		t.Error("level helpers")
	}
}
