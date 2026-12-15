package settings

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/clbi/tootithr/internal/config"
	"github.com/clbi/tootithr/internal/testdb"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLookup(t *testing.T) {
	for key, want := range map[string]bool{
		"TOOTITHR_SMTP_HOST":                true,
		"TOOTITHR_OIDC_ENTRA_CLIENT_SECRET": true,
		"TOOTITHR_OIDC_MY_IDP_TENANT_ID":    true,
		"TOOTITHR_OIDC__CLIENT_ID":          false,
		"TOOTITHR_DATABASE_URL":             false,
		"TOOTITHR_SECRET_KEY":               false,
		"TOOTITHR_BASE_URL":                 false,
		"TOOTITHR_BOOTSTRAP_ADMIN_EMAIL":    false,
		"TOOTITHR_OIDC_ENTRA_SOMETHING":     false,
	} {
		if _, ok := lookup(key); ok != want {
			t.Errorf("lookup(%s) = %v, want %v", key, ok, want)
		}
	}
}

func TestStore(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	e := map[string]string{"TOOTITHR_DATABASE_URL": "postgres://x", "TOOTITHR_SECRET_KEY": "test-key", "TOOTITHR_SMTP_PORT": "2525"}
	s := New(pool, env(e), nil)
	var applied []config.Config
	s.Apply = func(c config.Config) (func(), error) {
		if c.S3.Endpoint == "https://broken" {
			return nil, errors.New("cannot reach the bucket")
		}
		return func() { applied = append(applied, c) }, nil
	}
	r := httptest.NewRequest("PUT", "/api/v1/admin/settings", nil)
	update := func(m map[string]string) error { return s.Update(ctx, r, uuid.Nil, m) }

	if err := update(map[string]string{"TOOTITHR_SMTP_HOST": "smtp.example.com", "TOOTITHR_SMTP_FROM": "TootitHR <f@example.com>",
		"TOOTITHR_SMTP_PASSWORD": "hunter2"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SMTP.Host != "smtp.example.com" || cfg.SMTP.Password != "hunter2" || cfg.SMTP.Port != 2525 {
		t.Fatalf("smtp = %+v", cfg.SMTP)
	}
	if len(applied) != 1 || applied[0].SMTP.Password != "hunter2" {
		t.Fatalf("applied %d", len(applied))
	}
	var value string
	var sealed []byte
	if err := pool.QueryRow(ctx, `SELECT value, sealed FROM app_settings WHERE key = 'TOOTITHR_SMTP_PASSWORD'`).Scan(&value, &sealed); err != nil {
		t.Fatal(err)
	}
	if value != "" || len(sealed) == 0 || string(sealed) == "hunter2" {
		t.Fatalf("password stored as %q %q", value, sealed)
	}

	v, err := s.View(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if p := v.Values["TOOTITHR_SMTP_PASSWORD"]; p.Value != "" || !p.Set || p.Locked {
		t.Errorf("password view %+v", p)
	}
	if p := v.Values["TOOTITHR_SMTP_PORT"]; p.Value != "2525" || !p.Locked {
		t.Errorf("port view %+v", p)
	}
	if !v.SecretsEnabled {
		t.Error("secrets disabled")
	}

	for name, m := range map[string]map[string]string{
		"locked":     {"TOOTITHR_SMTP_PORT": "25"},
		"unknown":    {"TOOTITHR_DATABASE_URL": "postgres://y"},
		"invalid":    {"TOOTITHR_BACKUP_TARGET": "folder"},
		"no sign-in": {"TOOTITHR_LOCAL_ACCOUNTS": "false"},
		"apply":      {"TOOTITHR_S3_ENDPOINT": "https://broken"},
	} {
		if err := update(m); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if len(applied) != 1 {
		t.Fatalf("a rejected change was applied")
	}

	// An empty value removes the saved one.
	if err := update(map[string]string{"TOOTITHR_SMTP_HOST": ""}); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := s.Config(ctx); cfg.SMTP.Host != "" {
		t.Fatalf("host = %q", cfg.SMTP.Host)
	}

	// Identity providers get their fields in the view.
	if err := update(map[string]string{"TOOTITHR_OIDC_PROVIDERS": "kc", "TOOTITHR_OIDC_KC_TYPE": "keycloak",
		"TOOTITHR_OIDC_KC_ISSUER": "https://id.example.com/realms/x", "TOOTITHR_OIDC_KC_CLIENT_ID": "tootithr",
		"TOOTITHR_OIDC_KC_CLIENT_SECRET": "s3cret"}); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := s.Config(ctx); len(cfg.OIDCProviders) != 1 || cfg.OIDCProviders[0].ClientSecret != "s3cret" {
		t.Fatalf("providers = %+v", cfg.OIDCProviders)
	}
	if v, _ := s.View(ctx); !v.Values["TOOTITHR_OIDC_KC_CLIENT_SECRET"].Set || v.Values["TOOTITHR_OIDC_KC_ISSUER"].Value == "" {
		t.Fatalf("provider view %+v", v.Values)
	}

	// Without the key, secrets cannot be saved or read.
	noKey := New(pool, env(map[string]string{"TOOTITHR_DATABASE_URL": "postgres://x"}), nil)
	if err := noKey.Update(ctx, r, uuid.Nil, map[string]string{"TOOTITHR_AI_API_KEY": "k"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("saved a secret without a key: %v", err)
	}
	// The provider cannot be read without its secret: the server starts
	// with the environment alone.
	if cfg, err := noKey.Config(ctx); err != nil || len(cfg.OIDCProviders) != 0 {
		t.Fatalf("config = %+v, %v", cfg.OIDCProviders, err)
	}
}
