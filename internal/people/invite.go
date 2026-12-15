package people

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/clbi/tootithr/internal/audit"
	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/db"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/httpx"
)

// PersonInvitation is the answer to an invitation.
type PersonInvitation struct {
	// Linked is true when the person already had an account with their
	// email, which is now linked to them; there is no link then.
	Linked    bool       `json:"linked"`
	SetupURL  string     `json:"setupUrl"`
	ExpiresAt *time.Time `json:"expiresAt"`
	// Emailed is true when the link was sent to the person's work email.
	Emailed bool `json:"emailed"`
}

var errHasAccount = errors.New("has account")

// handleInvite gives a person an account to sign in with: a new user with
// the person's work email and a one-time link where they choose a
// password, sent by email when mail is set up. With single sign-on people
// need no invitation; their account is made and linked the first time they
// sign in.
func (s *service) handleInvite(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.RequireHR(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, "personId")
	if !ok {
		return
	}
	ctx := r.Context()
	var out PersonInvitation
	var person dbq.Person
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		var err error
		if person, err = q.GetPerson(ctx, id); errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		} else if err != nil {
			return err
		}
		if person.UserID.Valid {
			return errHasAccount
		}
		u, err := q.GetUserByEmail(ctx, person.Email)
		switch {
		case err == nil && u.DisabledAt != nil:
			return errDisabled
		case err == nil:
			// The person has an account already: link it.
			if err := q.LinkPersonToUser(ctx, dbq.LinkPersonToUserParams{ID: id, UserID: uuid.NullUUID{UUID: u.ID, Valid: true}}); err != nil {
				return err
			}
			out.Linked = true
			return audit.Record(ctx, tx, r, audit.Entry{Actor: p.User.ID, Action: "person.link_user", TargetType: "person", TargetID: id.String(),
				Details: map[string]any{"name": DisplayName(person.FirstName, person.LastName, person.Email), "user": u.ID.String()}})
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		u, err = q.CreateUserWithRole(ctx, dbq.CreateUserWithRoleParams{Email: person.Email, Name: DisplayName(person.FirstName, person.LastName, person.Email)})
		if err != nil {
			return err
		}
		if err := q.LinkPersonToUser(ctx, dbq.LinkPersonToUserParams{ID: id, UserID: uuid.NullUUID{UUID: u.ID, Valid: true}}); err != nil {
			return err
		}
		expires := s.now().Add(auth.InviteTTL).UTC()
		if out.SetupURL, err = auth.SetupLink(ctx, tx, s.d.BaseURL, u.ID, "invite", p.User.ID, expires); err != nil {
			return err
		}
		out.ExpiresAt = &expires
		return audit.Record(ctx, tx, r, audit.Entry{Actor: p.User.ID, Action: "user.invite", TargetType: "user", TargetID: u.ID.String(),
			Details: map[string]any{"email": u.Email, "person": id.String(), "admin": false, "hr": false}})
	})
	switch {
	case errors.Is(err, errNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "personen finns inte")
		return
	case errors.Is(err, errHasAccount):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, "personen har redan ett konto")
		return
	case errors.Is(err, errDisabled):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, "personens konto är borttaget; en administratör bjuder in igen under Användare")
		return
	case err != nil:
		s.internal(w, r, "invite person", err)
		return
	}
	if out.SetupURL != "" && s.d.Mailer != nil {
		out.Emailed = s.mailInvitation(ctx, person, out.SetupURL, *out.ExpiresAt)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

var errDisabled = errors.New("disabled")

func (s *service) mailInvitation(ctx context.Context, p dbq.Person, link string, expires time.Time) bool {
	name := p.FirstName
	if name == "" {
		name = DisplayName(p.FirstName, p.LastName, p.Email)
	}
	loc, err := time.LoadLocation("Europe/Stockholm")
	if err != nil {
		loc = time.UTC
	}
	body := fmt.Sprintf("Hej %s!\n\nDu har fått ett konto i TootitHR, där du ser dina uppgifter, ansöker om ledighet och hittar dina kollegor.\n\n"+
		"Välj ditt lösenord här:\n%s\n\nLänken fungerar en gång och gäller till %s.\n",
		name, link, expires.In(loc).Format("2006-01-02 15:04"))
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := s.d.Mailer.Send(ctx, p.Email, "Ditt konto i TootitHR", body); err != nil {
		s.log.WarnContext(ctx, "mail invitation", "error", err)
		return false
	}
	return true
}
