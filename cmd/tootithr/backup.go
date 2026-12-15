package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/backup"
	"github.com/clbi/tootithr/internal/buildinfo"
	"github.com/clbi/tootithr/internal/config"
	"github.com/clbi/tootithr/internal/settings"
)

const backupUsage = `usage:
  tootithr backup run
  tootithr backup list
  tootithr backup restore --from <folder or file> [--replace]
  tootithr backup restore --name <backup name> [--replace]

run makes a backup now to TOOTITHR_BACKUP_TARGET. restore reads a backup from
a folder holding its parts (part-00001.age ... and index.json, as copied
from the target) or from the target by name, and loads it into the
database in TOOTITHR_DATABASE_URL. The passphrase is read from
TOOTITHR_BACKUP_PASSPHRASE, or from standard input. See docs/backup.md.
`

// newBackups sets up the backup service; with no TOOTITHR_BACKUP_TARGET it
// is off but still lists earlier backups.
func newBackups(cfg config.Config, pool *pgxpool.Pool, log *slog.Logger) (*backup.Service, error) {
	svc := &backup.Service{
		Pool: pool, TargetName: cfg.Backup.Target, Passphrase: cfg.Backup.Passphrase, Hour: cfg.Backup.Hour, Keep: cfg.Backup.Keep,
		Log: log, Version: buildinfo.Version,
	}
	switch cfg.Backup.Target {
	case "folder":
		svc.Target = backup.Folder(cfg.Backup.Dir)
	case "s3":
		s3, err := newS3(cfg)
		if err != nil {
			return nil, err
		}
		svc.Target = s3
	}
	return svc, nil
}

// backupCommand makes, lists and restores encrypted backups.
func backupCommand(ctx context.Context, cfg config.Config, getenv func(string) string, log *slog.Logger, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stdout, backupUsage)
		return errors.New("missing backup command")
	}
	pool, err := openDB(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer pool.Close()
	// Settings saved in the app (backup target, passphrase, S3) count too.
	if cfg, err = settings.New(pool, getenv, log).Config(ctx); err != nil {
		return err
	}
	svc, err := newBackups(cfg, pool, log)
	if err != nil {
		return err
	}

	switch args[0] {
	case "list":
		return backupList(ctx, stdout, svc)
	case "run":
		fmt.Fprintf(stdout, "backing up to %s ...\n", cfg.Backup.Target)
		run, err := svc.RunNow(ctx)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "done: %s, %s in %d parts, %d rows\n", run.Name, bytesText(run.Size), run.Parts, run.Rows)
		return nil
	case "restore":
		fs := flag.NewFlagSet("restore", flag.ContinueOnError)
		fs.SetOutput(stdout)
		from := fs.String("from", "", "folder with the backup's parts, or one file with the parts joined")
		name := fs.String("name", "", "name of a backup in the target, such as tootithr-20261215-020000-a1b2c3")
		replace := fs.Bool("replace", false, "overwrite a database that already has data")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if (*from == "") == (*name == "") {
			return errors.New("give either --from <folder or file> or --name <backup name>")
		}
		var open func() (io.ReadCloser, error)
		if *from != "" {
			open = func() (io.ReadCloser, error) { return backup.Open(*from) }
		} else {
			if !svc.Enabled() {
				return errors.New("no backup target is set up; set TOOTITHR_BACKUP_TARGET, or copy the backup and use --from")
			}
			open = func() (io.ReadCloser, error) { return backup.OpenTarget(ctx, svc.Target, *name) }
		}
		pass := cfg.Backup.Passphrase
		if pass == "" {
			if pass, err = readPassphrase(stdin); err != nil {
				return err
			}
		}
		start := time.Now()
		rep, err := backup.RestoreDatabase(ctx, pool, open, backup.RestoreOptions{
			Schema: cfg.DatabaseSchema, Passphrase: pass, Replace: *replace, Log: log,
			Progress: func(msg string) { fmt.Fprintln(stdout, msg) },
		})
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "restored the backup from %s (TootitHR %s) in %s: %d tables, %d rows\n",
			rep.Manifest.CreatedAt.Format(time.RFC3339), rep.Manifest.AppVersion, time.Since(start).Round(time.Second),
			rep.Summary.Tables, rep.Summary.Rows)
		fmt.Fprintf(stdout, "the database is at migration %d; start TootitHR as usual\n", rep.Migrated)
		return nil
	}
	fmt.Fprint(stdout, backupUsage)
	return fmt.Errorf("unknown backup command %q", args[0])
}

func backupList(ctx context.Context, w io.Writer, svc *backup.Service) error {
	runs, err := svc.List(ctx, 50)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tSTATE\tTARGET\tSIZE\tFILES\tSTARTED")
	for _, r := range runs {
		state := r.State
		if r.DeletedAt != nil {
			state += " (deleted)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\n", r.Name, state, r.Target, bytesText(r.Size), r.Files, r.StartedAt.Format(time.RFC3339))
	}
	return tw.Flush()
}

func bytesText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// readPassphrase reads the passphrase from the first line of r.
func readPassphrase(r io.Reader) (string, error) {
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	pass := strings.TrimRight(line, "\r\n")
	if pass == "" {
		return "", errors.New("no passphrase given; set TOOTITHR_BACKUP_PASSPHRASE or pass it on standard input")
	}
	return pass, nil
}
