// Package db opens the PostgreSQL pool and applies migrations.
//
// Migrations are goose SQL files embedded in the binary. Queries are written
// in queries/ and compiled to Go by sqlc into the dbq package (run
// `make sqlc`). All tables live in one schema (tootithr by default), set as the
// search_path of every connection, so SQL never names the schema.
package db

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

// migrationLockID is the advisory lock key held while migrating, so only
// one replica migrates at a time.
const migrationLockID int64 = 0x666964_6d61 // "tootithr"

//go:embed migrations/*.sql
var migrations embed.FS

// Open connects to PostgreSQL with every connection's search_path set to
// schema. The URL may carry pgx options such as
// default_query_exec_mode=simple_protocol for transaction poolers.
func Open(ctx context.Context, url, schema string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.ConnConfig.RuntimeParams["application_name"] = "tootithr"
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return pool, nil
}

// Latest is the newest migration this build has.
func Latest() int64 {
	entries, _ := migrations.ReadDir("migrations")
	var latest int64
	for _, e := range entries {
		num, _, _ := strings.Cut(e.Name(), "_")
		if n, err := strconv.ParseInt(num, 10, 64); err == nil && n > latest {
			latest = n
		}
	}
	return latest
}

// Version is the migration the database is at, 0 for an empty one.
func Version(ctx context.Context, pool *pgxpool.Pool, schema string) (int64, error) {
	table := pgx.Identifier{schema, "goose_db_version"}.Sanitize()
	var exists bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists); err != nil {
		return 0, err
	}
	if !exists {
		return 0, nil
	}
	var v int64
	err := pool.QueryRow(ctx, `SELECT coalesce(max(version_id), 0) FROM `+table+` WHERE is_applied`).Scan(&v)
	return v, err
}

// Migrate creates the schema if needed and applies all pending migrations.
//
// Modules number their migrations in their own ranges and are merged in
// any order (docs/plan.md), so a migration with a lower number than the
// newest applied one is applied too instead of being an error.
func Migrate(ctx context.Context, pool *pgxpool.Pool, schema string, log *slog.Logger) error {
	return withGoose(ctx, pool, schema, log, func(sqlDB *sql.DB) error {
		return goose.UpContext(ctx, sqlDB, "migrations", goose.WithAllowMissing())
	})
}

// MigrateTo applies the migrations up to and including version.
func MigrateTo(ctx context.Context, pool *pgxpool.Pool, schema string, version int64, log *slog.Logger) error {
	return withGoose(ctx, pool, schema, log, func(sqlDB *sql.DB) error {
		return goose.UpToContext(ctx, sqlDB, "migrations", version, goose.WithAllowMissing())
	})
}

// MigrateDownTo rolls the schema back to version with the migrations' down
// steps. Data in the rolled-back tables is lost.
func MigrateDownTo(ctx context.Context, pool *pgxpool.Pool, schema string, version int64, log *slog.Logger) error {
	return withGoose(ctx, pool, schema, log, func(sqlDB *sql.DB) error {
		return goose.DownToContext(ctx, sqlDB, "migrations", version)
	})
}

// withGoose runs fn with goose set up for schema, holding the migration
// lock. The lock is a session advisory lock, so migrations need a direct or
// session-mode connection, not a transaction pooler.
func withGoose(ctx context.Context, pool *pgxpool.Pool, schema string, log *slog.Logger, fn func(*sql.DB) error) error {
	if _, err := pool.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+pgx.Identifier{schema}.Sanitize()); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire connection: %w", err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLockID); err != nil {
		return fmt.Errorf("take migration lock: %w", err)
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", migrationLockID)
	}()

	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()

	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	// goose keeps its settings in package globals; the lock above also
	// keeps two migrations in one process from racing on them.
	goose.SetBaseFS(migrations)
	goose.SetLogger(gooseLogger{log})
	goose.SetTableName(schema + ".goose_db_version")
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	if err := fn(sqlDB); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

// WithTx runs fn in a transaction. The transaction is committed when fn
// returns nil and rolled back otherwise.
func WithTx(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) (err error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() {
		if err != nil {
			if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
				err = errors.Join(err, rbErr)
			}
		}
	}()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type gooseLogger struct{ log *slog.Logger }

func (l gooseLogger) Fatalf(format string, v ...any) { l.log.Error(fmt.Sprintf(format, v...)) }
func (l gooseLogger) Printf(format string, v ...any) {
	l.log.Info(strings.TrimSpace(fmt.Sprintf(format, v...)))
}
