package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"

	"github.com/clbi/tootithr/internal/audit"
	"github.com/clbi/tootithr/internal/config"
	"github.com/clbi/tootithr/internal/db"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/httpx"
)

const loginStateTTL = 10 * time.Minute

// provider wraps one configured OIDC identity provider. Discovery is lazy
// and retried, so TootitHR starts even when a provider is briefly down.
type provider struct {
	cfg         config.OIDCProvider
	redirectURL string

	mu       sync.Mutex
	oauth    *oauth2.Config
	verifier *oidc.IDTokenVerifier
}

func (p *provider) init(ctx context.Context) (*oauth2.Config, *oidc.IDTokenVerifier, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.oauth != nil {
		return p.oauth, p.verifier, nil
	}
	op, err := oidc.NewProvider(ctx, p.cfg.Issuer)
	if err != nil {
		return nil, nil, fmt.Errorf("oidc discovery for %s: %w", p.cfg.ID, err)
	}
	p.oauth = &oauth2.Config{
		ClientID:     p.cfg.ClientID,
		ClientSecret: p.cfg.ClientSecret,
		Endpoint:     op.Endpoint(),
		RedirectURL:  p.redirectURL,
		Scopes:       p.cfg.Scopes,
	}
	p.verifier = op.Verifier(&oidc.Config{ClientID: p.cfg.ClientID})
	return p.oauth, p.verifier, nil
}

func (s *Service) provider(id string) (*provider, bool) {
	for _, p := range s.providers {
		if p.cfg.ID == id {
			return p, true
		}
	}
	return nil, false
}

// login is an identity a provider vouched for.
type login struct {
	Provider      string
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
}

func (s *Service) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	p, ok := s.provider(r.PathValue("provider"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	oauth, _, err := p.init(r.Context())
	if err != nil {
		s.log.ErrorContext(r.Context(), "identity provider unavailable", "provider", p.cfg.ID, "error", err)
		loginError(w, r, "provider_unavailable")
		return
	}
	state, nonce, verifier := randomToken(24), randomToken(24), oauth2.GenerateVerifier()
	err = dbq.New(s.pool).CreateOIDCState(r.Context(), dbq.CreateOIDCStateParams{
		State: state, Provider: p.cfg.ID, Nonce: nonce, Verifier: verifier,
		RedirectTo: SafeRedirect(r.URL.Query().Get("redirect")), ExpiresAt: s.now().Add(loginStateTTL),
	})
	if err != nil {
		s.log.ErrorContext(r.Context(), "store login state", "error", err)
		loginError(w, r, "internal")
		return
	}
	http.Redirect(w, r, oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("nonce", nonce)), http.StatusFound)
}

func (s *Service) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, ok := s.provider(r.PathValue("provider"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		s.log.WarnContext(ctx, "identity provider returned an error", "provider", p.cfg.ID, "error", e, "description", q.Get("error_description"))
		loginError(w, r, "provider_error")
		return
	}
	st, err := dbq.New(s.pool).TakeOIDCState(ctx, dbq.TakeOIDCStateParams{State: q.Get("state"), Provider: p.cfg.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		loginError(w, r, "expired")
		return
	}
	if err != nil {
		s.log.ErrorContext(ctx, "load login state", "error", err)
		loginError(w, r, "internal")
		return
	}
	oauth, verifier, err := p.init(ctx)
	if err != nil {
		loginError(w, r, "provider_unavailable")
		return
	}
	tok, err := oauth.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(st.Verifier))
	if err != nil {
		s.log.WarnContext(ctx, "code exchange failed", "provider", p.cfg.ID, "error", err)
		loginError(w, r, "exchange_failed")
		return
	}
	rawID, _ := tok.Extra("id_token").(string)
	idTok, err := verifier.Verify(ctx, rawID)
	if err != nil || idTok.Nonce != st.Nonce {
		s.log.WarnContext(ctx, "id token rejected", "provider", p.cfg.ID, "error", err)
		loginError(w, r, "invalid_token")
		return
	}
	l, err := p.claims(idTok)
	if err != nil {
		s.log.WarnContext(ctx, "could not read token claims", "provider", p.cfg.ID, "error", err)
		loginError(w, r, "invalid_token")
		return
	}
	s.finishLogin(w, r, l, st.RedirectTo)
}

// claims reads the identity from verified ID token claims.
func (p *provider) claims(tok *oidc.IDToken) (login, error) {
	var raw map[string]any
	if err := tok.Claims(&raw); err != nil {
		return login{}, err
	}
	return p.loginFromClaims(tok.Subject, raw), nil
}

func (p *provider) loginFromClaims(subject string, raw map[string]any) login {
	str := func(k string) string { s, _ := raw[k].(string); return s }
	email := str("email")
	if email == "" {
		// Entra often leaves out email; preferred_username or upn is the
		// sign-in address.
		for _, k := range []string{"preferred_username", "upn"} {
			if v := str(k); strings.Contains(v, "@") {
				email = v
				break
			}
		}
	}
	l := login{
		Provider:      p.cfg.ID,
		Subject:       subject,
		Email:         email,
		EmailVerified: emailVerified(raw["email_verified"], p.cfg.TrustEmail),
		Name:          str("name"),
	}
	if p.cfg.Type == "entra" {
		if raw["email_verified"] == nil {
			l.EmailVerified = entraEmailVerified(raw, p.cfg.TrustEmail)
		}
		// Entra's stable object id, rather than the pairwise sub.
		if oid := str("oid"); oid != "" {
			l.Subject = oid
		}
	}
	return l
}

