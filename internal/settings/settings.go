// Package settings keeps the installation settings that admins change in
// the app (F-11): email, the AI assistant and MCP, backups, storage and
// sign-in. Each setting is named by its environment variable and saved in
// the app_settings table; secrets are encrypted with TOOTITHR_SECRET_KEY. An
// environment variable that is set wins and locks its setting, so an
// installation configured with variables behaves as before.
//
// Because settings carry their variable names, package config validates
// them: Config builds a getenv that falls back to the saved values and
// calls config.Load.
package settings

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/audit"
	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/config"
	"github.com/clbi/tootithr/internal/httpx"
	"github.com/clbi/tootithr/internal/secretbox"
)

// Apply prepares the server for cfg, such as by building the services
// that read it. It returns commit, which puts them in effect, or an error
// that explains why cfg cannot work; then nothing changes.
type Apply func(cfg config.Config) (commit func(), err error)

// Store reads and saves settings.
type Store struct {
	pool   *pgxpool.Pool
	getenv func(string) string
	box    secretbox.Box
	log    *slog.Logger
	// Apply puts saved changes in effect; nil saves them only.
	Apply Apply

	mu sync.Mutex // serializes updates
}

// New returns the store. getenv is normally os.Getenv.
func New(pool *pgxpool.Pool, getenv func(string) string, log *slog.Logger) *Store {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Store{pool: pool, getenv: getenv, box: secretbox.New(strings.TrimSpace(getenv("TOOTITHR_SECRET_KEY"))), log: log}
}

// ErrInvalid wraps errors whose message is safe to show an admin.
var ErrInvalid = errors.New("invalid settings")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, a...)...)
}

// Locked reports whether the environment sets key.
func (s *Store) Locked(key string) bool { return strings.TrimSpace(s.getenv(key)) != "" }

// saved is the stored value of a setting.
type saved struct {
	value  string
	sealed []byte
}

