package people

import (
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/clbi/tootithr/internal/audit"
	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/db"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/httpx"
)

// OrgUnitView is an organisation unit as the API shows it.
type OrgUnitView struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	ParentID    *uuid.UUID `json:"parentId"`
	HeadID      *uuid.UUID `json:"headId"`
	HeadName    string     `json:"headName"`
	PeopleCount int        `json:"peopleCount"`
}

func (s *service) handleListUnits(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.Require(w, r); !ok {
		return
	}
	rows, err := dbq.New(s.pool).ListOrgUnits(r.Context())
	if err != nil {
		s.internal(w, r, "list org units", err)
		return
	}
	out := make([]OrgUnitView, 0, len(rows))
	for _, u := range rows {
		out = append(out, OrgUnitView{u.ID, u.Name, optUUID(u.ParentID), optUUID(u.HeadID), u.HeadName, int(u.PeopleCount)})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"units": out})
}

// OrgUnitInput is the body of create and update; a missing field is left
// as it is and an empty parentId or headId clears it.
type OrgUnitInput struct {
	Name     *string `json:"name"`
	ParentID *string `json:"parentId"`
	HeadID   *string `json:"headId"`
}

func (s *service) handleCreateUnit(w http.ResponseWriter, r *http.Request) {
	s.saveUnit(w, r, uuid.Nil)
}

func (s *service) handleUpdateUnit(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "unitId")
	if !ok {
		return
	}
	s.saveUnit(w, r, id)
}

// saveUnit creates a unit (id is uuid.Nil) or changes one.
func (s *service) saveUnit(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := auth.RequireHR(w, r)
	if !ok {
		return
	}
	var in OrgUnitInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	var saved dbq.OrgUnit
	status := http.StatusOK
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		cur := dbq.OrgUnit{ID: id}
		if id != uuid.Nil {
			var err error
			if cur, err = q.GetOrgUnit(ctx, id); errors.Is(err, pgx.ErrNoRows) {
				return errNotFound
			} else if err != nil {
				return err
			}
		}
		var changed []string
		if in.Name != nil && strings.TrimSpace(*in.Name) != cur.Name {
			cur.Name = strings.TrimSpace(*in.Name)
			changed = append(changed, "name")
		}
		if cur.Name == "" {
			return invalid("name", "ange ett namn")
		}
		for _, f := range []struct {
			name string
			in   *string
			dst  *uuid.NullUUID
		}{{"parentId", in.ParentID, &cur.ParentID}, {"headId", in.HeadID, &cur.HeadID}} {
			if f.in == nil {
				continue
			}
			var nv uuid.NullUUID
			if v := strings.TrimSpace(*f.in); v != "" {
				u, err := uuid.Parse(v)
				if err != nil {
					return invalid(f.name, "ogiltigt id")
				}
				nv = uuid.NullUUID{UUID: u, Valid: true}
			}
			if nv != *f.dst {
				*f.dst = nv
				changed = append(changed, f.name)
			}
		}
		if cur.ParentID.Valid {
			if _, err := q.GetOrgUnit(ctx, cur.ParentID.UUID); errors.Is(err, pgx.ErrNoRows) {
				return invalid("parentId", "avdelningen finns inte")
			} else if err != nil {
				return err
			}
			if id != uuid.Nil {
				loop, err := q.OrgUnitCycle(ctx, dbq.OrgUnitCycleParams{ParentID: cur.ParentID.UUID, UnitID: id})
				if err != nil {
					return err
				}
				if loop {
					return invalid("parentId", "en avdelning kan inte ligga under sig själv eller en av sina underavdelningar")
				}
			}
		}
		if cur.HeadID.Valid {
			if _, err := q.GetPerson(ctx, cur.HeadID.UUID); errors.Is(err, pgx.ErrNoRows) {
				return invalid("headId", "personen finns inte")
			} else if err != nil {
				return err
			}
		}
		var err error
		action := "org_unit.update"
		if id == uuid.Nil {
			action, status = "org_unit.create", http.StatusCreated
			saved, err = q.CreateOrgUnit(ctx, dbq.CreateOrgUnitParams{Name: cur.Name, ParentID: cur.ParentID, HeadID: cur.HeadID})
		} else {
			if len(changed) == 0 {
				saved = cur
				return nil
			}
			saved, err = q.UpdateOrgUnit(ctx, dbq.UpdateOrgUnitParams{ID: id, Name: cur.Name, ParentID: cur.ParentID, HeadID: cur.HeadID})
		}
		if err != nil {
			return err
		}
		return audit.Record(ctx, tx, r, audit.Entry{Actor: p.User.ID, Action: action, TargetType: "org_unit", TargetID: saved.ID.String(),
			Details: map[string]any{"name": saved.Name, "fields": changed}})
	})
	if errors.Is(err, errNotFound) {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "avdelningen finns inte")
		return
	}
	if s.writeWriteError(w, r, "save org unit", err) {
		return
	}
	httpx.WriteJSON(w, status, OrgUnitView{ID: saved.ID, Name: saved.Name, ParentID: optUUID(saved.ParentID), HeadID: optUUID(saved.HeadID)})
}

func (s *service) handleDeleteUnit(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.RequireHR(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, "unitId")
	if !ok {
		return
	}
	ctx := r.Context()
	errInUse := errors.New("in use")
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		u, err := q.GetOrgUnit(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		used, err := q.OrgUnitInUse(ctx, id)
		if err != nil {
			return err
		}
		if used {
			return errInUse
		}
		if _, err := q.DeleteOrgUnit(ctx, id); err != nil {
			return err
		}
		return audit.Record(ctx, tx, r, audit.Entry{Actor: p.User.ID, Action: "org_unit.delete", TargetType: "org_unit", TargetID: id.String(),
			Details: map[string]any{"name": u.Name}})
	})
	switch {
	case errors.Is(err, errNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "avdelningen finns inte")
	case errors.Is(err, errInUse):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, "flytta avdelningens personer och underavdelningar först")
	case err != nil:
		s.internal(w, r, "delete org unit", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
