package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/clbi/tootithr/internal/audit"
	"github.com/clbi/tootithr/internal/db"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/httpx"
)

// Lifetimes of one-time password links and sign-in rate limits.
const (
	InviteTTL = 7 * 24 * time.Hour

	failureWindow   = 15 * time.Minute
	maxEmailFailure = 10 // per address in the window
	maxIPFailure    = 50 // per client in the window
)

func (s *Service) handleConfig(w http.ResponseWriter, r *http.Request) {
	type providerJSON struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		LoginURL string `json:"loginUrl"`
	}
	out := struct {
		LocalAccounts bool           `json:"localAccounts"`
		Providers     []providerJSON `json:"providers"`
	}{LocalAccounts: s.local, Providers: []providerJSON{}}
	for _, p := range s.providers {
		out.Providers = append(out.Providers, providerJSON{ID: p.cfg.ID, Name: p.cfg.Name, LoginURL: "/auth/login/" + p.cfg.ID})
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Service) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.local {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "sign-in with a password is turned off")
		return
	}
	// A form cannot send JSON, so requiring it keeps cross-site forms from
	// signing someone in to another account.
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		httpx.WriteError(w, r, http.StatusUnsupportedMediaType, httpx.CodeBadRequest, "send the body as application/json")
		return
	}
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	email := strings.TrimSpace(body.Email)
	ctx := r.Context()
	q := dbq.New(s.pool)

	emailKey, ipKey := "email:"+strings.ToLower(email), "ip:"+audit.ClientIP(r)
	since := s.now().Add(-failureWindow)
	for key, limit := range map[string]int64{emailKey: maxEmailFailure, ipKey: maxIPFailure} {
		n, err := q.CountLoginFailures(ctx, dbq.CountLoginFailuresParams{Key: key, Since: since})
		if err != nil {
			s.internal(w, r, "count login failures", err)
			return
		}
		if n >= limit {
			w.Header().Set("Retry-After", strconv.Itoa(int(failureWindow.Seconds())))
			httpx.WriteError(w, r, http.StatusTooManyRequests, httpx.CodeRateLimited, "too many failed sign-ins; try again later")
			return
		}
	}

	u, err := q.GetUserByEmail(ctx, email)
	hash := dummyHash
	if err == nil && u.PasswordHash != nil {
		hash = *u.PasswordHash
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.internal(w, r, "find user", err)
		return
	}
	ok := VerifyPassword(hash, body.Password) && err == nil && u.PasswordHash != nil && u.DisabledAt == nil
	if !ok {
		for _, key := range []string{emailKey, ipKey} {
			if err := q.RecordLoginFailure(ctx, key); err != nil {
				s.log.ErrorContext(ctx, "record login failure", "error", err)
			}
		}
		s.audit(r, audit.Entry{Action: "auth.login_failed", TargetType: "user", TargetID: loggedEmail(email)})
		httpx.WriteError(w, r, http.StatusUnauthorized, httpx.CodeUnauthorized, "wrong email or password")
		return
	}
	if err := q.ClearLoginFailures(ctx, emailKey); err != nil {
		s.log.ErrorContext(ctx, "clear login failures", "error", err)
	}
	if u, err = s.applyBootstrap(ctx, s.pool, u, true); err != nil {
		s.internal(w, r, "bootstrap admin", err)
		return
	}
	if err := s.startSession(ctx, s.pool, w, r, u); err != nil {
		s.internal(w, r, "start session", err)
		return
	}
	s.audit(r, audit.Entry{Actor: u.ID, Action: "auth.login", TargetType: "user", TargetID: u.ID.String(), Details: map[string]any{"method": "password"}})
	httpx.WriteJSON(w, http.StatusOK, toMe(u))
}

