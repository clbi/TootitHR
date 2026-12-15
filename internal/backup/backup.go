// Package backup makes encrypted backups of the whole database and every
// asset, sends them to a target (a server folder or an S3 bucket) every
// day or on demand, keeps the latest ones and restores them (ADR 0004,
// ported from ProWiki).
//
// A backup is a tar archive (see Dump), compressed with gzip and encrypted
// with age using a passphrase (scrypt). The encrypted stream is cut into
// parts, uploaded as backups/<name>/part-00001.age and so on, followed by
// backups/<name>/index.json. Joining the parts in order gives one age file,
// which the age tool can also decrypt.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync/atomic"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/audit"
	"github.com/clbi/tootithr/internal/db"
	"github.com/clbi/tootithr/internal/db/dbq"
)

// Triggers and states of a run.
const (
	TriggerScheduled = "scheduled"
	TriggerManual    = "manual"

	StateRunning   = "running"
	StateSucceeded = "succeeded"
	StateFailed    = "failed"
)

// DefaultPartSize is the size of each uploaded part.
const DefaultPartSize = 32 << 20

// beat is how often a running backup shows it is alive.
var beat = time.Minute

// stale is how long a running backup may go without a sign of life before
// it counts as interrupted, such as when the server stopped.
const stale = 10 * time.Minute

// errNoProgress fails a backup that stopped making progress.
var errNoProgress = fmt.Errorf("the backup made no progress for %d minutes (a storage call may hang); it was stopped", int(stale.Minutes()))

// window is how late a scheduled backup may still start, such as after
// the server was down at the scheduled hour.
const window = 6 * time.Hour

// lockBackups takes the transaction lock that lets only one replica at a
// time start a backup or report a failed scheduled one.
func lockBackups(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('tootithr.backup'))`)
	return err
}

// Run is one backup.
type Run struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Trigger    string     `json:"trigger"`
	State      string     `json:"state"`
	Target     string     `json:"target"`
	StartedBy  *Person    `json:"startedBy"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	Parts      int        `json:"parts"`
	Size       int64      `json:"size"`
	Tables     int        `json:"tables"`
	Rows       int64      `json:"rows"`
	Files      int        `json:"files"`
	Missing    int        `json:"missing"`
	Error      string     `json:"error,omitempty"`
	// DeletedAt is when retention deleted the backup's files.
	DeletedAt *time.Time `json:"deletedAt"`
}

// Person started a manual backup.
type Person struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Index lists a backup's parts. It is uploaded last and not encrypted; it
// holds no data, only names, sizes and checksums.
type Index struct {
	Format     int       `json:"format"`
	Name       string    `json:"name"`
	AppVersion string    `json:"appVersion"`
	CreatedAt  time.Time `json:"createdAt"`
	Parts      []Part    `json:"parts"`
	Summary    Summary   `json:"summary"`
}

// Part is one uploaded piece of the encrypted stream.
type Part struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Prefix is where backups are kept in the target.
const Prefix = "backups/"

func partName(n int) string               { return fmt.Sprintf("part-%05d.age", n) }
func key(backup, file string) string      { return Prefix + backup + "/" + file }
func indexKey(backup string) string       { return key(backup, "index.json") }
func partKey(backup string, n int) string { return key(backup, partName(n)) }

// Service makes backups to one target.
type Service struct {
	Pool *pgxpool.Pool
	// Target is where backups go, TargetName its kind (folder or s3); a
	// nil Target means backups are off.
	Target     Target
	TargetName string
	Passphrase string
	// Hour is the hour of the day (UTC) of the daily backup; Keep the
	// number of successful backups kept.
	Hour int
	Keep int
	// Files reads assets kept outside Postgres.
	Files   FileSource
	Log     *slog.Logger
	Version string
	// PartSize overrides DefaultPartSize, for tests.
	PartSize int
	// Background is the lifetime of backups started with Start; they stop
	// when it ends. Without it they run to the end.
	Background context.Context
}

