// Command tootithr runs the TootitHR server.
//
//	tootithr [serve]   run the HTTP server (default)
//	tootithr migrate   apply pending database migrations and exit
//	tootithr version   print the version
//
// Configuration comes from TOOTITHR_* environment variables; see
// internal/config and the README.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/audit"
	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/buildinfo"
	"github.com/clbi/tootithr/internal/config"
	"github.com/clbi/tootithr/internal/db"
	"github.com/clbi/tootithr/internal/modules"
	"github.com/clbi/tootithr/internal/notify"
	"github.com/clbi/tootithr/internal/objstore"
	"github.com/clbi/tootithr/internal/server"
	"github.com/clbi/tootithr/internal/settings"
	"github.com/clbi/tootithr/internal/web"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr, nil)
	stop()
	os.Exit(code)
}

// run executes one command. ready, when not nil, receives the address the
// server listens on (tests use it with TOOTITHR_HTTP_ADDR=127.0.0.1:0).
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer, ready chan<- string) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "version", "-version", "--version":
		fmt.Fprintln(stdout, buildinfo.Get())
		return 0
	case "serve", "migrate", "backup":
	default:
		fmt.Fprintf(stderr, "tootithr: unknown command %q\nusage: tootithr [serve|migrate|backup|version]\n", cmd)
		return 2
	}

	cfg, err := config.Load(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "tootithr:", err)
		return 1
	}
	log := newLogger(cfg, stdout)
	slog.SetDefault(log)

	switch cmd {
	case "migrate":
		err = migrate(ctx, cfg, log)
	case "backup":
		err = backupCommand(ctx, cfg, getenv, log, args[1:], os.Stdin, stdout)
	default:
		err = serve(ctx, cfg, getenv, log, ready)
	}
	if err != nil {
		log.Error("tootithr stopped", "error", err)
		return 1
	}
	return 0
}

func migrate(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	pool, err := openDB(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool, cfg.DatabaseSchema, log); err != nil {
		return err
	}
	v, err := db.Version(ctx, pool, cfg.DatabaseSchema)
	if err != nil {
		return err
	}
	log.Info("database is up to date", "version", v)
	return nil
}

func serve(ctx context.Context, cfg config.Config, getenv func(string) string, log *slog.Logger, ready chan<- string) error {
	pool, err := openDB(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer pool.Close()

	if cfg.MigrateOnStart {
		if err := db.Migrate(ctx, pool, cfg.DatabaseSchema, log); err != nil {
			return err
		}
	} else if v, err := db.Version(ctx, pool, cfg.DatabaseSchema); err != nil {
		return err
	} else if v < db.Latest() {
		return fmt.Errorf("database is at migration %d but this build needs %d: run `tootithr migrate`", v, db.Latest())
	}

	// Settings saved in the app fill in what the environment leaves out.
	store := settings.New(pool, getenv, log)
	if cfg, err = store.Config(ctx); err != nil {
		return err
	}

	if len(cfg.OIDCProviders) == 0 && !cfg.LocalAccounts && !cfg.DevMode {
		log.Warn("no way to sign in: set TOOTITHR_OIDC_PROVIDERS or TOOTITHR_LOCAL_ACCOUNTS=true")
	}
	if link, err := auth.New(cfg, pool, log).BootstrapAdmin(ctx); err != nil {
		return fmt.Errorf("bootstrap admin: %w", err)
	} else if link != "" {
		log.Warn("the bootstrap admin has no password yet; open this one-time link within 24 hours to set it",
			"email", cfg.BootstrapAdminEmail, "link", link)
	}

	// The services that read settings are rebuilt and swapped in (an app)
	// when an admin changes settings.
	var (
		mu      sync.Mutex
		current atomic.Pointer[server.Server]
		stopBg  context.CancelFunc = func() {}
	)
	shared := shared{pool: pool, log: log, settings: store, background: ctx}
	store.Apply = func(c config.Config) (func(), error) {
		h, start, err := buildApp(c, shared)
		if err != nil {
			return nil, err
		}
		return func() {
			mu.Lock()
			defer mu.Unlock()
			stopBg()
			var bg context.Context
			bg, stopBg = context.WithCancel(ctx)
			current.Store(h)
			start(bg)
		}, nil
	}
	commit, err := store.Apply(cfg)
	if err != nil {
		return err
	}
	commit()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { current.Load().ServeHTTP(w, r) })
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
		BaseContext:       func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
	}
	ln, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return err
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	log.Info("tootithr listening", "addr", ln.Addr().String(), "base_url", cfg.BaseURL, "build", buildinfo.Get().String(), "dev_mode", cfg.DevMode)
	if ready != nil {
		ready <- ln.Addr().String()
	}

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	// Fail readiness first so a load balancer stops sending new requests,
	// then let requests in flight finish within the timeout.
	log.Info("shutting down", "timeout", cfg.ShutdownTimeout.String())
	current.Load().Drain()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("shutdown: %w", err)
	}
	log.Info("stopped")
	return nil
}