func (s *Store) read(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}) (map[string]saved, error) {
	rows, err := q.Query(ctx, `SELECT key, value, sealed FROM app_settings`)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
		return map[string]saved{}, nil // not migrated yet, as before a restore
	}
	if err != nil {
		return nil, err
	}
	out := map[string]saved{}
	for rows.Next() {
		var k string
		var v saved
		if err := rows.Scan(&k, &v.value, &v.sealed); err != nil {
			rows.Close()
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// plain decrypts the saved values. A secret that cannot be decrypted (such
// as after TOOTITHR_SECRET_KEY changed) is left out and logged.
func (s *Store) plain(st map[string]saved) map[string]string {
	out := make(map[string]string, len(st))
	for k, v := range st {
		if _, ok := lookup(k); !ok {
			continue // no longer a setting the app may set
		}
		if v.sealed == nil {
			out[k] = v.value
			continue
		}
		p, err := s.box.Open(v.sealed, []byte(k))
		if err != nil {
			s.log.Warn("could not decrypt a saved setting; save it again", "setting", k, "error", err)
			continue
		}
		out[k] = string(p)
	}
	return out
}

// getenv returns the environment, falling back to values for settings the
// app may set.
func (s *Store) merged(values map[string]string) func(string) string {
	return func(k string) string {
		if v := s.getenv(k); strings.TrimSpace(v) != "" {
			return v
		}
		if _, ok := lookup(k); ok {
			return values[k]
		}
		return ""
	}
}

// Config returns the configuration in effect: the environment with the
// saved settings filled in. When those do not make a valid configuration
// it logs why and returns the environment's.
func (s *Store) Config(ctx context.Context) (config.Config, error) {
	st, err := s.read(ctx, s.pool)
	if err != nil {
		return config.Config{}, fmt.Errorf("read settings: %w", err)
	}
	cfg, err := config.Load(s.merged(s.plain(st)))
	if err != nil {
		// Such as a secret that TOOTITHR_SECRET_KEY no longer opens. Start with
		// the environment alone, so an admin can sign in and fix it.
		s.log.Error("the settings saved in the app are not valid; using the environment only until they are fixed", "error", err)
		return config.Load(s.getenv)
	}
	return cfg, nil
}

// Value is a setting as the settings page shows it.
type Value struct {
	Value  string `json:"value"`
	Set    bool   `json:"set"`
	Locked bool   `json:"locked"`
}

// View is the settings page.
type View struct {
	SecretsEnabled bool             `json:"secretsEnabled"`
	Sections       []Section        `json:"sections"`
	ProviderFields []Field          `json:"providerFields"`
	Values         map[string]Value `json:"values"`
}

// View returns every setting with its value; secrets only say whether
// they are set.
func (s *Store) View(ctx context.Context) (View, error) {
	st, err := s.read(ctx, s.pool)
	if err != nil {
		return View{}, err
	}
	values := s.plain(st)
	v := View{SecretsEnabled: s.box.Enabled(), Sections: Sections, ProviderFields: ProviderFields, Values: map[string]Value{}}
	keys := []string{}
	for _, sec := range Sections {
		for _, f := range sec.Fields {
			keys = append(keys, f.Key)
		}
	}
	get := s.merged(values)
	for _, id := range strings.Split(get("TOOTITHR_OIDC_PROVIDERS"), ",") {
		if id = strings.ToUpper(strings.TrimSpace(id)); validProviderID(id) {
			for _, f := range ProviderFields {
				keys = append(keys, providerPrefix+id+"_"+f.Key)
			}
		}
	}
	for _, k := range keys {
		f, _ := lookup(k)
		val := get(k)
		out := Value{Set: strings.TrimSpace(val) != "", Locked: s.Locked(k)}
		if !f.Secret {
			out.Value = val
		}
		v.Values[k] = out
	}
	return v, nil
}

// Update saves changes (an empty value removes a saved one), after
// checking that the resulting configuration is valid and that Apply
// accepts it, and then puts it in effect.
func (s *Store) Update(ctx context.Context, r *http.Request, actor uuid.UUID, changes map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make([]string, 0, len(changes))
	for k := range changes {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		f, ok := lookup(k)
		switch {
		case !ok:
			return invalid("%s cannot be set in the app", k)
		case s.Locked(k):
			return invalid("%s is set by an environment variable on the server; change it there", k)
		case f.Secret && changes[k] != "" && !s.box.Enabled():
			return invalid("set TOOTITHR_SECRET_KEY on the server to save passwords and keys")
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	{
		// Only one admin at a time; other replicas see the change at start.
		if _, err := tx.Exec(ctx, `LOCK TABLE app_settings IN EXCLUSIVE MODE`); err != nil {
			return err
		}
		st, err := s.read(ctx, tx)
		if err != nil {
			return err
		}
		values := s.plain(st)
		for _, k := range keys {
			if changes[k] == "" {
				delete(values, k)
			} else {
				values[k] = changes[k]
			}
		}
		cfg, err := config.Load(s.merged(values))
		if err != nil {
			return invalid("%s", err.Error())
		}
		if !cfg.LocalAccounts && len(cfg.OIDCProviders) == 0 {
			return invalid("turning email and password sign-in off needs an identity provider, or nobody can sign in")
		}
		var commit func()
		if s.Apply != nil {
			if commit, err = s.Apply(cfg); err != nil {
				return invalid("%s", err.Error())
			}
		}
		var changed []string
		for _, k := range keys {
			f, _ := lookup(k)
			if changes[k] == "" {
				if _, ok := st[k]; ok {
					if _, err := tx.Exec(ctx, `DELETE FROM app_settings WHERE key = $1`, k); err != nil {
						return err
					}
					changed = append(changed, k)
				}
				continue
			}
			var value string
			var sealed []byte
			if f.Secret {
				if sealed, err = s.box.Seal([]byte(changes[k]), []byte(k)); err != nil {
					return err
				}
			} else {
				value = changes[k]
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO app_settings (key, value, sealed, updated_by) VALUES ($1, $2, $3, NULLIF($4, '00000000-0000-0000-0000-000000000000')::uuid)
				ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, sealed = EXCLUDED.sealed,
					updated_by = EXCLUDED.updated_by, updated_at = now()`, k, value, sealed, actor.String()); err != nil {
				return err
			}
			changed = append(changed, k)
		}
		if len(changed) > 0 {
			// Names only: values may be secrets.
			if err := audit.Record(ctx, tx, r, audit.Entry{Actor: actor, Action: "settings.update", TargetType: "settings",
				TargetID: "installation", Details: map[string]any{"keys": changed}}); err != nil {
				return err
			}
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		if commit != nil {
			commit()
		}
		s.log.InfoContext(ctx, "settings changed", "keys", changed)
		return nil
	}
}

// Router registers API routes (the server).
type Router interface {
	HandleAPI(pattern string, h http.HandlerFunc)
}

// Register adds the settings API.
func (s *Store) Register(r Router) {
	r.HandleAPI("GET /api/v1/admin/settings", s.handleGet)
	r.HandleAPI("PUT /api/v1/admin/settings", s.handlePut)
}

func (s *Store) handleGet(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.RequireAdmin(w, r); !ok {
		return
	}
	v, err := s.View(r.Context())
	if err != nil {
		s.log.ErrorContext(r.Context(), "read settings", "error", err)
		httpx.WriteInternal(w, r)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

func (s *Store) handlePut(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.RequireAdmin(w, r)
	if !ok {
		return
	}
	var body struct {
		Values map[string]string `json:"values"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if err := s.Update(r.Context(), r, p.User.ID, body.Values); err != nil {
		if errors.Is(err, ErrInvalid) {
			httpx.WriteInvalid(w, r, "values", strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": "))
			return
		}
		s.log.ErrorContext(r.Context(), "save settings", "error", err)
		httpx.WriteInternal(w, r)
		return
	}
	s.handleGet(w, r)
}