// Enabled reports whether a target is set up.
func (s *Service) Enabled() bool { return s != nil && s.Target != nil }

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// workFactor overrides age's scrypt work factor when set; tests lower it
// so they do not spend seconds on each key derivation.
var workFactor int

// Encrypt returns a writer that encrypts to w with the passphrase. Close
// it to finish the stream.
func Encrypt(w io.Writer, passphrase string) (io.WriteCloser, error) {
	r, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return nil, err
	}
	if workFactor > 0 {
		r.SetWorkFactor(workFactor)
	}
	return age.Encrypt(w, r)
}

// Decrypt returns the plain stream of an encrypted backup.
func Decrypt(r io.Reader, passphrase string) (io.Reader, error) {
	id, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return nil, err
	}
	out, err := age.Decrypt(r, id)
	if err != nil {
		var wrong *age.NoIdentityMatchError
		if errors.As(err, &wrong) {
			return nil, errors.New("wrong passphrase, or not a TootitHR backup")
		}
		return nil, err
	}
	return out, nil
}

// Write dumps the database and assets to w, compressed and encrypted.
func Write(ctx context.Context, conn *pgx.Conn, files FileSource, appVersion, passphrase string, w io.Writer) (Summary, error) {
	enc, err := Encrypt(w, passphrase)
	if err != nil {
		return Summary{}, err
	}
	gz, _ := gzip.NewWriterLevel(enc, gzip.BestSpeed)
	sum, err := Dump(ctx, conn, files, appVersion, gz)
	if err != nil {
		return sum, err
	}
	if err := gz.Close(); err != nil {
		return sum, err
	}
	return sum, enc.Close()
}

// Read restores a compressed and encrypted backup from r.
func Read(ctx context.Context, conn *pgx.Conn, r io.Reader, passphrase string, h RestoreHooks) (Manifest, Summary, error) {
	plain, err := Decrypt(r, passphrase)
	if err != nil {
		return Manifest{}, Summary{}, err
	}
	gz, err := gzip.NewReader(plain)
	if err != nil {
		return Manifest{}, Summary{}, fmt.Errorf("not a TootitHR backup: %w", err)
	}
	m, sum, err := Restore(ctx, conn, gz, h)
	if err != nil {
		err = checkErr(err)
	}
	return m, sum, err
}

// Check reads a whole backup without touching the database: it decrypts
// it, checks every part (when r checks them) and makes sure the archive is
// complete. It returns the manifest.
func Check(r io.Reader, passphrase string) (Manifest, error) {
	var m Manifest
	plain, err := Decrypt(r, passphrase)
	if err != nil {
		return m, err
	}
	gz, err := gzip.NewReader(plain)
	if err != nil {
		return m, fmt.Errorf("not a TootitHR backup: %w", err)
	}
	tr := tar.NewReader(gz)
	complete := false
	for first := true; ; first = false {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return m, checkErr(err)
		}
		switch {
		case first && hdr.Name != "manifest.json":
			return m, fmt.Errorf("not a TootitHR backup: no manifest")
		case first:
			if err := json.NewDecoder(tr).Decode(&m); err != nil {
				return m, fmt.Errorf("read the manifest: %w", err)
			}
		case hdr.Name == "end.json":
			complete = true
		}
		if _, err := io.Copy(io.Discard, tr); err != nil {
			return m, checkErr(err)
		}
	}
	if !complete {
		return m, ErrIncomplete
	}
	return m, nil
}

func checkErr(err error) error {
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("%w: a part is missing or cut short", ErrIncomplete)
	}
	return err
}

// partWriter uploads the stream in parts of a fixed size.
type partWriter struct {
	ctx   context.Context
	t     Target
	name  string
	size  int
	buf   []byte
	parts []Part
	total int64
	// written counts the bytes streamed so far; the heartbeat reads it
	// from another goroutine to tell progress from a hung run.
	written atomic.Int64
}