// shared is what every app uses, whatever the settings.
type shared struct {
	pool       *pgxpool.Pool
	log        *slog.Logger
	settings   *settings.Store
	background context.Context
}

// buildApp builds the HTTP handler and its services for cfg. start runs
// the app's background work until its context ends, which happens when
// changed settings swap in a new app.
func buildApp(cfg config.Config, sh shared) (*server.Server, func(context.Context), error) {
	pool, log := sh.pool, sh.log
	authSvc := auth.New(cfg, pool, log)
	handler := server.New(server.Deps{
		Log:          log,
		Ready:        pool.Ping,
		Frontend:     web.Handler(),
		Authenticate: authSvc.Middleware,
	})
	authSvc.Register(handler)
	sh.settings.Register(handler)
	audit.Register(handler, pool, log, auth.UserFrom)
	var mailer notify.Mailer
	if cfg.SMTP.Host != "" {
		mailer = notify.SMTP{Config: cfg.SMTP}
	}
	backups, err := newBackups(cfg, pool, log)
	if err != nil {
		return nil, nil, err
	}
	// A backup that is running finishes even when settings change.
	backups.Background = sh.background
	backups.Register(handler)

	mods := modules.Deps{Pool: pool, Log: log, BaseURL: cfg.BaseURL, Mailer: mailer}
	jobs := modules.Register(handler, mods)

	start := func(ctx context.Context) {
		go housekeeping(ctx, log, authSvc.Cleanup)
		go backups.Schedule(ctx)
		for _, job := range jobs {
			go job(ctx)
		}
	}
	return handler, start, nil
}

// newS3 returns the configured bucket, or nil.
func newS3(cfg config.Config) (*objstore.S3, error) {
	if cfg.S3.Bucket == "" {
		return nil, nil
	}
	return objstore.NewS3(objstore.S3Config(cfg.S3))
}

// housekeeping runs periodic cleanup until ctx ends.
func housekeeping(ctx context.Context, log *slog.Logger, tasks ...func(context.Context) error) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		for _, task := range tasks {
			if err := task(ctx); err != nil && ctx.Err() == nil {
				log.Error("housekeeping", "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// openDB connects to the database, retrying for a while so the server can
// start alongside a database that is still booting (compose, Fly machines).
func openDB(ctx context.Context, cfg config.Config, log *slog.Logger) (*pgxpool.Pool, error) {
	deadline := time.Now().Add(30 * time.Second)
	wait := 500 * time.Millisecond
	for {
		pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseSchema)
		if err == nil {
			return pool, nil
		}
		if time.Now().Add(wait).After(deadline) || ctx.Err() != nil {
			return nil, err
		}
		log.Warn("database not reachable yet; retrying", "error", err, "in", wait.String())
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		wait = min(wait*2, 5*time.Second)
	}
}

func newLogger(cfg config.Config, w io.Writer) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.LogLevel}
	if cfg.LogFormat == "text" {
		return slog.New(slog.NewTextHandler(w, opts))
	}
	return slog.New(slog.NewJSONHandler(w, opts))
}