// handleSetPassword uses a one-time link token to set a password, then signs
// the person in.
func (s *Service) handleSetPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	ctx := r.Context()
	var u dbq.User
	var invalid error
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		row, err := q.TakePasswordToken(ctx, hashToken(body.Token))
		if errors.Is(err, pgx.ErrNoRows) {
			invalid = errors.New("this link is invalid or has expired")
			return invalid
		}
		if err != nil {
			return err
		}
		if u, err = q.GetUser(ctx, row.UserID); err != nil {
			return err
		}
		if u.DisabledAt != nil {
			invalid = errors.New("this account is disabled")
			return invalid
		}
		if err := ValidatePassword(body.Password, u.Email); err != nil {
			invalid = err
			return err
		}
		if err := q.SetPasswordHash(ctx, dbq.SetPasswordHashParams{ID: u.ID, PasswordHash: ptr(HashPassword(body.Password))}); err != nil {
			return err
		}
		// Every other session ends: a reset link means the old password may
		// be known to someone else.
		if err := q.DeleteUserSessionsExcept(ctx, dbq.DeleteUserSessionsExceptParams{UserID: u.ID, Keep: []byte{}}); err != nil {
			return err
		}
		if err := q.DeleteUserPasswordTokens(ctx, u.ID); err != nil {
			return err
		}
		if u, err = s.applyBootstrap(ctx, tx, u, true); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, r, audit.Entry{Actor: u.ID, Action: "auth.password_set", TargetType: "user", TargetID: u.ID.String(), Details: map[string]any{"purpose": row.Purpose}}); err != nil {
			return err
		}
		return s.startSession(ctx, tx, w, r, u)
	})
	if invalid != nil {
		httpx.WriteInvalid(w, r, fieldFor(invalid), invalid.Error())
		return
	}
	if err != nil {
		s.internal(w, r, "set password", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toMe(u))
}

func fieldFor(err error) string {
	if strings.Contains(err.Error(), "password") {
		return "password"
	}
	return "token"
}

func (s *Service) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	p, ok := Require(w, r)
	if !ok {
		return
	}
	var body struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if p.User.PasswordHash == nil || !VerifyPassword(*p.User.PasswordHash, body.CurrentPassword) {
		httpx.WriteInvalid(w, r, "currentPassword", "the current password is wrong")
		return
	}
	if err := ValidatePassword(body.NewPassword, p.User.Email); err != nil {
		httpx.WriteInvalid(w, r, "newPassword", err.Error())
		return
	}
	ctx := r.Context()
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.SetPasswordHash(ctx, dbq.SetPasswordHashParams{ID: p.User.ID, PasswordHash: ptr(HashPassword(body.NewPassword))}); err != nil {
			return err
		}
		// Other sessions end; this one stays.
		if err := q.DeleteUserSessionsExcept(ctx, dbq.DeleteUserSessionsExceptParams{UserID: p.User.ID, Keep: p.sessionHash}); err != nil {
			return err
		}
		return audit.Record(ctx, tx, r, audit.Entry{Actor: p.User.ID, Action: "auth.password_changed", TargetType: "user", TargetID: p.User.ID.String()})
	})
	if err != nil {
		s.internal(w, r, "change password", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleMe(w http.ResponseWriter, r *http.Request) {
	if p, ok := Require(w, r); ok {
		httpx.WriteJSON(w, http.StatusOK, toMe(p.User))
	}
}

func (s *Service) handleListUsers(w http.ResponseWriter, r *http.Request) {
	if _, ok := Require(w, r); !ok {
		return
	}
	users, err := dbq.New(s.pool).SearchUsers(r.Context(), dbq.SearchUsersParams{Q: strings.TrimSpace(r.URL.Query().Get("q")), MaxRows: 100})
	if err != nil {
		s.internal(w, r, "list users", err)
		return
	}
	out := make([]meJSON, len(users))
	for i, u := range users {
		out[i] = toMe(u)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// handleUpdateUser gives or takes away the admin and HR roles.
func (s *Service) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	p, ok := RequireAdmin(w, r)
	if !ok {
		return
	}
	u, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Admin *bool `json:"admin"`
		HR    *bool `json:"hr"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if body.Admin == nil && body.HR == nil {
		httpx.WriteInvalid(w, r, "admin", "admin or hr is required")
		return
	}
	if body.Admin != nil && u.ID == p.User.ID && !*body.Admin {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "you cannot take admin away from yourself")
		return
	}
	ctx := r.Context()
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if body.Admin != nil && u.IsAdmin != *body.Admin {
			if !*body.Admin {
				n, err := q.CountAdmins(ctx)
				if err != nil {
					return err
				}
				if n <= 1 {
					return errLastAdmin
				}
			}
			if err := q.SetUserAdmin(ctx, dbq.SetUserAdminParams{ID: u.ID, IsAdmin: *body.Admin}); err != nil {
				return err
			}
			if err := audit.Record(ctx, tx, r, audit.Entry{Actor: p.User.ID, Action: "user.admin", TargetType: "user", TargetID: u.ID.String(),
				Details: map[string]any{"email": u.Email, "admin": *body.Admin}}); err != nil {
				return err
			}
		}
		if body.HR != nil && u.IsHr != *body.HR {
			if err := q.SetUserHR(ctx, dbq.SetUserHRParams{ID: u.ID, IsHr: *body.HR}); err != nil {
				return err
			}
			if err := audit.Record(ctx, tx, r, audit.Entry{Actor: p.User.ID, Action: "user.hr", TargetType: "user", TargetID: u.ID.String(),
				Details: map[string]any{"email": u.Email, "hr": *body.HR}}); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, errLastAdmin) {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "the last admin stays an admin")
		return
	}
	if err != nil {
		s.internal(w, r, "update user", err)
		return
	}
	if body.Admin != nil {
		u.IsAdmin = *body.Admin
	}
	if body.HR != nil {
		u.IsHr = *body.HR
	}
	httpx.WriteJSON(w, http.StatusOK, toMe(u))
}

// handleInvite creates a local account and returns a one-time link where
// the person sets a password. The admin passes the link on.
func (s *Service) handleInvite(w http.ResponseWriter, r *http.Request) {
	p, ok := RequireAdmin(w, r)
	if !ok {
		return
	}
	var body struct {
		Email string `json:"email"`
		Name  string `json:"name"`
		Admin bool   `json:"admin"`
		HR    bool   `json:"hr"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	addr, err := mail.ParseAddress(strings.TrimSpace(body.Email))
	if err != nil || addr.Address != strings.TrimSpace(body.Email) {
		httpx.WriteInvalid(w, r, "email", "enter a valid email address")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name, _, _ = strings.Cut(addr.Address, "@")
	}
	ctx := r.Context()
	var u dbq.User
	var link string
	expires := s.now().Add(InviteTTL)
	err = db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		old, err := q.GetUserByEmail(ctx, addr.Address)
		switch {
		case err == nil && old.DisabledAt != nil:
			// A removed person comes back.
			u, err = q.EnableInvitedUser(ctx, dbq.EnableInvitedUserParams{ID: old.ID, IsAdmin: body.Admin, IsHr: body.HR, Name: strings.TrimSpace(body.Name)})
		case errors.Is(err, pgx.ErrNoRows):
			u, err = q.CreateUserWithRole(ctx, dbq.CreateUserWithRoleParams{Email: addr.Address, Name: name, IsAdmin: body.Admin, IsHr: body.HR})
		case err == nil:
			return errUserExists
		}
		if err != nil {
			return err
		}
		if link, err = s.passwordLink(ctx, tx, u.ID, "invite", p.User.ID, expires); err != nil {
			return err
		}
		return audit.Record(ctx, tx, r, audit.Entry{Actor: p.User.ID, Action: "user.invite", TargetType: "user", TargetID: u.ID.String(),
			Details: map[string]any{"email": u.Email, "admin": u.IsAdmin, "hr": u.IsHr}})
	})
	var pgErr *pgconn.PgError
	if errors.Is(err, errUserExists) || errors.As(err, &pgErr) && pgErr.Code == "23505" {
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, "a user with this email already exists")
		return
	}
	if err != nil {
		s.internal(w, r, "invite user", err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"user": toUser(u), "setupUrl": link, "expiresAt": expires.UTC()})
}

