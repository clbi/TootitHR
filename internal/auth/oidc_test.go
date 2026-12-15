package auth_test

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/clbi/tootithr/internal/config"
)

// fakeIdP is a minimal OpenID provider: discovery, keys, an authorization
// endpoint that approves at once, and a token endpoint that checks PKCE.
type fakeIdP struct {
	srv    *httptest.Server
	key    *rsa.PrivateKey
	mu     sync.Mutex
	claims map[string]any // claims of the next ID token
	codes  map[string]authRequest
}

type authRequest struct{ nonce, challenge string }

func newFakeIdP(t *testing.T) *fakeIdP {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIdP{key: key, codes: map[string]authRequest{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                f.srv.URL,
			"authorization_endpoint":                f.srv.URL + "/authorize",
			"token_endpoint":                        f.srv.URL + "/token",
			"jwks_uri":                              f.srv.URL + "/keys",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
			http.Error(w, "PKCE required", 400)
			return
		}
		f.mu.Lock()
		f.codes["code1"] = authRequest{nonce: q.Get("nonce"), challenge: q.Get("code_challenge")}
		f.mu.Unlock()
		http.Redirect(w, r, q.Get("redirect_uri")+"?code=code1&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		req, ok := f.codes[r.PostForm.Get("code")]
		delete(f.codes, r.PostForm.Get("code"))
		claims := map[string]any{"iss": f.srv.URL, "aud": "client", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nonce": req.nonce}
		for k, v := range f.claims {
			claims[k] = v
		}
		f.mu.Unlock()
		if !ok || r.PostForm.Get("code_verifier") == "" {
			http.Error(w, `{"error":"invalid_grant"}`, 400)
			return
		}
		signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: "k1"}}, nil)
		payload, _ := json.Marshal(claims)
		jws, _ := signer.Sign(payload)
		idToken, _ := jws.CompactSerialize()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "id_token": idToken, "expires_in": 3600})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeIdP) setClaims(c map[string]any) {
	f.mu.Lock()
	f.claims = c
	f.mu.Unlock()
}

// signIn runs the browser side of the code flow and returns where the
// callback redirected to.
func (c *client) signIn(t *testing.T, provider, redirect string) string {
	t.Helper()
	loc := c.a.srv.URL + "/auth/login/" + provider + "?redirect=" + url.QueryEscape(redirect)
	for range 4 {
		res, err := c.http.Get(loc)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusFound {
			t.Fatalf("GET %s: %d", loc, res.StatusCode)
		}
		next := res.Header.Get("Location")
		if !strings.HasPrefix(next, "http") {
			return next // back on our site: the final redirect
		}
		loc = next
	}
	t.Fatal("too many redirects")
	return ""
}

func TestOIDCSignIn(t *testing.T) {
	idp := newFakeIdP(t)
	a := newApp(t, config.Config{
		BootstrapAdminEmail: "boss@example.com",
		OIDCProviders: []config.OIDCProvider{{
			ID: "kc", Type: "keycloak", Name: "Keycloak", Issuer: idp.srv.URL, ClientID: "client", ClientSecret: "secret",
			Scopes: []string{"openid", "email"},
		}},
	})

	// First sign-in creates the user; the bootstrap email makes them admin.
	idp.setClaims(map[string]any{"sub": "s1", "email": "boss@example.com", "email_verified": true, "name": "Boss"})
	c := a.client()
	if got := c.signIn(t, "kc", "/file/123"); got != "/file/123" {
		t.Fatalf("redirect = %q", got)
	}
	code, me := c.do("GET", "/api/v1/me", nil)
	if code != 200 || me["email"] != "boss@example.com" || me["admin"] != true || me["name"] != "Boss" {
		t.Fatalf("/me: %d %v", code, me)
	}

	// The same identity again finds the same user and follows a new name.
	idp.setClaims(map[string]any{"sub": "s1", "email": "boss@example.com", "email_verified": true, "name": "The Boss"})
	c2 := a.client()
	if got := c2.signIn(t, "kc", "https://evil.example/"); got != "/" {
		t.Fatalf("unsafe redirect kept: %q", got)
	}
	if _, me2 := c2.do("GET", "/api/v1/me", nil); me2["id"] != me["id"] || me2["name"] != "The Boss" {
		t.Fatalf("second sign-in: %v", me2)
	}

	// An unverified email is refused for a new identity.
	idp.setClaims(map[string]any{"sub": "s2", "email": "new@example.com", "email_verified": false})
	if got := a.client().signIn(t, "kc", "/"); got != "/login?error=email_unverified" {
		t.Fatalf("unverified: %q", got)
	}
	// Another identity with the linked user's email cannot take it over.
	idp.setClaims(map[string]any{"sub": "s3", "email": "boss@example.com", "email_verified": true})
	if got := a.client().signIn(t, "kc", "/"); got != "/login?error=account_linked" {
		t.Fatalf("takeover: %q", got)
	}

	// A callback with a state that was never issued fails.
	res, err := c.http.Get(a.srv.URL + "/auth/callback/kc?code=x&state=forged")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.Header.Get("Location") != "/login?error=expired" {
		t.Fatalf("forged state: %q", res.Header.Get("Location"))
	}

	if code, cfg := c.do("GET", "/api/v1/auth/config", nil); code != 200 || cfg["localAccounts"] != false {
		t.Fatalf("config: %v", cfg)
	} else if p := cfg["providers"].([]any)[0].(map[string]any); p["loginUrl"] != "/auth/login/kc" {
		t.Fatalf("providers: %v", cfg["providers"])
	}
}
