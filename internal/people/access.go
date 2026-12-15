// Package people is the person register (track 1 in docs/plan.md). This
// file is the contract the other modules build on: who a signed-in user is
// in the register, and what they may see and change of a person.
package people

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/clbi/tootithr/internal/db/dbq"
)

// Level is what a viewer may do with a person's data. Higher levels
// include the lower ones.
type Level int

const (
	// Directory: the public part only (name, title, unit, manager, work
	// contact details). Everyone signed in has at least this.
	Directory Level = iota
	// Manager: the viewer is above the person in the reporting line. Sees
	// the person's HR data and approves for them, but not sensitive fields.
	Manager
	// Self: the person themselves. Sees all their own data, sensitive
	// fields included, and changes their own contact details.
	Self
	// HR: HR staff. See and change everything. Admin alone is not HR.
	HR
)

// CanSeeHRData reports whether the level shows more than the directory.
func (l Level) CanSeeHRData() bool { return l >= Manager }

// CanSeeSensitive reports whether the level shows sensitive fields such as
// the personal identity number, salary and health notes.
func (l Level) CanSeeSensitive() bool { return l >= Self && l != Manager }

// Me returns the person the user is in the register, linking the user to
// the person by email the first time. ok is false when the user is not in
// the register (for example an admin who does not work in the company).
func Me(ctx context.Context, db dbq.DBTX, u dbq.User) (person dbq.Person, ok bool, err error) {
	q := dbq.New(db)
	p, err := q.PersonForUser(ctx, dbq.PersonForUserParams{UserID: uuid.NullUUID{UUID: u.ID, Valid: true}, Email: u.Email})
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.Person{}, false, nil
	}
	if err != nil {
		return dbq.Person{}, false, err
	}
	if !p.UserID.Valid {
		if err := q.LinkPersonToUser(ctx, dbq.LinkPersonToUserParams{ID: p.ID, UserID: uuid.NullUUID{UUID: u.ID, Valid: true}}); err != nil {
			return dbq.Person{}, false, err
		}
		p.UserID = uuid.NullUUID{UUID: u.ID, Valid: true}
	}
	return p, true, nil
}

// Access returns what user u may do with the person personID. HR staff get
// HR without a lookup; admins are treated like everyone else.
func Access(ctx context.Context, db dbq.DBTX, u dbq.User, personID uuid.UUID) (Level, error) {
	if u.IsHr {
		return HR, nil
	}
	me, ok, err := Me(ctx, db, u)
	if err != nil || !ok {
		return Directory, err
	}
	if me.ID == personID {
		return Self, nil
	}
	boss, err := dbq.New(db).IsManagerOf(ctx, dbq.IsManagerOfParams{ManagerID: me.ID, PersonID: personID})
	if err != nil {
		return Directory, err
	}
	if boss {
		return Manager, nil
	}
	return Directory, nil
}
