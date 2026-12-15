package backup

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/audit"
	"github.com/clbi/tootithr/internal/db"
)

// AssetWriter puts an asset's content back in its backend (as
// assets.Stores.Write does). It returns an error for a backend that is
// not configured.
type AssetWriter func(ctx context.Context, tx pgx.Tx, backend, hash string, data []byte) error

// RestoreOptions control RestoreDatabase.
type RestoreOptions struct {
	// Schema is the database schema TootitHR uses.
	Schema     string
	Passphrase string
	// Replace allows restoring over a database that has data. Everything
	// in it is replaced.
	Replace bool
	// FilesToDB keeps every restored asset in the database, instead of in
	// the backend its row names.
	FilesToDB bool
	// Assets puts assets back in their backend. Assets it cannot store are
	// kept in the database.
	Assets   AssetWriter
	Log      *slog.Logger
	Progress func(string)
}

// RestoreReport says where restored assets went.
type RestoreReport struct {
	Manifest  Manifest
	Summary   Summary
	ToStorage int
	ToDB      int
	// Migrated is the migration the database is at afterwards.
	Migrated int64
}

// truncateAll empties every table of the current schema but goose's.
func truncateAll(ctx context.Context, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, `
		SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND c.relkind IN ('r', 'p') AND NOT c.relispartition AND c.relname <> 'goose_db_version'`)
	if err != nil {
		return err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(names) == 0 {
		return err
	}
	ids := make([]string, len(names))
	for i, n := range names {
		ids[i] = pgx.Identifier{n}.Sanitize()
	}
	_, err = pool.Exec(ctx, "TRUNCATE "+strings.Join(ids, ", ")+" RESTART IDENTITY CASCADE")
	return err
}

// RestoreDatabase restores an encrypted backup into the database. It
// first reads the whole backup to check the passphrase, every part and
// the version, so a wrong, damaged or too new backup changes nothing. Then
// it migrates the database to the backup's migration (rolling an emptied
// database back with Replace when it is newer), loads every table, stores
// the assets and applies the newer migrations of this build. open is
// called twice, once per pass.
func RestoreDatabase(ctx context.Context, pool *pgxpool.Pool, open func() (io.ReadCloser, error), o RestoreOptions) (RestoreReport, error) {
	var rep RestoreReport
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	say := func(msg string) {
		if o.Progress != nil {
			o.Progress(msg)
		}
	}
	current, err := db.Version(ctx, pool, o.Schema)
	if err != nil {
		return rep, err
	}
	if current > 0 && !o.Replace {
		var users int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&users); err != nil {
			return rep, err
		}
		if users > 0 {
			return rep, fmt.Errorf("the database already has data; restore into an empty database, or pass --replace to overwrite everything in it")
		}
	}
	say("checking the backup")
	src, err := open()
	if err != nil {
		return rep, err
	}
	m, err := Check(src, o.Passphrase)
	src.Close()
	if err != nil {
		return rep, err
	}
	if m.Migration > db.Latest() {
		return rep, fmt.Errorf("the backup was taken at migration %d, but this TootitHR only knows migrations up to %d; restore with TootitHR %s or newer",
			m.Migration, db.Latest(), m.AppVersion)
	}
	if current > m.Migration && !o.Replace {
		return rep, fmt.Errorf("the database is at migration %d, newer than the backup's %d; restore into an empty database, or pass --replace", current, m.Migration)
	}

	conn, err := pool.Acquire(ctx)
	if err != nil {
		return rep, err
	}
	defer conn.Release()

	hooks := RestoreHooks{
		Progress: o.Progress,
		Prepare: func(ctx context.Context, m Manifest) error {
			if current > m.Migration {
				// Replace over a newer database: empty it and roll it back to
				// the backup's migration.
				say(fmt.Sprintf("rolling the emptied database back to %d", m.Migration))
				if err := truncateAll(ctx, pool); err != nil {
					return err
				}
				return db.MigrateDownTo(ctx, pool, o.Schema, m.Migration, log)
			}
			say(fmt.Sprintf("migrating the database to %d", m.Migration))
			return db.MigrateTo(ctx, pool, o.Schema, m.Migration, log)
		},
		File: func(ctx context.Context, tx pgx.Tx, backend, hash string, data []byte) error {
			if !o.FilesToDB && o.Assets != nil {
				// A savepoint, so a backend that refuses leaves the
				// transaction usable for the fallback below.
				sp, err := tx.Begin(ctx)
				if err != nil {
					return err
				}
				if err = o.Assets(ctx, sp, backend, hash, data); err == nil {
					if err := sp.Commit(ctx); err != nil {
						return err
					}
					rep.ToStorage++
					return nil
				}
				_ = sp.Rollback(ctx)
				log.Warn("could not put the asset back in its storage; keeping it in the database", "hash", hash, "storage", backend, "error", err)
			}
			if _, err := tx.Exec(ctx, `UPDATE assets SET backend = 'db' WHERE hash = $1`, hash); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO asset_blobs (hash, data) VALUES ($1, $2) ON CONFLICT (hash) DO UPDATE SET data = excluded.data`, hash, data); err != nil {
				return err
			}
			rep.ToDB++
			return nil
		},
	}
	src, err = open()
	if err != nil {
		return rep, err
	}
	rep.Manifest, rep.Summary, err = Read(ctx, conn.Conn(), src, o.Passphrase, hooks)
	src.Close()
	if err != nil {
		return rep, err
	}
	conn.Release()
	say("applying newer migrations")
	if err := db.Migrate(ctx, pool, o.Schema, log); err != nil {
		return rep, fmt.Errorf("the data is restored, but newer migrations failed: %w", err)
	}
	if rep.Migrated, err = db.Version(ctx, pool, o.Schema); err != nil {
		return rep, err
	}
	if err := audit.Record(ctx, pool, nil, audit.Entry{Action: "backup.restore", TargetType: "backup", TargetID: "restore",
		Details: map[string]any{"createdAt": rep.Manifest.CreatedAt, "appVersion": rep.Manifest.AppVersion, "migration": rep.Manifest.Migration,
			"rows": rep.Summary.Rows, "files": rep.Summary.Files, "filesToDb": rep.ToDB}}); err != nil {
		log.Warn("could not audit the restore", "error", err)
	}
	return rep, nil
}
