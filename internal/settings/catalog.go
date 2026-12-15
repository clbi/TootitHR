package settings

import "strings"

// Field is one setting, named by its environment variable.
type Field struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Help    string   `json:"help,omitempty"`
	Kind    string   `json:"kind"` // text, number, bool, select or list
	Options []string `json:"options,omitempty"`
	Default string   `json:"default,omitempty"`
	Secret  bool     `json:"secret"`
}

// Section groups fields on the settings page.
type Section struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	Description string  `json:"description,omitempty"`
	Fields      []Field `json:"fields"`
}

// Sections are the settings admins can change in the app. Settings that
// must be known before the database is reachable (the database URL, the
// listen address, the public URL, TOOTITHR_SECRET_KEY itself, the bootstrap
// admin, logging, dev mode) stay environment variables only.
var Sections = []Section{
	{ID: "email", Title: "E-post", Description: "Utgående e-post för påminnelser och inbjudningar. Lämna servern tom för att inte skicka e-post.", Fields: []Field{
		{Key: "TOOTITHR_SMTP_HOST", Label: "SMTP-server", Kind: "text", Help: "Bara värdnamnet, till exempel smtp.example.com"},
		{Key: "TOOTITHR_SMTP_PORT", Label: "Port", Kind: "number", Default: "587"},
		{Key: "TOOTITHR_SMTP_TLS", Label: "Kryptering", Kind: "select", Options: []string{"starttls", "tls", "none"}, Default: "starttls",
			Help: "tls hör oftast ihop med port 465"},
		{Key: "TOOTITHR_SMTP_USERNAME", Label: "Användarnamn", Kind: "text"},
		{Key: "TOOTITHR_SMTP_PASSWORD", Label: "Lösenord", Kind: "text", Secret: true},
		{Key: "TOOTITHR_SMTP_FROM", Label: "Avsändare", Kind: "text", Help: "Till exempel TootitHR <hr@example.com>"},
	}},
	{ID: "backup", Title: "Backup", Description: "Krypterad daglig backup av hela databasen, inklusive dokument.", Fields: []Field{
		{Key: "TOOTITHR_BACKUP_TARGET", Label: "Mål", Kind: "select", Options: []string{"", "folder", "s3"},
			Help: "Tomt stänger av schemalagd backup. s3 använder bucketen under Objektlagring."},
		{Key: "TOOTITHR_BACKUP_DIR", Label: "Mapp", Kind: "text", Help: "En mapp på servern, för målet folder"},
		{Key: "TOOTITHR_BACKUP_PASSPHRASE", Label: "Lösenfras", Kind: "text", Secret: true,
			Help: "Minst 16 tecken. Spara en kopia någon annanstans: återställning kräver den."},
		{Key: "TOOTITHR_BACKUP_HOUR", Label: "Timme (UTC)", Kind: "number", Default: "2"},
		{Key: "TOOTITHR_BACKUP_KEEP", Label: "Antal backuper att spara", Kind: "number", Default: "7"},
	}},
	{ID: "storage", Title: "Objektlagring (S3)", Description: "En S3-kompatibel bucket, till exempel för backup.", Fields: []Field{
		{Key: "TOOTITHR_S3_ENDPOINT", Label: "S3 endpoint", Kind: "text", Help: "Till exempel https://s3.eu-north-1.amazonaws.com"},
		{Key: "TOOTITHR_S3_REGION", Label: "S3 region", Kind: "text"},
		{Key: "TOOTITHR_S3_BUCKET", Label: "S3 bucket", Kind: "text"},
		{Key: "TOOTITHR_S3_ACCESS_KEY_ID", Label: "S3 access key id", Kind: "text"},
		{Key: "TOOTITHR_S3_SECRET_ACCESS_KEY", Label: "S3 secret access key", Kind: "text", Secret: true},
		{Key: "TOOTITHR_S3_PATH_STYLE", Label: "Path-style URLs", Kind: "bool", Default: "false", Help: "Behövs oftast för MinIO och Ceph"},
		{Key: "TOOTITHR_S3_PREFIX", Label: "Nyckelprefix", Kind: "text"},
	}},
	{ID: "signin", Title: "Inloggning", Description: "Hur man loggar in. TootitHR vägrar en ändring som inte lämnar något sätt att logga in.", Fields: []Field{
		{Key: "TOOTITHR_LOCAL_ACCOUNTS", Label: "E-post och lösenord", Kind: "bool", Help: "På som standard när ingen identitetsleverantör finns"},
		{Key: "TOOTITHR_SESSION_TTL", Label: "Sessionslängd", Kind: "text", Default: "168h", Help: "Hur länge en session varar utan aktivitet, till exempel 168h"},
		{Key: "TOOTITHR_OIDC_PROVIDERS", Label: "Identitetsleverantörer", Kind: "list",
			Help: "Korta id:n, kommaseparerade, till exempel entra. Varje får egna fält nedan."},
	}},
}

// ProviderFields are the fields of each identity provider; the key of one
// is TOOTITHR_OIDC_<ID>_<Key>.
var ProviderFields = []Field{
	{Key: "TYPE", Label: "Typ", Kind: "select", Options: []string{"", "entra", "keycloak", "generic"}, Help: "Tom använder id:t som typ"},
	{Key: "NAME", Label: "Namn på inloggningssidan", Kind: "text"},
	{Key: "TENANT_ID", Label: "Tenant id (Entra)", Kind: "text"},
	{Key: "ISSUER", Label: "Issuer URL", Kind: "text", Help: "Behövs inte för Entra när tenant id är satt"},
	{Key: "CLIENT_ID", Label: "Client id", Kind: "text"},
	{Key: "CLIENT_SECRET", Label: "Client secret", Kind: "text", Secret: true},
	{Key: "SCOPES", Label: "Scopes", Kind: "text", Default: "openid email profile"},
	{Key: "TRUST_EMAIL", Label: "Lita på e-post utan email_verified", Kind: "bool", Help: "På som standard för Entra"},
}

const providerPrefix = "TOOTITHR_OIDC_"

// lookup returns the field of key, or false when the app may not set it.
func lookup(key string) (Field, bool) {
	for _, s := range Sections {
		for _, f := range s.Fields {
			if f.Key == key {
				return f, true
			}
		}
	}
	if rest, ok := strings.CutPrefix(key, providerPrefix); ok {
		for _, f := range ProviderFields {
			if id, ok := strings.CutSuffix(rest, "_"+f.Key); ok && validProviderID(id) {
				f.Key = key
				return f, true
			}
		}
	}
	return Field{}, false
}

func validProviderID(id string) bool {
	if id == "" || len(id) > 30 || id[0] < 'A' || id[0] > 'Z' {
		return false
	}
	for _, r := range id {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}