func (p *partWriter) Write(b []byte) (int, error) {
	p.written.Add(int64(len(b)))
	n := 0
	for len(b) > 0 {
		k := min(p.size-len(p.buf), len(b))
		p.buf = append(p.buf, b[:k]...)
		b, n = b[k:], n+k
		if len(p.buf) == p.size {
			if err := p.flush(); err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

func (p *partWriter) flush() error {
	if len(p.buf) == 0 {
		return nil
	}
	sum := sha256.Sum256(p.buf)
	part := Part{Name: partName(len(p.parts) + 1), Size: int64(len(p.buf)), SHA256: hex.EncodeToString(sum[:])}
	if err := p.t.Put(p.ctx, key(p.name, part.Name), "application/octet-stream", p.buf); err != nil {
		return fmt.Errorf("upload %s: %w", part.Name, err)
	}
	p.parts = append(p.parts, part)
	p.total += part.Size
	p.buf = p.buf[:0]
	return nil
}

// newName names a backup after its start time, with a random suffix.
func newName(t time.Time) string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return "tootithr-" + t.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b)
}

// Errors of Start.
var (
	ErrRunning  = errors.New("a backup is already running")
	ErrOff      = errors.New("backups are off; set TOOTITHR_BACKUP_TARGET and TOOTITHR_BACKUP_PASSPHRASE")
	ErrNotFound = errors.New("backup not found")
)

// claim records a new running backup, unless one is running already.
func (s *Service) claim(ctx context.Context, trigger string, by uuid.UUID) (Run, error) {
	if !s.Enabled() {
		return Run{}, ErrOff
	}
	var run Run
	err := db.WithTx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := lockBackups(ctx, tx); err != nil {
			return err
		}
		if err := s.failStale(ctx, tx); err != nil {
			return err
		}
		var running int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM backup_runs WHERE state = 'running'`).Scan(&running); err != nil {
			return err
		}
		if running > 0 {
			return ErrRunning
		}
		now := time.Now().UTC()
		run = Run{Name: newName(now), Trigger: trigger, State: StateRunning, Target: s.TargetName, StartedAt: now}
		var startedBy *uuid.UUID
		if by != uuid.Nil {
			startedBy = &by
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO backup_runs (name, trigger, state, target, started_by, started_at, updated_at)
			VALUES ($1, $2, 'running', $3, $4, $5, $5) RETURNING id::text`,
			run.Name, trigger, run.Target, startedBy, now).Scan(&run.ID); err != nil {
			return err
		}
		return audit.Record(ctx, tx, nil, audit.Entry{Actor: by, Action: "backup.start", TargetType: "backup", TargetID: run.ID,
			Details: map[string]any{"name": run.Name, "trigger": trigger, "target": run.Target}})
	})
	return run, err
}

// staleError is the error of a run that stopped making progress.
const staleError = "interrupted: the server stopped or lost its connection while the backup ran"

// failStale marks backups that stopped making progress as failed and
// records each like any failed backup. Run it in a transaction.
func (s *Service) failStale(ctx context.Context, q dbq.DBTX) error {
	rows, err := q.Query(ctx, `
		UPDATE backup_runs SET state = 'failed', finished_at = now(), updated_at = now(), error = $2
		WHERE state = 'running' AND updated_at < now() - make_interval(secs => $1)
		RETURNING id::text, name, target`, stale.Seconds(), staleError)
	if err != nil {
		return err
	}
	runs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Run, error) {
		var run Run
		return run, r.Scan(&run.ID, &run.Name, &run.Target)
	})
	if err != nil {
		return err
	}
	for _, run := range runs {
		if err := s.reportFailure(ctx, q, run, staleError); err != nil {
			return err
		}
	}
	return nil
}