// emailVerified reads the email_verified claim, which some providers send
// as the string "true". Without the claim, the email counts as verified
// only when the provider is trusted to issue addresses it manages.
func emailVerified(claim any, trust bool) bool {
	switch v := claim.(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(v, "true")
	case nil:
		return trust
	}
	return false
}

// entraEmailVerified decides whether an Entra token's email can be trusted;
// Entra sends no email_verified. The optional xms_edov claim decides when
// present. Without it, guest accounts are not trusted: their email comes
// from another organization or a personal account, and linking it to an
// existing user by address could hand that account to someone else.
func entraEmailVerified(raw map[string]any, trust bool) bool {
	switch v := raw["xms_edov"].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(v, "true") || v == "1"
	case float64:
		return v == 1
	}
	if guest, _ := raw["acct"].(float64); guest == 1 {
		return false
	}
	if idp, _ := raw["idp"].(string); idp != "" && idp != raw["iss"] {
		return false
	}
	for _, k := range []string{"upn", "preferred_username"} {
		if s, _ := raw[k].(string); strings.Contains(strings.ToUpper(s), "#EXT#") {
			return false
		}
	}
	return trust
}

// Sign-in refusals, as shown on the sign-in page.
var (
	errDisabled        = errors.New("disabled")
	errEmailUnverified = errors.New("email_unverified")
	errAccountLinked   = errors.New("account_linked")
	errNoEmail         = errors.New("no_email")
)

// finishLogin finds or creates the user for l, starts a session and
// redirects.
func (s *Service) finishLogin(w http.ResponseWriter, r *http.Request, l login, redirectTo string) {
	ctx := r.Context()
	var u dbq.User
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if u, err = s.upsertLogin(ctx, tx, l); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, r, audit.Entry{Actor: u.ID, Action: "auth.login", TargetType: "user", TargetID: u.ID.String(),
			Details: map[string]any{"method": "oidc", "provider": l.Provider}}); err != nil {
			return err
		}
		return s.startSession(ctx, tx, w, r, u)
	})
	for _, refusal := range []error{errDisabled, errEmailUnverified, errAccountLinked, errNoEmail} {
		if errors.Is(err, refusal) {
			s.log.WarnContext(ctx, "sign-in refused", "reason", refusal.Error(), "provider", l.Provider, "subject", l.Subject)
			loginError(w, r, refusal.Error())
			return
		}
	}
	if err != nil {
		s.log.ErrorContext(ctx, "sign-in failed", "provider", l.Provider, "error", err)
		loginError(w, r, "internal")
		return
	}
	http.Redirect(w, r, redirectTo, http.StatusFound)
}

// upsertLogin returns the user for an identity: the one linked to it, or,
// on its first sign-in, an existing user with the same verified email who
// has no identity at a provider yet, or a new user.
func (s *Service) upsertLogin(ctx context.Context, tx dbq.DBTX, l login) (dbq.User, error) {
	if l.Email == "" {
		return dbq.User{}, errNoEmail
	}
	q := dbq.New(tx)
	name := l.Name
	if name == "" {
		name, _, _ = strings.Cut(l.Email, "@")
	}
	u, err := q.GetUserByIdentity(ctx, dbq.GetUserByIdentityParams{Provider: l.Provider, Subject: l.Subject})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if !l.EmailVerified {
			return u, errEmailUnverified
		}
		u, err = q.GetUserByEmail(ctx, l.Email)
		if errors.Is(err, pgx.ErrNoRows) {
			u, err = q.CreateUserWithRole(ctx, dbq.CreateUserWithRoleParams{Email: l.Email, Name: name})
		} else if err == nil {
			// A user who already signs in through a provider is never taken
			// over by another one, even with the same verified email.
			linked, err := q.HasIdentity(ctx, u.ID)
			if err != nil {
				return u, err
			}
			if linked {
				return u, errAccountLinked
			}
		}
		if err != nil {
			return u, err
		}
		if err := q.LinkIdentity(ctx, dbq.LinkIdentityParams{Provider: l.Provider, Subject: l.Subject, UserID: u.ID}); err != nil {
			return u, err
		}
	case err != nil:
		return u, err
	}
	if u.DisabledAt != nil {
		return u, errDisabled
	}
	// Keep the profile in step with the provider; an unverified email never
	// replaces the stored one.
	email := u.Email
	if l.EmailVerified {
		email = l.Email
	}
	if email != u.Email || (l.Name != "" && l.Name != u.Name) {
		if l.Name == "" {
			name = u.Name
		}
		if u, err = q.UpdateUserProfile(ctx, dbq.UpdateUserProfileParams{ID: u.ID, Email: email, Name: name}); err != nil {
			return u, err
		}
	}
	return s.applyBootstrap(ctx, tx, u, l.EmailVerified)
}

// handleDevLogin signs in as any email. Registered only in dev mode.
func (s *Service) handleDevLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email string `json:"email"`
		Name  string `json:"name"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if !strings.Contains(body.Email, "@") {
		httpx.WriteInvalid(w, r, "email", "email is required")
		return
	}
	email := strings.TrimSpace(body.Email)
	s.finishLogin(w, r, login{Provider: "dev", Subject: strings.ToLower(email), Email: email, EmailVerified: true, Name: body.Name}, "/")
}

// SafeRedirect returns path if it is a path on this site, otherwise "/".
func SafeRedirect(path string) string {
	if path == "" || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.HasPrefix(path, "/\\") {
		return "/"
	}
	u, err := url.Parse(path)
	if err != nil || u.Host != "" || u.Scheme != "" {
		return "/"
	}
	return path
}

// loginError sends the browser back to the sign-in page with a reason the
// page explains.
func loginError(w http.ResponseWriter, r *http.Request, code string) {
	http.Redirect(w, r, "/login?error="+url.QueryEscape(code), http.StatusFound)
}