var errUserExists = errors.New("user exists")

// targetUser reads the user named by the path, for admin actions on
// people. It writes the error response when there is none.
func (s *Service) targetUser(w http.ResponseWriter, r *http.Request) (dbq.User, bool) {
	id, err := uuid.Parse(r.PathValue("userId"))
	if err != nil {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such user")
		return dbq.User{}, false
	}
	u, err := dbq.New(s.pool).GetUser(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && u.DisabledAt != nil {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such user")
		return dbq.User{}, false
	}
	if err != nil {
		s.internal(w, r, "get user", err)
		return dbq.User{}, false
	}
	return u, true
}

// handleResetPassword returns a one-time link where a person sets a new
// password. The admin passes it on.
func (s *Service) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	p, ok := RequireAdmin(w, r)
	if !ok {
		return
	}
	u, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var link string
	expires := s.now().Add(InviteTTL)
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if link, err = s.passwordLink(ctx, tx, u.ID, "reset", p.User.ID, expires); err != nil {
			return err
		}
		return audit.Record(ctx, tx, r, audit.Entry{Actor: p.User.ID, Action: "user.password_reset", TargetType: "user", TargetID: u.ID.String(),
			Details: map[string]any{"email": u.Email}})
	})
	if err != nil {
		s.internal(w, r, "reset password", err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"user": toUser(u), "setupUrl": link, "expiresAt": expires.UTC()})
}