// reportFailure logs a failed backup and writes it to the audit log. The
// run is already marked failed.
func (s *Service) reportFailure(ctx context.Context, q dbq.DBTX, run Run, msg string) error {
	s.log().Error("backup failed", "name", run.Name, "target", run.Target, "error", msg)
	return audit.Record(ctx, q, nil, audit.Entry{Action: "backup.fail", TargetType: "backup", TargetID: run.ID,
		Details: map[string]any{"name": run.Name, "target": run.Target, "error": msg}})
}

// Start begins a backup in the background and returns it at once. by is
// the user who asked, uuid.Nil for the schedule.
func (s *Service) Start(ctx context.Context, trigger string, by uuid.UUID) (Run, error) {
	run, err := s.claim(ctx, trigger, by)
	if err != nil {
		return run, err
	}
	base := s.Background
	if base == nil {
		base = context.WithoutCancel(ctx)
	}
	go func() { _ = s.execute(base, run) }()
	return run, nil
}

// RunNow makes a backup in the foreground, for the command line.
func (s *Service) RunNow(ctx context.Context) (Run, error) {
	run, err := s.claim(ctx, TriggerManual, uuid.Nil)
	if err != nil {
		return run, err
	}
	err = s.execute(ctx, run)
	if got, gerr := s.Get(context.WithoutCancel(ctx), run.ID); gerr == nil {
		run = got
	}
	return run, err
}

// execute makes the backup claimed as run, records how it went and
// deletes old backups after a success.
func (s *Service) execute(ctx context.Context, run Run) error {
	start := time.Now()
	pw, sum, err := s.write(ctx, run)
	done := context.WithoutCancel(ctx)
	if err != nil {
		// The part being uploaded when it failed may be there too.
		_ = s.deleteParts(done, run.Name, len(pw.parts)+1)
		if ferr := s.fail(done, run, err); ferr != nil {
			s.log().Error("could not record the failed backup", "name", run.Name, "error", ferr)
		}
		return err
	}
	if err := db.WithTx(done, s.Pool, func(tx pgx.Tx) error {
		// Only a run still running succeeds; one failed as stale meanwhile
		// stays failed, and its parts go.
		tag, err := tx.Exec(done, `
			UPDATE backup_runs SET state = 'succeeded', finished_at = now(), updated_at = now(),
				parts = $2, size = $3, tables = $4, rows = $5, files = $6, missing = $7
			WHERE id = $1 AND state = 'running'`, run.ID, len(pw.parts), pw.total, sum.Tables, sum.Rows, sum.Files, sum.Missing)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errAlreadyFailed
		}
		return audit.Record(done, tx, nil, audit.Entry{Action: "backup.succeed", TargetType: "backup", TargetID: run.ID,
			Details: map[string]any{"name": run.Name, "target": run.Target, "size": pw.total, "parts": len(pw.parts), "files": sum.Files,
				"missing": sum.Missing, "seconds": int(time.Since(start).Seconds())}})
	}); err != nil {
		if errors.Is(err, errAlreadyFailed) {
			_ = s.deleteParts(done, run.Name, len(pw.parts))
		}
		return err
	}
	s.log().Info("backup finished", "name", run.Name, "target", run.Target, "bytes", pw.total, "files", sum.Files, "missing", sum.Missing)
	if sum.Missing > 0 {
		s.log().Warn("backup incomplete: some assets could not be read", "name", run.Name, "missing", sum.Missing, "examples", sum.MissingFiles)
	}
	if err := s.prune(done); err != nil {
		s.log().Warn("could not delete old backups", "error", err)
	}
	return nil
}

