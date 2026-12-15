package config

import (
	"log/slog"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{"TOOTITHR_DATABASE_URL": "postgres://x"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":8080" || c.BaseURL != "http://localhost:8080" || c.DatabaseSchema != "tootithr" {
		t.Errorf("defaults = %+v", c)
	}
	if !c.MigrateOnStart || c.DevMode || c.LogFormat != "json" || c.LogLevel != slog.LevelInfo {
		t.Errorf("defaults = %+v", c)
	}
	if c.ShutdownTimeout != 15*time.Second {
		t.Errorf("shutdown timeout = %v", c.ShutdownTimeout)
	}
	if c.SecureCookies() {
		t.Error("http base URL should not give secure cookies")
	}
}

func TestLoadValues(t *testing.T) {
	c, err := Load(env(map[string]string{
		"TOOTITHR_HTTP_ADDR":        "127.0.0.1:9000",
		"TOOTITHR_BASE_URL":         "https://tootithr.example.com/",
		"TOOTITHR_DATABASE_URL":     "postgres://a",
		"TOOTITHR_DATABASE_SCHEMA":  "design_2",
		"TOOTITHR_MIGRATE_ON_START": "false",
		"TOOTITHR_LOG_LEVEL":        "debug",
		"TOOTITHR_LOG_FORMAT":       "text",
		"TOOTITHR_SHUTDOWN_TIMEOUT": "3s",
		"TOOTITHR_DEV_MODE":         "true",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != "127.0.0.1:9000" || c.BaseURL != "https://tootithr.example.com" || c.DatabaseSchema != "design_2" {
		t.Errorf("config = %+v", c)
	}
	if c.MigrateOnStart || !c.DevMode || c.LogFormat != "text" || c.LogLevel != slog.LevelDebug || c.ShutdownTimeout != 3*time.Second {
		t.Errorf("config = %+v", c)
	}
	if !c.SecureCookies() {
		t.Error("https base URL should give secure cookies")
	}
}

func TestLoadPlatformFallbacks(t *testing.T) {
	c, err := Load(env(map[string]string{"PORT": "3000", "DATABASE_URL": "postgres://fly"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":3000" || c.DatabaseURL != "postgres://fly" {
		t.Errorf("config = %+v", c)
	}
	c, err = load(env(map[string]string{"PORT": "3000", "TOOTITHR_HTTP_ADDR": ":1", "DATABASE_URL": "a", "TOOTITHR_DATABASE_URL": "b"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":1" || c.DatabaseURL != "b" {
		t.Errorf("TOOTITHR_ variables should win: %+v", c)
	}
}

func TestLoadErrors(t *testing.T) {
	cases := map[string]map[string]string{
		"TOOTITHR_DATABASE_URL":     {},
		"TOOTITHR_LOG_FORMAT":       {"TOOTITHR_LOG_FORMAT": "xml"},
		"TOOTITHR_LOG_LEVEL":        {"TOOTITHR_LOG_LEVEL": "loud"},
		"TOOTITHR_DATABASE_SCHEMA":  {"TOOTITHR_DATABASE_SCHEMA": "Bad-Name"},
		"TOOTITHR_MIGRATE_ON_START": {"TOOTITHR_MIGRATE_ON_START": "maybe"},
		"TOOTITHR_SHUTDOWN_TIMEOUT": {"TOOTITHR_SHUTDOWN_TIMEOUT": "-1s"},
		"TOOTITHR_BASE_URL":         {"TOOTITHR_BASE_URL": "tootithr.example.com"},
	}
	for want, vars := range cases {
		if want != "TOOTITHR_DATABASE_URL" {
			vars["TOOTITHR_DATABASE_URL"] = "postgres://x"
		}
		_, err := load(env(vars))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", want, err)
		}
	}
}

func TestValidIdentifier(t *testing.T) {
	for s, want := range map[string]bool{"tootithr": true, "a_1": true, "": false, "1a": false, "A": false, "a-b": false, "a.b": false} {
		if got := ValidIdentifier(s); got != want {
			t.Errorf("ValidIdentifier(%q) = %v", s, got)
		}
	}
}

func TestLoadAuth(t *testing.T) {
	base := map[string]string{"TOOTITHR_DATABASE_URL": "postgres://x"}
	c, err := Load(env(base))
	if err != nil {
		t.Fatal(err)
	}
	if !c.LocalAccounts || len(c.OIDCProviders) != 0 || c.SessionTTL != 7*24*time.Hour {
		t.Errorf("auth defaults = %+v", c)
	}

	vars := map[string]string{
		"TOOTITHR_DATABASE_URL":             "postgres://x",
		"TOOTITHR_OIDC_PROVIDERS":           "entra, kc",
		"TOOTITHR_OIDC_ENTRA_TENANT_ID":     "tid",
		"TOOTITHR_OIDC_ENTRA_CLIENT_ID":     "a",
		"TOOTITHR_OIDC_ENTRA_CLIENT_SECRET": "b",
		"TOOTITHR_OIDC_KC_TYPE":             "keycloak",
		"TOOTITHR_OIDC_KC_ISSUER":           "https://kc.example.com/realms/x/",
		"TOOTITHR_OIDC_KC_CLIENT_ID":        "c",
		"TOOTITHR_OIDC_KC_CLIENT_SECRET":    "d",
		"TOOTITHR_OIDC_KC_SCOPES":           "openid,email",
		"TOOTITHR_BOOTSTRAP_ADMIN_EMAIL":    "admin@example.com",
		"TOOTITHR_SESSION_TTL":              "8h",
	}
	c, err = Load(env(vars))
	if err != nil {
		t.Fatal(err)
	}
	if c.LocalAccounts {
		t.Error("local accounts should default to off with providers")
	}
	if len(c.OIDCProviders) != 2 {
		t.Fatalf("providers = %+v", c.OIDCProviders)
	}
	e, k := c.OIDCProviders[0], c.OIDCProviders[1]
	if e.Issuer != "https://login.microsoftonline.com/tid/v2.0" || e.Name != "Microsoft" || !e.TrustEmail {
		t.Errorf("entra = %+v", e)
	}
	if k.Issuer != "https://kc.example.com/realms/x" || k.Name != "Keycloak" || k.TrustEmail || strings.Join(k.Scopes, " ") != "openid email" {
		t.Errorf("keycloak = %+v", k)
	}
	if c.BootstrapAdminEmail != "admin@example.com" || c.SessionTTL != 8*time.Hour {
		t.Errorf("config = %+v", c)
	}

	for _, bad := range []map[string]string{
		{"TOOTITHR_OIDC_PROVIDERS": "x", "TOOTITHR_OIDC_X_TYPE": "saml"},
		{"TOOTITHR_OIDC_PROVIDERS": "generic", "TOOTITHR_OIDC_GENERIC_ISSUER": "https://a"},
		{"TOOTITHR_OIDC_PROVIDERS": "entra", "TOOTITHR_OIDC_ENTRA_CLIENT_ID": "a", "TOOTITHR_OIDC_ENTRA_CLIENT_SECRET": "b"},
		{"TOOTITHR_OIDC_PROVIDERS": "Bad-Id"},
		{"TOOTITHR_SESSION_TTL": "1s"},
		{"TOOTITHR_BOOTSTRAP_ADMIN_EMAIL": "nobody"},
	} {
		bad["TOOTITHR_DATABASE_URL"] = "postgres://x"
		if _, err := Load(env(bad)); err == nil {
			t.Errorf("%v: no error", bad)
		}
	}
}

func TestLoadS3(t *testing.T) {
	c, err := Load(env(map[string]string{"TOOTITHR_DATABASE_URL": "x", "TOOTITHR_S3_BUCKET": "b", "TOOTITHR_S3_ENDPOINT": "https://s3", "TOOTITHR_S3_ACCESS_KEY_ID": "k",
		"TOOTITHR_S3_SECRET_ACCESS_KEY": "s", "TOOTITHR_S3_PATH_STYLE": "true"}))
	if err != nil || c.S3.Bucket != "b" || !c.S3.PathStyle {
		t.Fatalf("s3: %+v %v", c, err)
	}
	c, err = Load(env(map[string]string{"TOOTITHR_DATABASE_URL": "x", "BUCKET_NAME": "tigris", "AWS_ENDPOINT_URL_S3": "https://fly.storage.tigris.dev",
		"AWS_ACCESS_KEY_ID": "k", "AWS_SECRET_ACCESS_KEY": "s"}))
	if err != nil || c.S3.Bucket != "tigris" || c.S3.Region != "auto" || c.S3.Endpoint != "https://fly.storage.tigris.dev" {
		t.Fatalf("tigris: %+v %v", c.S3, err)
	}
	if _, err := Load(env(map[string]string{"TOOTITHR_DATABASE_URL": "x", "TOOTITHR_S3_BUCKET": "b"})); err == nil {
		t.Error("bucket without endpoint and keys: no error")
	}
}

func TestLoadBackup(t *testing.T) {
	c, err := Load(env(map[string]string{"TOOTITHR_DATABASE_URL": "x"}))
	if err != nil || c.Backup.Target != "" || c.Backup.Hour != 2 || c.Backup.Keep != 7 {
		t.Fatalf("defaults: %+v %v", c.Backup, err)
	}
	c, err = Load(env(map[string]string{"TOOTITHR_DATABASE_URL": "x", "TOOTITHR_BACKUP_TARGET": "folder", "TOOTITHR_BACKUP_DIR": "/backups",
		"TOOTITHR_BACKUP_PASSPHRASE": "correct horse battery", "TOOTITHR_BACKUP_HOUR": "23", "TOOTITHR_BACKUP_KEEP": "30"}))
	if err != nil || c.Backup.Dir != "/backups" || c.Backup.Hour != 23 || c.Backup.Keep != 30 {
		t.Fatalf("folder: %+v %v", c.Backup, err)
	}
	for _, bad := range []map[string]string{
		{"TOOTITHR_BACKUP_TARGET": "folder", "TOOTITHR_BACKUP_PASSPHRASE": "correct horse battery"},
		{"TOOTITHR_BACKUP_TARGET": "folder", "TOOTITHR_BACKUP_DIR": "/b", "TOOTITHR_BACKUP_PASSPHRASE": "short"},
		{"TOOTITHR_BACKUP_TARGET": "s3", "TOOTITHR_BACKUP_PASSPHRASE": "correct horse battery"},
		{"TOOTITHR_BACKUP_TARGET": "ftp"},
		{"TOOTITHR_BACKUP_HOUR": "24"},
		{"TOOTITHR_BACKUP_KEEP": "0"},
	} {
		bad["TOOTITHR_DATABASE_URL"] = "x"
		if _, err := Load(env(bad)); err == nil {
			t.Errorf("%v: no error", bad)
		}
	}
}

func TestLoadSMTP(t *testing.T) {
	c, err := Load(env(map[string]string{"TOOTITHR_DATABASE_URL": "x"}))
	if err != nil || c.SMTP.Host != "" || c.SMTP.Port != 587 || c.SMTP.TLS != "starttls" {
		t.Fatalf("defaults: %+v %v", c.SMTP, err)
	}
	c, err = Load(env(map[string]string{"TOOTITHR_DATABASE_URL": "x", "TOOTITHR_SMTP_HOST": "mail.example.com", "TOOTITHR_SMTP_PORT": "465",
		"TOOTITHR_SMTP_TLS": "TLS", "TOOTITHR_SMTP_FROM": "TootitHR <f@example.com>", "TOOTITHR_SMTP_USERNAME": "u", "TOOTITHR_SMTP_PASSWORD": "p"}))
	if err != nil || c.SMTP.Host != "mail.example.com" || c.SMTP.Port != 465 || c.SMTP.TLS != "tls" || c.SMTP.Username != "u" {
		t.Fatalf("set: %+v %v", c.SMTP, err)
	}
	for _, bad := range []map[string]string{
		{"TOOTITHR_SMTP_HOST": "mail.example.com"},
		{"TOOTITHR_SMTP_PORT": "0"},
		{"TOOTITHR_SMTP_TLS": "ssl3"},
	} {
		bad["TOOTITHR_DATABASE_URL"] = "x"
		if _, err := Load(env(bad)); err == nil {
			t.Errorf("%v: no error", bad)
		}
	}
}