// handleDeleteUser disables an account: the person is signed out and can
// no longer sign in. What they made stays.
func (s *Service) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	p, ok := RequireAdmin(w, r)
	if !ok {
		return
	}
	u, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	if u.ID == p.User.ID {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "you cannot remove yourself")
		return
	}
	ctx := r.Context()
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if u.IsAdmin {
			n, err := q.CountAdmins(ctx)
			if err != nil {
				return err
			}
			if n <= 1 {
				return errLastAdmin
			}
		}
		if err := q.DisableUser(ctx, u.ID); err != nil {
			return err
		}
		if err := q.DeleteUserSessions(ctx, u.ID); err != nil {
			return err
		}
		if err := q.DeleteUserPasswordTokens(ctx, u.ID); err != nil {
			return err
		}
		return audit.Record(ctx, tx, r, audit.Entry{Actor: p.User.ID, Action: "user.remove", TargetType: "user", TargetID: u.ID.String(),
			Details: map[string]any{"email": u.Email}})
	})
	if errors.Is(err, errLastAdmin) {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "the last admin cannot be removed")
		return
	}
	if err != nil {
		s.internal(w, r, "remove user", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var errLastAdmin = errors.New("last admin")

// passwordLink creates a one-time token for userID and returns the link to
// the page where it is used. Earlier tokens for the user stop working.
func (s *Service) passwordLink(ctx context.Context, tx dbq.DBTX, userID uuid.UUID, purpose string, by uuid.UUID, expires time.Time) (string, error) {
	return SetupLink(ctx, tx, s.baseURL, userID, purpose, by, expires)
}

// SetupLink makes a one-time link where the user sets a password, valid
// until expires, and removes the user's earlier links. purpose is "invite"
// or "reset"; by is who asked for it (uuid.Nil for the system). Modules
// that invite people (internal/people) use it with the base URL from
// platform.Deps.
func SetupLink(ctx context.Context, tx dbq.DBTX, baseURL string, userID uuid.UUID, purpose string, by uuid.UUID, expires time.Time) (string, error) {
	q := dbq.New(tx)
	if err := q.DeleteUserPasswordTokens(ctx, userID); err != nil {
		return "", err
	}
	token := randomToken(32)
	p := dbq.CreatePasswordTokenParams{TokenHash: hashToken(token), UserID: userID, Purpose: purpose, ExpiresAt: expires}
	if by != uuid.Nil {
		p.CreatedBy = uuid.NullUUID{UUID: by, Valid: true}
	}
	if err := q.CreatePasswordToken(ctx, p); err != nil {
		return "", err
	}
	return baseURL + "/set-password#token=" + token, nil
}

// BootstrapAdmin makes sure the bootstrap admin exists when local accounts
// are on. It returns a one-time link to set the password when the account
// has none yet, which the server logs.
func (s *Service) BootstrapAdmin(ctx context.Context) (string, error) {
	if s.bootstrap == "" || !s.local {
		return "", nil
	}
	var link string
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		u, err := q.GetUserByEmail(ctx, s.bootstrap)
		if errors.Is(err, pgx.ErrNoRows) {
			name, _, _ := strings.Cut(s.bootstrap, "@")
			u, err = q.CreateUserWithRole(ctx, dbq.CreateUserWithRoleParams{Email: s.bootstrap, Name: name, IsAdmin: true})
		}
		if err != nil {
			return err
		}
		if err := q.SetUserAdmin(ctx, dbq.SetUserAdminParams{ID: u.ID, IsAdmin: true}); err != nil {
			return err
		}
		if u.PasswordHash != nil {
			return nil
		}
		link, err = s.passwordLink(ctx, tx, u.ID, "invite", uuid.Nil, s.now().Add(24*time.Hour))
		return err
	})
	return link, err
}

// applyBootstrap makes u an admin when the bootstrap admin email is its
// verified email.
func (s *Service) applyBootstrap(ctx context.Context, tx dbq.DBTX, u dbq.User, verified bool) (dbq.User, error) {
	if !verified || s.bootstrap == "" || u.IsAdmin || !strings.EqualFold(u.Email, s.bootstrap) {
		return u, nil
	}
	if err := dbq.New(tx).SetUserAdmin(ctx, dbq.SetUserAdminParams{ID: u.ID, IsAdmin: true}); err != nil {
		return u, err
	}
	u.IsAdmin = true
	return u, nil
}

func (s *Service) internal(w http.ResponseWriter, r *http.Request, what string, err error) {
	s.log.ErrorContext(r.Context(), what, "error", err, "request_id", httpx.RequestID(r.Context()))
	httpx.WriteInternal(w, r)
}

// loggedEmail keeps unknown addresses typed at sign-in out of the audit log
// in full: only the domain is kept.
func loggedEmail(email string) string {
	if _, domain, ok := strings.Cut(email, "@"); ok {
		return "*@" + truncate(domain, 100)
	}
	return fmt.Sprintf("(%d characters)", len(email))
}

func ptr[T any](v T) *T { return &v }
