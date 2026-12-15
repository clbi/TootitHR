// Package audit records who did what in the audit_log table: sign-ins,
// account changes and every change to HR data.
package audit

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/httpx"
)

// Entry is one audit record.
type Entry struct {
	// Actor is the user who acted; uuid.Nil for the system.
	Actor      uuid.UUID
	Action     string // for example "auth.login" or "file.trash"
	TargetType string // for example "user", "team", "project", "file"
	TargetID   string
	Details    map[string]any
}

// Record writes e. r, when not nil, adds the client address and request ID.
func Record(ctx context.Context, db dbq.DBTX, r *http.Request, e Entry) error {
	details := []byte("{}")
	if len(e.Details) > 0 {
		var err error
		if details, err = json.Marshal(e.Details); err != nil {
			return err
		}
	}
	p := dbq.InsertAuditParams{
		Action:     e.Action,
		TargetType: e.TargetType,
		TargetID:   e.TargetID,
		Details:    details,
	}
	if e.Actor != uuid.Nil {
		p.ActorID = uuid.NullUUID{UUID: e.Actor, Valid: true}
	}
	if r != nil {
		p.Ip = ClientIP(r)
		p.RequestID = httpx.RequestID(r.Context())
	}
	return dbq.New(db).InsertAudit(ctx, p)
}

// ClientIP is the address of the client. TootitHR always runs behind a
// reverse proxy (Fly.io, Caddy or Cloudflare Tunnel), so the address the
// proxy reports wins: Fly-Client-IP, CF-Connecting-IP, then the first
// X-Forwarded-For entry. Without them it is the connection's address.
func ClientIP(r *http.Request) string {
	for _, h := range []string{"Fly-Client-IP", "CF-Connecting-IP"} {
		if v := strings.TrimSpace(r.Header.Get(h)); v != "" && net.ParseIP(v) != nil {
			return v
		}
	}
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		first := strings.TrimSpace(strings.Split(v, ",")[0])
		if net.ParseIP(first) != nil {
			return first
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// Router is where the audit log page's route is registered.
type Router interface {
	HandleAPI(pattern string, h http.HandlerFunc)
}

// Register adds GET /api/v1/admin/audit, the audit log for admins and HR.
// who returns the signed-in user (auth.UserFrom); auth imports this
// package, so it is passed in.
func Register(r Router, pool *pgxpool.Pool, log *slog.Logger, who func(*http.Request) (dbq.User, bool)) {
	r.HandleAPI("GET /api/v1/admin/audit", func(w http.ResponseWriter, r *http.Request) {
		u, ok := who(r)
		if !ok {
			httpx.WriteError(w, r, http.StatusUnauthorized, httpx.CodeUnauthorized, "sign in first")
			return
		}
		if !u.IsAdmin && !u.IsHr {
			httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only admins and HR can read the audit log")
			return
		}
		q := r.URL.Query()
		before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 || limit > 200 {
			limit = 50
		}
		rows, err := dbq.New(pool).ListAudit(r.Context(), dbq.ListAuditParams{
			Before: before, TargetType: q.Get("targetType"), TargetID: q.Get("targetId"), MaxRows: int32(limit),
		})
		if err != nil {
			log.Error("list audit log", "error", err)
			httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "could not read the audit log")
			return
		}
		type item struct {
			ID         int64           `json:"id"`
			At         time.Time       `json:"at"`
			ActorName  string          `json:"actorName"`
			ActorEmail string          `json:"actorEmail"`
			Action     string          `json:"action"`
			TargetType string          `json:"targetType"`
			TargetID   string          `json:"targetId"`
			Details    json.RawMessage `json:"details"`
			IP         string          `json:"ip"`
		}
		out := make([]item, 0, len(rows))
		for _, a := range rows {
			out = append(out, item{a.ID, a.At, a.ActorName, a.ActorEmail, a.Action, a.TargetType, a.TargetID, a.Details, a.Ip})
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"entries": out})
	})
}
