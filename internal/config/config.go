// Package config loads TootitHR configuration from environment variables.
//
// Every variable starts with TOOTITHR_. A few platform conventions are read as
// fallbacks so the binary runs unchanged on hosts that set them: PORT
// (Fly.io, Heroku-style hosts), DATABASE_URL (Fly Postgres, Supabase
// guides) and the Tigris bucket variables of Fly.io (see loadS3).
package config

import (
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

// Config holds all runtime configuration.
type Config struct {
	// HTTPAddr is the listen address, for example ":8080".
	HTTPAddr string
	// BaseURL is the public URL of the installation, used for links and
	// OIDC redirects.
	BaseURL string
	// DatabaseURL is a PostgreSQL connection string.
	DatabaseURL string
	// DatabaseSchema is the schema that holds TootitHR's tables.
	DatabaseSchema string
	// MigrateOnStart applies pending migrations when the server starts.
	MigrateOnStart bool
	// LogLevel is debug, info, warn or error.
	LogLevel slog.Level
	// LogFormat is json or text.
	LogFormat string
	// ShutdownTimeout bounds graceful shutdown.
	ShutdownTimeout time.Duration
	// DevMode enables development helpers. Never enable it in production.
	DevMode bool

	// OIDCProviders are the configured identity providers, in display order.
	OIDCProviders []OIDCProvider
	// LocalAccounts enables email and password sign-in with accounts stored
	// in TootitHR. On by default when no OIDC provider is configured.
	LocalAccounts bool
	// BootstrapAdminEmail is always an admin. With local accounts on, the
	// server creates the account at start and logs a link to set its
	// password.
	BootstrapAdminEmail string
	// SessionTTL is how long a browser session lasts without activity.
	SessionTTL time.Duration

	// S3 configures an S3-compatible bucket; an empty bucket means none.
	S3 S3Config

	// Backup configures scheduled encrypted backups; off when Target is
	// empty.
	Backup Backup

	// SMTP sends notification email; off when Host is empty.
	SMTP SMTP
}

// SMTP configures outgoing email.
type SMTP struct {
	Host     string
	Port     int
	Username string
	Password string
	// From is the sender address, for example "TootitHR <tootithr@example.com>".
	From string
	// TLS is starttls (default), tls (implicit, usually port 465) or none.
	TLS string
}

// Backup configures scheduled encrypted backups (ADR 0004).
type Backup struct {
	// Target is where backups go: folder, s3, or empty for no scheduled
	// backups.
	Target string
	// Dir is the folder for the folder target.
	Dir string
	// Passphrase encrypts backups. Restore needs it too.
	Passphrase string
	// Hour is the hour of the day (UTC) the daily backup starts.
	Hour int
	// Keep is how many successful backups are kept.
	Keep int
}

// MinPassphrase is the shortest backup passphrase accepted.
const MinPassphrase = 16

// S3Config configures an S3-compatible bucket (AWS S3, MinIO, R2, Ceph).
type S3Config struct {
	Endpoint        string
	Region          string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	PathStyle       bool
	Prefix          string
}

// OIDCProvider configures one OpenID Connect identity provider. TootitHR uses
// the authorization code flow with PKCE.
type OIDCProvider struct {
	ID           string // short id used in URLs, e.g. "entra"
	Type         string // entra, keycloak or generic
	Name         string // shown on the sign-in page
	Issuer       string // issuer URL
	ClientID     string
	ClientSecret string
	Scopes       []string
	// TrustEmail treats the email in a token without an email_verified
	// claim as verified. Entra leaves that claim out but only issues
	// addresses its administrators manage, so it defaults to true there and
	// to false for other types. Only a verified email links a sign-in to an
	// existing user or matches the bootstrap admin.
	TrustEmail bool
}

// SecureCookies reports whether cookies should be marked Secure.
func (c Config) SecureCookies() bool { return strings.HasPrefix(c.BaseURL, "https://") }

// Load reads configuration through getenv, normally os.Getenv.
func Load(getenv func(string) string) (Config, error) {
	return load(getenv)
}

func load(getenv func(string) string) (Config, error) {
	addr := getenv("TOOTITHR_HTTP_ADDR")
	if addr == "" && getenv("PORT") != "" {
		addr = ":" + getenv("PORT")
	}
	c := Config{
		HTTPAddr:        valueOr(addr, ":8080"),
		BaseURL:         strings.TrimRight(valueOr(getenv("TOOTITHR_BASE_URL"), "http://localhost:8080"), "/"),
		DatabaseURL:     valueOr(getenv("TOOTITHR_DATABASE_URL"), getenv("DATABASE_URL")),
		DatabaseSchema:  valueOr(getenv("TOOTITHR_DATABASE_SCHEMA"), "tootithr"),
		LogFormat:       valueOr(getenv("TOOTITHR_LOG_FORMAT"), "json"),
		ShutdownTimeout: 15 * time.Second,
	}

	var err error
	if c.MigrateOnStart, err = parseBool(getenv("TOOTITHR_MIGRATE_ON_START"), true); err != nil {
		return c, fmt.Errorf("TOOTITHR_MIGRATE_ON_START: %w", err)
	}
	if c.DevMode, err = parseBool(getenv("TOOTITHR_DEV_MODE"), false); err != nil {
		return c, fmt.Errorf("TOOTITHR_DEV_MODE: %w", err)
	}
	if v := getenv("TOOTITHR_SHUTDOWN_TIMEOUT"); v != "" {
		if c.ShutdownTimeout, err = time.ParseDuration(v); err != nil || c.ShutdownTimeout <= 0 {
			return c, fmt.Errorf("TOOTITHR_SHUTDOWN_TIMEOUT must be a positive duration such as 15s")
		}
	}
	if err := c.LogLevel.UnmarshalText([]byte(valueOr(getenv("TOOTITHR_LOG_LEVEL"), "info"))); err != nil {
		return c, fmt.Errorf("TOOTITHR_LOG_LEVEL must be debug, info, warn or error")
	}

	c.SessionTTL = 7 * 24 * time.Hour
	if v := getenv("TOOTITHR_SESSION_TTL"); v != "" {
		if c.SessionTTL, err = time.ParseDuration(v); err != nil || c.SessionTTL < time.Minute {
			return c, fmt.Errorf("TOOTITHR_SESSION_TTL must be a duration of at least 1m, such as 168h")
		}
	}
	c.BootstrapAdminEmail = strings.TrimSpace(getenv("TOOTITHR_BOOTSTRAP_ADMIN_EMAIL"))
	if c.BootstrapAdminEmail != "" && !strings.Contains(c.BootstrapAdminEmail, "@") {
		return c, fmt.Errorf("TOOTITHR_BOOTSTRAP_ADMIN_EMAIL must be an email address")
	}
	if c.OIDCProviders, err = loadProviders(getenv); err != nil {
		return c, err
	}
	if c.LocalAccounts, err = parseBool(getenv("TOOTITHR_LOCAL_ACCOUNTS"), len(c.OIDCProviders) == 0); err != nil {
		return c, fmt.Errorf("TOOTITHR_LOCAL_ACCOUNTS: %w", err)
	}

	if err := loadS3(&c, getenv); err != nil {
		return c, err
	}
	if err := loadBackup(&c, getenv); err != nil {
		return c, err
	}
	if err := loadSMTP(&c, getenv); err != nil {
		return c, err
	}

	if c.DatabaseURL == "" {
		return c, fmt.Errorf("TOOTITHR_DATABASE_URL is required")
	}
	if c.LogFormat != "json" && c.LogFormat != "text" {
		return c, fmt.Errorf("TOOTITHR_LOG_FORMAT must be json or text")
	}
	if !strings.HasPrefix(c.BaseURL, "http://") && !strings.HasPrefix(c.BaseURL, "https://") {
		return c, fmt.Errorf("TOOTITHR_BASE_URL must start with http:// or https://")
	}
	if !ValidIdentifier(c.DatabaseSchema) {
		return c, fmt.Errorf("TOOTITHR_DATABASE_SCHEMA must contain only lowercase letters, digits and underscores, and start with a letter")
	}
	return c, nil
}

// ValidIdentifier reports whether s is a plain lowercase SQL identifier.
func ValidIdentifier(s string) bool {
	if s == "" || len(s) > 63 {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r == '_':
		case r >= '0' && r <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

func valueOr(v, fallback string) string {
	if v = strings.TrimSpace(v); v != "" {
		return v
	}
	return fallback
}

func parseBool(v string, fallback bool) (bool, error) {
	if strings.TrimSpace(v) == "" {
		return fallback, nil
	}
	return strconv.ParseBool(strings.TrimSpace(v))
}

// loadProviders reads TOOTITHR_OIDC_PROVIDERS, a comma-separated list of ids,
// and TOOTITHR_OIDC_<ID>_* for each: TYPE (defaults to the id), NAME, ISSUER,
// TENANT_ID (Entra), CLIENT_ID, CLIENT_SECRET, SCOPES and TRUST_EMAIL.
func loadProviders(getenv func(string) string) ([]OIDCProvider, error) {
	var out []OIDCProvider
	seen := map[string]bool{}
	for _, id := range strings.Split(getenv("TOOTITHR_OIDC_PROVIDERS"), ",") {
		id = strings.TrimSpace(strings.ToLower(id))
		if id == "" {
			continue
		}
		if !ValidIdentifier(id) || len(id) > 30 {
			return nil, fmt.Errorf("TOOTITHR_OIDC_PROVIDERS: invalid id %q (lowercase letters, digits and underscores)", id)
		}
		if seen[id] {
			return nil, fmt.Errorf("TOOTITHR_OIDC_PROVIDERS: %q is listed twice", id)
		}
		seen[id] = true
		prefix := "TOOTITHR_OIDC_" + strings.ToUpper(id) + "_"
		key := func(k string) string { return strings.TrimSpace(getenv(prefix + k)) }
		p := OIDCProvider{
			ID:           id,
			Type:         valueOr(key("TYPE"), id),
			Name:         key("NAME"),
			Issuer:       strings.TrimRight(key("ISSUER"), "/"),
			ClientID:     key("CLIENT_ID"),
			ClientSecret: key("CLIENT_SECRET"),
		}
		tenant := key("TENANT_ID")
		switch p.Type {
		case "entra":
			if p.Issuer == "" {
				if tenant == "" {
					return nil, fmt.Errorf("%sTENANT_ID or %sISSUER is required for Entra", prefix, prefix)
				}
				p.Issuer = "https://login.microsoftonline.com/" + tenant + "/v2.0"
			}
			p.Name = valueOr(p.Name, "Microsoft")
		case "keycloak":
			p.Name = valueOr(p.Name, "Keycloak")
		case "generic":
			p.Name = valueOr(p.Name, id)
		default:
			return nil, fmt.Errorf("%sTYPE must be entra, keycloak or generic", prefix)
		}
		if p.Issuer == "" || p.ClientID == "" || p.ClientSecret == "" {
			return nil, fmt.Errorf("%sISSUER, %sCLIENT_ID and %sCLIENT_SECRET are required", prefix, prefix, prefix)
		}
		if !strings.HasPrefix(p.Issuer, "https://") && !strings.HasPrefix(p.Issuer, "http://") {
			return nil, fmt.Errorf("%sISSUER must be an http or https URL", prefix)
		}
		p.Scopes = []string{"openid", "email", "profile"}
		if extra := key("SCOPES"); extra != "" {
			p.Scopes = strings.Fields(strings.ReplaceAll(extra, ",", " "))
		}
		var err error
		if p.TrustEmail, err = parseBool(key("TRUST_EMAIL"), p.Type == "entra"); err != nil {
			return nil, fmt.Errorf("%sTRUST_EMAIL: %w", prefix, err)
		}
		out = append(out, p)
	}
	return out, nil
}

// loadS3 reads TOOTITHR_S3_*. Without TOOTITHR_S3_BUCKET it falls back to
// the variables that `fly storage create` sets for a Tigris bucket
// (BUCKET_NAME, AWS_ENDPOINT_URL_S3, AWS_REGION, AWS_ACCESS_KEY_ID and
// AWS_SECRET_ACCESS_KEY).
func loadS3(c *Config, getenv func(string) string) error {
	c.S3 = S3Config{
		Endpoint:        strings.TrimSpace(getenv("TOOTITHR_S3_ENDPOINT")),
		Region:          strings.TrimSpace(getenv("TOOTITHR_S3_REGION")),
		Bucket:          strings.TrimSpace(getenv("TOOTITHR_S3_BUCKET")),
		AccessKeyID:     strings.TrimSpace(getenv("TOOTITHR_S3_ACCESS_KEY_ID")),
		SecretAccessKey: strings.TrimSpace(getenv("TOOTITHR_S3_SECRET_ACCESS_KEY")),
		Prefix:          getenv("TOOTITHR_S3_PREFIX"),
	}
	if c.S3.Bucket == "" && strings.TrimSpace(getenv("BUCKET_NAME")) != "" {
		c.S3 = S3Config{
			Endpoint:        strings.TrimSpace(getenv("AWS_ENDPOINT_URL_S3")),
			Region:          valueOr(strings.TrimSpace(getenv("AWS_REGION")), "auto"),
			Bucket:          strings.TrimSpace(getenv("BUCKET_NAME")),
			AccessKeyID:     strings.TrimSpace(getenv("AWS_ACCESS_KEY_ID")),
			SecretAccessKey: strings.TrimSpace(getenv("AWS_SECRET_ACCESS_KEY")),
			Prefix:          getenv("TOOTITHR_S3_PREFIX"),
		}
	}
	var err error
	if c.S3.PathStyle, err = parseBool(getenv("TOOTITHR_S3_PATH_STYLE"), false); err != nil {
		return fmt.Errorf("TOOTITHR_S3_PATH_STYLE: %w", err)
	}
	if c.S3.Bucket != "" && (c.S3.Endpoint == "" || c.S3.AccessKeyID == "" || c.S3.SecretAccessKey == "") {
		return fmt.Errorf("TOOTITHR_S3_BUCKET needs TOOTITHR_S3_ENDPOINT, TOOTITHR_S3_ACCESS_KEY_ID and TOOTITHR_S3_SECRET_ACCESS_KEY")
	}
	return nil
}

// loadSMTP reads TOOTITHR_SMTP_*.
func loadSMTP(c *Config, getenv func(string) string) error {
	m := SMTP{
		Host:     strings.TrimSpace(getenv("TOOTITHR_SMTP_HOST")),
		Username: getenv("TOOTITHR_SMTP_USERNAME"),
		Password: getenv("TOOTITHR_SMTP_PASSWORD"),
		From:     strings.TrimSpace(getenv("TOOTITHR_SMTP_FROM")),
		TLS:      strings.ToLower(valueOr(strings.TrimSpace(getenv("TOOTITHR_SMTP_TLS")), "starttls")),
	}
	var err error
	if m.Port, err = strconv.Atoi(valueOr(getenv("TOOTITHR_SMTP_PORT"), "587")); err != nil || m.Port < 1 || m.Port > 65535 {
		return fmt.Errorf("TOOTITHR_SMTP_PORT must be 1 to 65535")
	}
	switch m.TLS {
	case "starttls", "tls", "none":
	default:
		return fmt.Errorf("TOOTITHR_SMTP_TLS must be starttls, tls or none")
	}
	if m.Host != "" && m.From == "" {
		return fmt.Errorf("TOOTITHR_SMTP_HOST needs TOOTITHR_SMTP_FROM")
	}
	c.SMTP = m
	return nil
}

// loadBackup reads TOOTITHR_BACKUP_*.
func loadBackup(c *Config, getenv func(string) string) error {
	b := Backup{
		Target:     strings.ToLower(strings.TrimSpace(getenv("TOOTITHR_BACKUP_TARGET"))),
		Dir:        strings.TrimSpace(getenv("TOOTITHR_BACKUP_DIR")),
		Passphrase: getenv("TOOTITHR_BACKUP_PASSPHRASE"),
	}
	var err error
	if b.Hour, err = strconv.Atoi(valueOr(getenv("TOOTITHR_BACKUP_HOUR"), "2")); err != nil || b.Hour < 0 || b.Hour > 23 {
		return fmt.Errorf("TOOTITHR_BACKUP_HOUR must be 0 to 23")
	}
	if b.Keep, err = strconv.Atoi(valueOr(getenv("TOOTITHR_BACKUP_KEEP"), "7")); err != nil || b.Keep < 1 || b.Keep > 1000 {
		return fmt.Errorf("TOOTITHR_BACKUP_KEEP must be 1 to 1000")
	}
	switch b.Target {
	case "":
	case "folder":
		if b.Dir == "" {
			return fmt.Errorf("TOOTITHR_BACKUP_TARGET=folder needs TOOTITHR_BACKUP_DIR")
		}
	case "s3":
		if c.S3.Bucket == "" {
			return fmt.Errorf("TOOTITHR_BACKUP_TARGET=s3 needs TOOTITHR_S3_BUCKET")
		}
	default:
		return fmt.Errorf("TOOTITHR_BACKUP_TARGET must be folder or s3")
	}
	if b.Target != "" && len(b.Passphrase) < MinPassphrase {
		return fmt.Errorf("TOOTITHR_BACKUP_PASSPHRASE must be at least %d characters when TOOTITHR_BACKUP_TARGET is set", MinPassphrase)
	}
	c.Backup = b
	return nil
}