// write streams the backup to the target and uploads its index.
func (s *Service) write(ctx context.Context, run Run) (*partWriter, Summary, error) {
	size := s.PartSize
	if size <= 0 {
		size = DefaultPartSize
	}
	// The heartbeat shows other replicas the run is alive while data keeps
	// flowing. A run that makes no progress for the stale time (such as a
	// storage call that hangs) is cancelled, so it fails and frees the way
	// for the next backup instead of blocking it.
	work, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	ctx = work
	pw := &partWriter{ctx: ctx, t: s.Target, name: run.Name, size: size}
	go func() {
		t := time.NewTicker(beat)
		defer t.Stop()
		last, quiet := int64(0), time.Now()
		for {
			select {
			case <-work.Done():
				return
			case <-t.C:
			}
			if n := pw.written.Load(); n != last {
				last, quiet = n, time.Now()
				_, _ = s.Pool.Exec(context.WithoutCancel(work), `UPDATE backup_runs SET updated_at = now() WHERE id = $1`, run.ID)
			} else if time.Since(quiet) >= stale {
				cancel(errNoProgress)
				return
			}
		}
	}()
	// reason is err, or errNoProgress when the stall check cancelled the
	// work, which is why err happened.
	reason := func(err error) error {
		if cause := context.Cause(work); errors.Is(cause, errNoProgress) {
			return cause
		}
		return err
	}
	conn, err := s.Pool.Acquire(ctx)
	if err != nil {
		return pw, Summary{}, reason(err)
	}
	defer conn.Release()
	sum, err := Write(ctx, conn.Conn(), s.Files, s.Version, s.Passphrase, pw)
	if err == nil {
		err = pw.flush()
	}
	if err != nil {
		return pw, sum, reason(err)
	}
	idx := Index{Format: Format, Name: run.Name, AppVersion: s.Version, CreatedAt: run.StartedAt, Parts: pw.parts, Summary: sum}
	raw, _ := json.MarshalIndent(idx, "", "  ")
	if err := s.Target.Put(ctx, indexKey(run.Name), "application/json", raw); err != nil {
		return pw, sum, fmt.Errorf("upload index.json: %w", reason(err))
	}
	return pw, sum, nil
}

// fail records a failed backup.
func (s *Service) fail(ctx context.Context, run Run, cause error) error {
	msg := cause.Error()
	if len(msg) > 2000 {
		msg = msg[:2000]
	}
	return db.WithTx(ctx, s.Pool, func(tx pgx.Tx) error {
		// A run already failed as stale was reported then.
		tag, err := tx.Exec(ctx, `UPDATE backup_runs SET state = 'failed', finished_at = now(), updated_at = now(), error = $2
			WHERE id = $1 AND state = 'running'`, run.ID, msg)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return s.reportFailure(ctx, tx, run, msg)
	})
}

// errAlreadyFailed is returned when a backup finishes after it was failed
// as stale.
var errAlreadyFailed = errors.New("the backup was stopped as stale before it finished")

