package backup

import (
	"errors"
	"net/http"
	"time"

	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/httpx"
)

// Register adds the admin backup endpoints.
func (s *Service) Register(r auth.Router) {
	r.HandleAPI("GET /api/v1/admin/backups", s.handleList)
	r.HandleAPI("POST /api/v1/admin/backups", s.handleStart)
}

type statusJSON struct {
	Enabled bool       `json:"enabled"`
	Target  string     `json:"target"`
	HourUTC int        `json:"hourUtc"`
	Keep    int        `json:"keep"`
	Next    *time.Time `json:"next"`
	Backups []Run      `json:"backups"`
}

func (s *Service) handleList(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.RequireAdmin(w, r); !ok {
		return
	}
	runs, err := s.List(r.Context(), 50)
	if err != nil {
		s.log().Error("list backups", "error", err)
		httpx.WriteInternal(w, r)
		return
	}
	st := statusJSON{Enabled: s.Enabled(), Target: s.TargetName, HourUTC: s.Hour, Keep: s.Keep, Backups: runs}
	if st.Enabled {
		next := Next(s.Hour, time.Now())
		st.Next = &next
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}

func (s *Service) handleStart(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.RequireAdmin(w, r)
	if !ok {
		return
	}
	run, err := s.Start(r.Context(), TriggerManual, p.User.ID)
	switch {
	case errors.Is(err, ErrOff):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, err.Error())
	case errors.Is(err, ErrRunning):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, err.Error())
	case err != nil:
		s.log().Error("start backup", "error", err)
		httpx.WriteInternal(w, r)
	default:
		run.StartedBy = &Person{ID: p.User.ID.String(), Name: p.User.Name}
		httpx.WriteJSON(w, http.StatusAccepted, run)
	}
}
