package auth_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/config"
	"github.com/clbi/tootithr/internal/server"
	"github.com/clbi/tootithr/internal/testdb"
)

// app is a running server with the auth service against a test database.
type app struct {
	t   *testing.T
	srv *httptest.Server
	svc *auth.Service
}

func newApp(t *testing.T, cfg config.Config) *app {
	t.Helper()
	pool := testdb.New(t)
	log := slog.New(slog.DiscardHandler)
	a := &app{t: t}
	var h http.Handler
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	t.Cleanup(a.srv.Close)
	cfg.BaseURL = a.srv.URL
	if cfg.SessionTTL == 0 {
		cfg.SessionTTL = 24 * time.Hour
	}
	a.svc = auth.New(cfg, pool, log)
	s := server.New(server.Deps{Log: log, Authenticate: a.svc.Middleware})
	a.svc.Register(s)
	h = s
	return a
}

// client is a browser: it keeps cookies and sends the CSRF header unless
// told not to.
type client struct {
	a      *app
	http   *http.Client
	noCSRF bool
}

func (a *app) client() *client {
	jar, _ := cookiejar.New(nil)
	return &client{a: a, http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (c *client) do(method, path string, body any) (int, map[string]any) {
	c.a.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, c.a.srv.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if !c.noCSRF {
		req.Header.Set(auth.CSRFHeader, "1")
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.a.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	raw, _ := io.ReadAll(res.Body)
	if len(raw) > 0 && raw[0] == '{' {
		_ = json.Unmarshal(raw, &out)
	}
	return res.StatusCode, out
}

func errCode(body map[string]any) string {
	e, _ := body["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

func tokenFrom(t *testing.T, link string) string {
	t.Helper()
	_, token, ok := strings.Cut(link, "#token=")
	if !ok {
		t.Fatalf("no token in link %q", link)
	}
	return token
}

const password = "correct horse battery"

func TestLocalAccountFlow(t *testing.T) {
	a := newApp(t, config.Config{LocalAccounts: true, BootstrapAdminEmail: "Admin@Example.com"})
	ctx := context.Background()

	link, err := a.svc.BootstrapAdmin(ctx)
	if err != nil || link == "" {
		t.Fatalf("bootstrap: %q %v", link, err)
	}
	if again, err := a.svc.BootstrapAdmin(ctx); err != nil || again == "" || again == link {
		t.Fatalf("bootstrap again should issue a new link: %q %v", again, err)
	} else {
		link = again
	}

	admin := a.client()
	if code, _ := admin.do("GET", "/api/v1/me", nil); code != 401 {
		t.Fatalf("anonymous /me: %d", code)
	}
	if code, body := admin.do("POST", "/api/v1/auth/password", map[string]string{"token": tokenFrom(t, link), "password": "short"}); code != 400 || errCode(body) != "invalid" {
		t.Fatalf("short password: %d %v", code, body)
	}
	// The refused attempt rolled back, so the token still works.
	code, body := admin.do("POST", "/api/v1/auth/password", map[string]string{"token": tokenFrom(t, link), "password": password})
	if code != 200 || body["admin"] != true || body["email"] != "Admin@Example.com" {
		t.Fatalf("set password: %d %v", code, body)
	}
	if code, _ := admin.do("POST", "/api/v1/auth/password", map[string]string{"token": tokenFrom(t, link), "password": password}); code != 400 {
		t.Fatalf("token reused: %d", code)
	}
	if code, body := admin.do("GET", "/api/v1/me", nil); code != 200 || body["admin"] != true {
		t.Fatalf("/me: %d %v", code, body)
	}

	// CSRF: a state-changing request with the cookie but no header fails.
	admin.noCSRF = true
	if code, body := admin.do("POST", "/api/v1/auth/logout", nil); code != 403 || errCode(body) != "csrf" {
		t.Fatalf("logout without CSRF header: %d %v", code, body)
	}
	admin.noCSRF = false

	// Invite a member; only admins may.
	code, body = admin.do("POST", "/api/v1/users", map[string]any{"email": "ada@example.com", "name": "Ada"})
	if code != 201 {
		t.Fatalf("invite: %d %v", code, body)
	}
	if code, _ := admin.do("POST", "/api/v1/users", map[string]any{"email": "ADA@example.com"}); code != 409 {
		t.Fatalf("duplicate invite: %d", code)
	}
	if code, _ := admin.do("POST", "/api/v1/users", map[string]any{"email": "not an email"}); code != 400 {
		t.Fatalf("bad email: %d", code)
	}
	ada := a.client()
	if code, body := ada.do("POST", "/api/v1/auth/password", map[string]string{"token": tokenFrom(t, body["setupUrl"].(string)), "password": password}); code != 200 || body["admin"] != false {
		t.Fatalf("ada sets password: %d %v", code, body)
	}
	if code, _ := ada.do("POST", "/api/v1/users", map[string]any{"email": "eve@example.com"}); code != 403 {
		t.Fatalf("member invites: %d", code)
	}
	if code, _ := ada.do("GET", "/api/v1/users?q=ada", nil); code != 200 {
		t.Fatalf("list users: %d", code)
	}

	// Sign in on a second browser, change the password on the first: the
	// second session ends, the first stays.
	other := a.client()
	if code, body := other.do("POST", "/api/v1/auth/login", map[string]string{"email": "ada@EXAMPLE.com", "password": password}); code != 200 || body["name"] != "Ada" {
		t.Fatalf("login: %d %v", code, body)
	}
	if code, body := ada.do("PUT", "/api/v1/auth/password", map[string]string{"currentPassword": "wrong", "newPassword": password + "!"}); code != 400 || errCode(body) != "invalid" {
		t.Fatalf("change with wrong password: %d %v", code, body)
	}
	if code, _ := ada.do("PUT", "/api/v1/auth/password", map[string]string{"currentPassword": password, "newPassword": password + "!"}); code != 204 {
		t.Fatalf("change password: %d", code)
	}
	if code, _ := other.do("GET", "/api/v1/me", nil); code != 401 {
		t.Fatalf("other session after password change: %d", code)
	}
	if code, _ := ada.do("GET", "/api/v1/me", nil); code != 200 {
		t.Fatalf("own session after password change: %d", code)
	}

	if code, _ := ada.do("POST", "/api/v1/auth/logout", nil); code != 204 {
		t.Fatalf("logout: %d", code)
	}
	if code, _ := ada.do("GET", "/api/v1/me", nil); code != 401 {
		t.Fatalf("/me after logout: %d", code)
	}
}

func TestResetAndRemoveUsers(t *testing.T) {
	a := newApp(t, config.Config{LocalAccounts: true, BootstrapAdminEmail: "admin@example.com"})
	link, err := a.svc.BootstrapAdmin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	admin := a.client()
	code, me := admin.do("POST", "/api/v1/auth/password", map[string]string{"token": tokenFrom(t, link), "password": password})
	if code != 200 {
		t.Fatalf("admin password: %d", code)
	}
	code, inv := admin.do("POST", "/api/v1/users", map[string]any{"email": "ada@example.com", "name": "Ada"})
	if code != 201 {
		t.Fatalf("invite: %d %v", code, inv)
	}
	adaID := inv["user"].(map[string]any)["id"].(string)
	ada := a.client()
	if code, _ := ada.do("POST", "/api/v1/auth/password", map[string]string{"token": tokenFrom(t, inv["setupUrl"].(string)), "password": password}); code != 200 {
		t.Fatalf("ada sets password: %d", code)
	}

	// Reset: only admins; the new link sets a new password.
	if code, _ := ada.do("POST", "/api/v1/users/"+adaID+"/password-reset", nil); code != 403 {
		t.Fatalf("member resets: %d", code)
	}
	if code, _ := admin.do("POST", "/api/v1/users/00000000-0000-0000-0000-000000000000/password-reset", nil); code != 404 {
		t.Fatalf("reset unknown: %d", code)
	}
	code, reset := admin.do("POST", "/api/v1/users/"+adaID+"/password-reset", nil)
	if code != 201 || reset["setupUrl"] == nil {
		t.Fatalf("reset: %d %v", code, reset)
	}
	fresh := a.client()
	if code, _ := fresh.do("POST", "/api/v1/auth/password", map[string]string{"token": tokenFrom(t, reset["setupUrl"].(string)), "password": password + "2"}); code != 200 {
		t.Fatalf("set password from reset link: %d", code)
	}

	// Admin role: only admins change it, not on themselves.
	if code, _ := fresh.do("PATCH", "/api/v1/users/"+adaID, map[string]any{"admin": true}); code != 403 {
		t.Fatalf("member makes admin: %d", code)
	}
	if code, _ := admin.do("PATCH", "/api/v1/users/"+me["id"].(string), map[string]any{"admin": false}); code != 400 {
		t.Fatalf("admin away from self: %d", code)
	}
	if code, body := admin.do("PATCH", "/api/v1/users/"+adaID, map[string]any{"admin": true}); code != 200 || body["admin"] != true {
		t.Fatalf("make admin: %d %v", code, body)
	}
	if code, body := fresh.do("GET", "/api/v1/me", nil); code != 200 || body["admin"] != true {
		t.Fatalf("ada is admin: %d %v", code, body)
	}
	if code, body := admin.do("PATCH", "/api/v1/users/"+adaID, map[string]any{"admin": false}); code != 200 || body["admin"] != false {
		t.Fatalf("take admin: %d %v", code, body)
	}

	// Remove: not yourself, not by members; the person is signed out and
	// cannot sign in; inviting again brings them back with a new password.
	if code, _ := admin.do("DELETE", "/api/v1/users/"+me["id"].(string), nil); code != 400 {
		t.Fatalf("remove self: %d", code)
	}
	if code, _ := fresh.do("DELETE", "/api/v1/users/"+me["id"].(string), nil); code != 403 {
		t.Fatalf("member removes: %d", code)
	}
	if code, _ := admin.do("DELETE", "/api/v1/users/"+adaID, nil); code != 204 {
		t.Fatalf("remove: %d", code)
	}
	if code, _ := fresh.do("GET", "/api/v1/me", nil); code != 401 {
		t.Fatalf("removed user still signed in: %d", code)
	}
	if code, _ := a.client().do("POST", "/api/v1/auth/login", map[string]string{"email": "ada@example.com", "password": password + "2"}); code == 200 {
		t.Fatal("removed user signed in")
	}
	if code, _ := admin.do("DELETE", "/api/v1/users/"+adaID, nil); code != 404 {
		t.Fatalf("remove twice: %d", code)
	}
	code, inv = admin.do("POST", "/api/v1/users", map[string]any{"email": "Ada@example.com"})
	if code != 201 || inv["user"].(map[string]any)["id"] != adaID || inv["user"].(map[string]any)["name"] != "Ada" {
		t.Fatalf("invite again: %d %v", code, inv)
	}
	if code, _ := a.client().do("POST", "/api/v1/auth/login", map[string]string{"email": "ada@example.com", "password": password + "2"}); code == 200 {
		t.Fatal("old password works after coming back")
	}
	back := a.client()
	if code, _ := back.do("POST", "/api/v1/auth/password", map[string]string{"token": tokenFrom(t, inv["setupUrl"].(string)), "password": password}); code != 200 {
		t.Fatalf("back sets password: %d", code)
	}
}

func TestLoginRateLimit(t *testing.T) {
	a := newApp(t, config.Config{LocalAccounts: true})
	c := a.client()
	for i := range 10 {
		if code, body := c.do("POST", "/api/v1/auth/login", map[string]string{"email": "who@example.com", "password": "nope"}); code != 401 {
			t.Fatalf("attempt %d: %d %v", i, code, body)
		}
	}
	if code, body := c.do("POST", "/api/v1/auth/login", map[string]string{"email": "who@example.com", "password": "nope"}); code != 429 || errCode(body) != "rate_limited" {
		t.Fatalf("after 10 failures: %d %v", code, body)
	}
}

func TestLoginNeedsJSONAndLocalAccounts(t *testing.T) {
	a := newApp(t, config.Config{LocalAccounts: true})
	res, err := http.PostForm(a.srv.URL+"/api/v1/auth/login", url.Values{"email": {"a@b.c"}, "password": {"x"}})
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("form login: %d", res.StatusCode)
	}

	off := newApp(t, config.Config{})
	c := off.client()
	if code, _ := c.do("POST", "/api/v1/auth/login", map[string]string{"email": "a@b.c", "password": "x"}); code != 404 {
		t.Fatalf("login with local accounts off: %d", code)
	}
	if code, body := c.do("GET", "/api/v1/auth/config", nil); code != 200 || body["localAccounts"] != false {
		t.Fatalf("config: %d %v", code, body)
	}
}

func TestPasswords(t *testing.T) {
	h := auth.HashPassword(password)
	if !strings.HasPrefix(h, "$argon2id$") || !auth.VerifyPassword(h, password) || auth.VerifyPassword(h, password+"x") {
		t.Fatalf("hash %q", h)
	}
	if auth.VerifyPassword("$argon2id$v=19$m=999999999,t=1,p=1$AAAA$AAAA", "x") {
		t.Fatal("costly hash accepted")
	}
	for pw, ok := range map[string]bool{password: true, "short": false, "            ": false, "me@example.com": false} {
		if err := auth.ValidatePassword(pw, "me@example.com"); (err == nil) != ok {
			t.Errorf("ValidatePassword(%q) = %v", pw, err)
		}
	}
}

func TestSafeRedirect(t *testing.T) {
	for in, want := range map[string]string{
		"/file/1?x=2": "/file/1?x=2", "": "/", "https://evil.example": "/", "//evil.example": "/", "/\\evil.example": "/", "file": "/",
	} {
		if got := auth.SafeRedirect(in); got != want {
			t.Errorf("SafeRedirect(%q) = %q", in, got)
		}
	}
}