// deleteParts removes a backup's parts and index from the target.
func (s *Service) deleteParts(ctx context.Context, name string, parts int) error {
	var errs []error
	for n := 1; n <= parts; n++ {
		if err := s.Target.Delete(ctx, partKey(name, n)); err != nil {
			errs = append(errs, err)
		}
	}
	if err := s.Target.Delete(ctx, indexKey(name)); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// prune deletes the files of successful backups beyond the newest Keep in
// this target. Backups in another target are left alone.
func (s *Service) prune(ctx context.Context) error {
	if s.Keep < 1 {
		return nil
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT id::text, name, parts FROM backup_runs
		WHERE state = 'succeeded' AND deleted_at IS NULL AND target = $2
		ORDER BY started_at DESC OFFSET $1`, s.Keep, s.TargetName)
	if err != nil {
		return err
	}
	type old struct {
		id, name string
		parts    int
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (old, error) {
		var o old
		return o, r.Scan(&o.id, &o.name, &o.parts)
	})
	if err != nil {
		return err
	}
	var errs []error
	for _, o := range list {
		if err := s.deleteParts(ctx, o.name, o.parts); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", o.name, err))
			continue
		}
		if err := db.WithTx(ctx, s.Pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `UPDATE backup_runs SET deleted_at = now() WHERE id = $1`, o.id); err != nil {
				return err
			}
			return audit.Record(ctx, tx, nil, audit.Entry{Action: "backup.delete", TargetType: "backup", TargetID: o.id,
				Details: map[string]any{"name": o.name, "target": s.TargetName, "reason": "retention"}})
		}); err != nil {
			return err
		}
		s.log().Info("deleted old backup", "name", o.name)
	}
	return errors.Join(errs...)
}

const selectRun = `SELECT r.id::text, r.name, r.trigger, r.state, r.target, r.started_at, r.finished_at, r.parts, r.size, r.tables, r.rows,
	r.files, r.missing, coalesce(r.error, ''), r.deleted_at, u.id::text, u.name
	FROM backup_runs r LEFT JOIN users u ON u.id = r.started_by`

func scanRun(row pgx.CollectableRow) (Run, error) {
	var r Run
	var uid, uname *string
	err := row.Scan(&r.ID, &r.Name, &r.Trigger, &r.State, &r.Target, &r.StartedAt, &r.FinishedAt, &r.Parts, &r.Size, &r.Tables, &r.Rows,
		&r.Files, &r.Missing, &r.Error, &r.DeletedAt, &uid, &uname)
	if uid != nil {
		r.StartedBy = &Person{ID: *uid, Name: *uname}
	}
	return r, err
}

// List returns the latest backups, newest first.
func (s *Service) List(ctx context.Context, limit int) ([]Run, error) {
	if err := db.WithTx(ctx, s.Pool, func(tx pgx.Tx) error { return s.failStale(ctx, tx) }); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, selectRun+` ORDER BY r.started_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	runs, err := pgx.CollectRows(rows, scanRun)
	if runs == nil {
		runs = []Run{}
	}
	return runs, err
}

// Get returns one backup.
func (s *Service) Get(ctx context.Context, id string) (Run, error) {
	if _, err := uuid.Parse(id); err != nil {
		return Run{}, ErrNotFound
	}
	rows, err := s.Pool.Query(ctx, selectRun+` WHERE r.id = $1`, id)
	if err != nil {
		return Run{}, err
	}
	r, err := pgx.CollectExactlyOneRow(rows, scanRun)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// Slot is the latest scheduled start at or before now: today or
// yesterday at hour (UTC).
func Slot(hour int, now time.Time) time.Time {
	now = now.UTC()
	t := time.Date(now.Year(), now.Month(), now.Day(), hour, 0, 0, 0, time.UTC)
	if t.After(now) {
		t = t.AddDate(0, 0, -1)
	}
	return t
}

// Next is the next scheduled start after now.
func Next(hour int, now time.Time) time.Time { return Slot(hour, now).AddDate(0, 0, 1) }

// Due starts the scheduled backup if its time has come and it has not run
// yet. It reports whether one was started.
func (s *Service) Due(ctx context.Context, now time.Time) (bool, error) {
	if !s.Enabled() {
		return false, nil
	}
	slot := Slot(s.Hour, now)
	if now.Sub(slot) > window {
		return false, nil
	}
	var started bool
	if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM backup_runs WHERE trigger = 'scheduled' AND started_at >= $1)`, slot).
		Scan(&started); err != nil || started {
		return false, err
	}
	_, err := s.Start(ctx, TriggerScheduled, uuid.Nil)
	if errors.Is(err, ErrRunning) {
		return false, nil
	}
	return err == nil, err
}

// Schedule checks every few minutes, until ctx ends, whether the daily
// backup is due.
func (s *Service) Schedule(ctx context.Context) {
	if !s.Enabled() {
		return
	}
	s.log().Info("backups scheduled", "target", s.TargetName, "hourUTC", s.Hour, "keep", s.Keep, "next", Next(s.Hour, time.Now()))
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		if _, err := s.Due(ctx, time.Now()); err != nil && ctx.Err() == nil {
			s.log().Error("could not start the scheduled backup", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
