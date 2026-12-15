// Package auth signs people in and identifies them on every request.
//
// Browser sessions are an HttpOnly cookie holding a random token; only its
// hash is stored. Sign-in is with a local account (email and password,
// Argon2id) or through an OpenID Connect provider (code flow with PKCE).
// Requests that change state with the cookie must carry the X-TootitHR-CSRF
// header, which a cross-site form cannot set.
package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/audit"
	"github.com/clbi/tootithr/internal/config"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/httpx"
)

const (
	// SessionCookie holds the session token.
	SessionCookie = "tootithr_session"
	// CSRFHeader must be sent on state-changing requests that use the cookie.
	CSRFHeader = "X-TootitHR-CSRF"
)

// Principal is the signed-in user of a request.
type Principal struct {
	User dbq.User
	// sessionHash identifies the session that authenticated the request.
	sessionHash []byte
}

type principalKey struct{}

// WithPrincipal returns ctx carrying p.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns the request's signed-in user, if any.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// Require returns the signed-in user, or writes 401 and returns false.
func Require(w http.ResponseWriter, r *http.Request) (Principal, bool) {
	p, ok := PrincipalFrom(r.Context())
	if !ok {
		httpx.WriteError(w, r, http.StatusUnauthorized, httpx.CodeUnauthorized, "sign in first")
	}
	return p, ok
}

// RequireAdmin returns the signed-in admin, or writes 401 or 403.
func RequireAdmin(w http.ResponseWriter, r *http.Request) (Principal, bool) {
	p, ok := Require(w, r)
	if ok && !p.User.IsAdmin {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only admins can do this")
		return p, false
	}
	return p, ok
}

// Router is where the service registers its routes (server.Server).
type Router interface {
	// HandleAPI registers a route under /api/v1, described in openapi.yaml.
	HandleAPI(pattern string, h http.HandlerFunc)
	// Handle registers a browser route outside the API.
	Handle(pattern string, h http.Handler)
}

// Service signs people in.
type Service struct {
	pool      *pgxpool.Pool
	log       *slog.Logger
	baseURL   string
	secure    bool
	ttl       time.Duration
	local     bool
	devMode   bool
	bootstrap string
	providers []*provider
	now       func() time.Time
}

// New returns the service for cfg.
func New(cfg config.Config, pool *pgxpool.Pool, log *slog.Logger) *Service {
	s := &Service{
		pool:      pool,
		log:       log,
		baseURL:   cfg.BaseURL,
		secure:    cfg.SecureCookies(),
		ttl:       cfg.SessionTTL,
		local:     cfg.LocalAccounts,
		devMode:   cfg.DevMode,
		bootstrap: cfg.BootstrapAdminEmail,
		now:       time.Now,
	}
	if s.ttl == 0 {
		s.ttl = 7 * 24 * time.Hour
	}
	for _, p := range cfg.OIDCProviders {
		s.providers = append(s.providers, &provider{cfg: p, redirectURL: cfg.BaseURL + "/auth/callback/" + p.ID})
	}
	return s
}

// Register adds the service's routes.
func (s *Service) Register(r Router) {
	r.HandleAPI("GET /api/v1/auth/config", s.handleConfig)
	r.HandleAPI("POST /api/v1/auth/login", s.handleLogin)
	r.HandleAPI("POST /api/v1/auth/logout", s.handleLogout)
	r.HandleAPI("POST /api/v1/auth/password", s.handleSetPassword)
	r.HandleAPI("PUT /api/v1/auth/password", s.handleChangePassword)
	r.HandleAPI("GET /api/v1/me", s.handleMe)
	r.HandleAPI("GET /api/v1/users", s.handleListUsers)
	r.HandleAPI("POST /api/v1/users", s.handleInvite)
	r.HandleAPI("POST /api/v1/users/{userId}/password-reset", s.handleResetPassword)
	r.HandleAPI("DELETE /api/v1/users/{userId}", s.handleDeleteUser)
	r.HandleAPI("PATCH /api/v1/users/{userId}", s.handleUpdateUser)
	r.Handle("GET /auth/login/{provider}", http.HandlerFunc(s.handleOIDCLogin))
	r.Handle("GET /auth/callback/{provider}", http.HandlerFunc(s.handleOIDCCallback))
	if s.devMode {
		r.Handle("POST /auth/dev-login", http.HandlerFunc(s.handleDevLogin))
	}
}

// Middleware identifies the user of each request from the session cookie
// and enforces the CSRF header on state-changing requests that use it.
// Requests without a valid session pass through anonymously; handlers call
// Require.
func (s *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(SessionCookie)
		if err != nil || c.Value == "" {
			next.ServeHTTP(w, r)
			return
		}
		p, err := s.lookupSession(r.Context(), c.Value)
		if errors.Is(err, errUnauthenticated) {
			s.clearCookie(w)
			next.ServeHTTP(w, r)
			return
		}
		if err != nil {
			s.log.ErrorContext(r.Context(), "look up session", "error", err)
			httpx.WriteInternal(w, r)
			return
		}
		if !safeMethod(r.Method) && r.Header.Get(CSRFHeader) == "" && !csrfExempt(r) {
			httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeCSRF, "missing "+CSRFHeader+" header")
			return
		}
		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
	})
}

// csrfExempt lists requests that are safe without the header: signing in
// again over an existing session (the body must be JSON, which a form
// cannot send) and the dev sign-in.
func csrfExempt(r *http.Request) bool {
	return r.URL.Path == "/api/v1/auth/login"
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

var errUnauthenticated = errors.New("unauthenticated")

func (s *Service) lookupSession(ctx context.Context, token string) (Principal, error) {
	hash := hashToken(token)
	q := dbq.New(s.pool)
	userID, err := q.TouchSession(ctx, dbq.TouchSessionParams{TokenHash: hash, NewExpiresAt: s.now().Add(s.ttl)})
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, errUnauthenticated
	}
	if err != nil {
		return Principal{}, err
	}
	u, err := q.GetUser(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, errUnauthenticated
	}
	if err != nil {
		return Principal{}, err
	}
	if u.DisabledAt != nil {
		return Principal{}, errUnauthenticated
	}
	return Principal{User: u, sessionHash: hash}, nil
}

// startSession creates a session for u and sets the cookie.
func (s *Service) startSession(ctx context.Context, db dbq.DBTX, w http.ResponseWriter, r *http.Request, u dbq.User) error {
	token := randomToken(32)
	err := dbq.New(db).CreateSession(ctx, dbq.CreateSessionParams{
		TokenHash: hashToken(token),
		UserID:    u.ID,
		ExpiresAt: s.now().Add(s.ttl),
		UserAgent: truncate(r.UserAgent(), 300),
		Ip:        audit.ClientIP(r),
	})
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secure,
		SameSite: http.SameSiteLaxMode,
		// The server-side expiry is authoritative; the cookie only needs to
		// outlive it.
		MaxAge: int((s.ttl + 24*time.Hour).Seconds()),
	})
	return nil
}

func (s *Service) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteLaxMode})
}

func (s *Service) handleLogout(w http.ResponseWriter, r *http.Request) {
	if p, ok := PrincipalFrom(r.Context()); ok {
		if err := dbq.New(s.pool).DeleteSession(r.Context(), p.sessionHash); err != nil {
			s.log.ErrorContext(r.Context(), "delete session", "error", err)
			httpx.WriteInternal(w, r)
			return
		}
		s.audit(r, audit.Entry{Actor: p.User.ID, Action: "auth.logout", TargetType: "user", TargetID: p.User.ID.String()})
	}
	s.clearCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

// Cleanup deletes expired sessions, tokens, sign-in states and old failure
// records. The server runs it hourly.
func (s *Service) Cleanup(ctx context.Context) error {
	return dbq.New(s.pool).DeleteExpiredAuthState(ctx)
}

func (s *Service) audit(r *http.Request, e audit.Entry) {
	if err := audit.Record(r.Context(), s.pool, r, e); err != nil {
		s.log.ErrorContext(r.Context(), "write audit log", "action", e.Action, "error", err)
	}
}

// userJSON is the API's User object.
type userJSON struct {
	ID        uuid.UUID `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	AvatarURL string    `json:"avatarUrl"`
}

// meJSON is the API's Me object.
type meJSON struct {
	userJSON
	Admin bool `json:"admin"`
	HR    bool `json:"hr"`
}

// UserJSON converts u to the API's User object.
func UserJSON(u dbq.User) any { return toUser(u) }

func toUser(u dbq.User) userJSON {
	return userJSON{ID: u.ID, Email: u.Email, Name: u.Name, AvatarURL: u.AvatarUrl}
}

func toMe(u dbq.User) meJSON { return meJSON{userJSON: toUser(u), Admin: u.IsAdmin, HR: u.IsHr} }

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// UserFrom returns the signed-in user of r, if any.
func UserFrom(r *http.Request) (dbq.User, bool) {
	p, ok := PrincipalFrom(r.Context())
	return p.User, ok
}

// RequireHR returns the signed-in user if they are HR staff, or writes 401
// or 403. Admin alone gives no access to HR data (docs/permissions.md).
func RequireHR(w http.ResponseWriter, r *http.Request) (Principal, bool) {
	p, ok := Require(w, r)
	if ok && !p.User.IsHr {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only HR can do this")
		return p, false
	}
	return p, ok
}
