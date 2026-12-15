package backup

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Format is the version of the archive layout. Restore refuses archives of
// a newer format.
const Format = 1

// chunkSize is the most table data one tar entry holds. Tar needs each
// entry's size up front, so table data is buffered and written in chunks
// that Restore joins again.
const chunkSize = 4 << 20

// Manifest describes an archive. It is the first entry.
type Manifest struct {
	Format int `json:"format"`
	// AppVersion is the TootitHR version that made the backup.
	AppVersion string `json:"appVersion"`
	// Migration is the database migration the backup was taken at. A
	// restore migrates an empty database to it before loading the data.
	Migration int64     `json:"migration"`
	Schema    string    `json:"schema"`
	CreatedAt time.Time `json:"createdAt"`
	// Tables are listed parents first, so foreign keys hold while loading.
	Tables []Table `json:"tables"`
}

// Table is one table's columns, without generated ones.
type Table struct {
	Name        string   `json:"name"`
	Columns     []string `json:"columns"`
	Partitioned bool     `json:"partitioned,omitempty"`
}

// Summary counts what an archive holds. It is the last entry, so a
// restore knows the archive is complete.
type Summary struct {
	Tables  int   `json:"tables"`
	Rows    int64 `json:"rows"`
	Files   int   `json:"files"`
	Missing int   `json:"missing"`
	// MissingFiles are assets whose content could not be read.
	MissingFiles []string `json:"missingFiles,omitempty"`
}

type sequence struct {
	Name  string `json:"name"`
	Value int64  `json:"value"`
}

// FileSource reads the content of an asset kept outside Postgres.
type FileSource func(ctx context.Context, backend, hash string) ([]byte, error)

type file struct {
	id, backend string
	size        int64
}

// Dump writes the archive: every table of the current schema, sequence
// values and the content of assets kept outside Postgres. The
// database is read in one snapshot. The archive is a tar stream; the
// caller compresses and encrypts it.
func Dump(ctx context.Context, conn *pgx.Conn, files FileSource, appVersion string, w io.Writer) (Summary, error) {
	var sum Summary
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return sum, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	m := Manifest{Format: Format, AppVersion: appVersion, CreatedAt: time.Now().UTC()}
	if err := tx.QueryRow(ctx, `SELECT current_schema()`).Scan(&m.Schema); err != nil {
		return sum, err
	}
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(version_id), 0) FROM goose_db_version WHERE is_applied`).Scan(&m.Migration); err != nil {
		return sum, fmt.Errorf("read the migration version: %w", err)
	}
	if m.Tables, err = tables(ctx, tx); err != nil {
		return sum, err
	}
	tw := tar.NewWriter(w)
	if err := writeJSON(tw, "manifest.json", m); err != nil {
		return sum, err
	}
	for _, t := range m.Tables {
		cols := quoteColumns(t.Columns)
		sql := "COPY " + pgx.Identifier{t.Name}.Sanitize() + " (" + cols + ") TO STDOUT"
		if t.Partitioned {
			sql = "COPY (SELECT " + cols + " FROM " + pgx.Identifier{t.Name}.Sanitize() + ") TO STDOUT"
		}
		cw := &chunkWriter{tw: tw, prefix: "db/" + t.Name + "/"}
		tag, err := tx.Conn().PgConn().CopyTo(ctx, cw, sql)
		if err == nil {
			err = cw.flush()
		}
		if err != nil {
			return sum, fmt.Errorf("copy %s: %w", t.Name, err)
		}
		sum.Tables++
		sum.Rows += tag.RowsAffected()
	}
	rows, err := tx.Query(ctx, `SELECT sequencename, last_value FROM pg_sequences WHERE schemaname = current_schema() AND last_value IS NOT NULL ORDER BY 1`)
	if err != nil {
		return sum, err
	}
	seqs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (sequence, error) {
		var s sequence
		return s, r.Scan(&s.Name, &s.Value)
	})
	if err != nil {
		return sum, err
	}
	if err := writeJSON(tw, "db/sequences.json", seqs); err != nil {
		return sum, err
	}
	// TootitHR keeps every file in Postgres, so there are no outside files
	// unless a caller supplies a FileSource that lists them.
	var list []file
	if files != nil {
		rows, err = tx.Query(ctx, `SELECT hash, backend, size FROM assets WHERE backend <> 'db' ORDER BY hash`)
		if err != nil {
			return sum, err
		}
		list, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (file, error) {
			var f file
			return f, r.Scan(&f.id, &f.backend, &f.size)
		})
		if err != nil {
			return sum, err
		}
	}
	// The snapshot is no longer needed; files can take long to fetch.
	if err := tx.Rollback(ctx); err != nil {
		return sum, err
	}
	for _, f := range list {
		if err := ctx.Err(); err != nil {
			return sum, err
		}
		if err := copyFile(ctx, tw, files, f); err != nil {
			var missing missingError
			if !errors.As(err, &missing) {
				return sum, err
			}
			sum.Missing++
			if len(sum.MissingFiles) < 100 {
				sum.MissingFiles = append(sum.MissingFiles, f.id+": "+missing.Error())
			}
			continue
		}
		sum.Files++
	}
	if err := writeJSON(tw, "end.json", sum); err != nil {
		return sum, err
	}
	return sum, tw.Close()
}

// missingError is an asset that could not be read. The backup goes
// on without it.
type missingError struct{ err error }

func (e missingError) Error() string { return e.err.Error() }

func copyFile(ctx context.Context, tw *tar.Writer, files FileSource, f file) error {
	// It is read whole first: a short or failing read must not leave a
	// broken tar entry behind.
	data, err := files(ctx, f.backend, f.id)
	if err != nil {
		return missingError{err}
	}
	if int64(len(data)) != f.size {
		return missingError{fmt.Errorf("expected %d bytes, read %d", f.size, len(data))}
	}
	if err := tw.WriteHeader(&tar.Header{Name: "files/" + f.backend + "/" + f.id, Mode: 0o600, Size: f.size, ModTime: time.Now()}); err != nil {
		return err
	}
	_, err = tw.Write(data)
	return err
}

// tables lists the tables of the current schema, parents before the
// tables that reference them.
func tables(ctx context.Context, tx pgx.Tx) ([]Table, error) {
	rows, err := tx.Query(ctx, `
		SELECT c.relname, c.relkind = 'p',
			array(SELECT a.attname::text FROM pg_attribute a
				WHERE a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped AND a.attgenerated = ''
				ORDER BY a.attnum)
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND c.relkind IN ('r', 'p') AND NOT c.relispartition
			AND c.relname <> 'goose_db_version'
		ORDER BY c.relname`)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Table, error) {
		var t Table
		return t, r.Scan(&t.Name, &t.Partitioned, &t.Columns)
	})
	if err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx, `
		SELECT DISTINCT child.relname, parent.relname
		FROM pg_constraint k
		JOIN pg_class child ON child.oid = k.conrelid
		JOIN pg_class parent ON parent.oid = k.confrelid
		JOIN pg_namespace n ON n.oid = child.relnamespace
		WHERE k.contype = 'f' AND n.nspname = current_schema() AND k.conparentid = 0`)
	if err != nil {
		return nil, err
	}
	deps := map[string][]string{}
	edges, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) ([2]string, error) {
		var e [2]string
		return e, r.Scan(&e[0], &e[1])
	})
	if err != nil {
		return nil, err
	}
	for _, e := range edges {
		deps[e[0]] = append(deps[e[0]], e[1])
	}
	return order(list, deps), nil
}

// order sorts tables so that each comes after the tables it references.
// Self references are fine within one COPY; tables in a cycle keep their
// alphabetical order at the end.
func order(list []Table, deps map[string][]string) []Table {
	done := map[string]bool{}
	known := map[string]bool{}
	for _, t := range list {
		known[t.Name] = true
	}
	var out []Table
	for len(out) < len(list) {
		progress := false
		for _, t := range list {
			if done[t.Name] {
				continue
			}
			ready := true
			for _, d := range deps[t.Name] {
				if d != t.Name && known[d] && !done[d] {
					ready = false
					break
				}
			}
			if ready {
				done[t.Name] = true
				out = append(out, t)
				progress = true
			}
		}
		if !progress {
			for _, t := range list {
				if !done[t.Name] {
					done[t.Name] = true
					out = append(out, t)
				}
			}
		}
	}
	return out
}

func quoteColumns(cols []string) string {
	q := make([]string, len(cols))
	for i, c := range cols {
		q[i] = pgx.Identifier{c}.Sanitize()
	}
	return strings.Join(q, ", ")
}

func writeJSON(tw *tar.Writer, name string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(raw)), ModTime: time.Now()}); err != nil {
		return err
	}
	_, err = tw.Write(raw)
	return err
}

// chunkWriter writes table data as numbered tar entries of at most
// chunkSize bytes.
type chunkWriter struct {
	tw     *tar.Writer
	prefix string
	buf    []byte
	n      int
}

func (c *chunkWriter) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		room := chunkSize - len(c.buf)
		k := min(room, len(p))
		c.buf = append(c.buf, p[:k]...)
		p = p[k:]
		written += k
		if len(c.buf) == chunkSize {
			if err := c.flush(); err != nil {
				return written, err
			}
		}
	}
	return written, nil
}

func (c *chunkWriter) flush() error {
	if len(c.buf) == 0 {
		return nil
	}
	c.n++
	name := fmt.Sprintf("%s%06d", c.prefix, c.n)
	if err := c.tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(c.buf)), ModTime: time.Now()}); err != nil {
		return err
	}
	if _, err := c.tw.Write(c.buf); err != nil {
		return err
	}
	c.buf = c.buf[:0]
	return nil
}

// RestoreHooks connect Restore to the database setup and file storage.
type RestoreHooks struct {
	// Prepare readies the database for the archive's data, such as by
	// migrating it to m.Migration. It runs before the data transaction.
	Prepare func(ctx context.Context, m Manifest) error
	// File stores one asset's content. It runs inside the data
	// transaction, after the assets table is loaded.
	File func(ctx context.Context, tx pgx.Tx, backend, id string, data []byte) error
	// Progress, when set, is told what is being restored.
	Progress func(msg string)
}

// ErrIncomplete means the archive ended before its last entry.
var ErrIncomplete = errors.New("the backup is incomplete")

// Restore loads an archive written by Dump into the database conn points
// at. Every table of the schema is emptied and loaded in one transaction,
// so a failure leaves the database as it was after Prepare. Assets kept
// outside Postgres are handed to hooks.File as they come.
func Restore(ctx context.Context, conn *pgx.Conn, r io.Reader, h RestoreHooks) (Manifest, Summary, error) {
	var m Manifest
	var sum Summary
	say := func(format string, a ...any) {
		if h.Progress != nil {
			h.Progress(fmt.Sprintf(format, a...))
		}
	}
	tr := tar.NewReader(r)
	hdr, err := tr.Next()
	if err != nil || hdr.Name != "manifest.json" {
		return m, sum, fmt.Errorf("not a TootitHR backup: no manifest")
	}
	if err := json.NewDecoder(tr).Decode(&m); err != nil {
		return m, sum, fmt.Errorf("read the manifest: %w", err)
	}
	if m.Format < 1 || m.Format > Format {
		return m, sum, fmt.Errorf("the backup has format %d; this TootitHR reads format %d and older", m.Format, Format)
	}
	if h.Prepare != nil {
		if err := h.Prepare(ctx, m); err != nil {
			return m, sum, err
		}
	}
	byName := map[string]Table{}
	for _, t := range m.Tables {
		byName[t.Name] = t
	}

	tx, err := conn.Begin(ctx)
	if err != nil {
		return m, sum, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	// Skip foreign key checks and triggers while loading when the role may;
	// the tables are loaded parents first either way.
	if sp, err := tx.Begin(ctx); err == nil {
		if _, err := sp.Exec(ctx, `SET LOCAL session_replication_role = replica`); err != nil {
			_ = sp.Rollback(ctx)
		} else if err := sp.Commit(ctx); err != nil {
			return m, sum, err
		}
	}
	rows, err := tx.Query(ctx, `
		SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND c.relkind IN ('r', 'p') AND NOT c.relispartition AND c.relname <> 'goose_db_version'`)
	if err != nil {
		return m, sum, err
	}
	existing, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return m, sum, err
	}
	for _, t := range m.Tables {
		if !slices.Contains(existing, t.Name) {
			return m, sum, fmt.Errorf("table %s is missing after migrating to %d", t.Name, m.Migration)
		}
	}
	if len(existing) > 0 {
		ids := make([]string, len(existing))
		for i, t := range existing {
			ids[i] = pgx.Identifier{t}.Sanitize()
		}
		if _, err := tx.Exec(ctx, "TRUNCATE "+strings.Join(ids, ", ")+" RESTART IDENTITY CASCADE"); err != nil {
			return m, sum, fmt.Errorf("empty the tables: %w", err)
		}
	}

	var cur *tableLoad
	finish := func() error {
		if cur == nil {
			return nil
		}
		n, err := cur.close()
		cur = nil
		sum.Rows += n
		return err
	}
	complete := false
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return m, sum, err
		}
		name := hdr.Name
		switch {
		case name == "db/sequences.json":
			if err := finish(); err != nil {
				return m, sum, err
			}
			var seqs []sequence
			if err := json.NewDecoder(tr).Decode(&seqs); err != nil {
				return m, sum, err
			}
			for _, s := range seqs {
				if _, err := tx.Exec(ctx, `SELECT setval($1::regclass, $2, true)`, pgx.Identifier{s.Name}.Sanitize(), s.Value); err != nil {
					return m, sum, fmt.Errorf("set sequence %s: %w", s.Name, err)
				}
			}
		case strings.HasPrefix(name, "db/"):
			table, _, _ := strings.Cut(strings.TrimPrefix(name, "db/"), "/")
			t, ok := byName[table]
			if !ok {
				return m, sum, fmt.Errorf("the backup has data for table %s, which its manifest does not list", table)
			}
			if cur == nil || cur.table != table {
				if err := finish(); err != nil {
					return m, sum, err
				}
				say("loading %s", table)
				cur = loadTable(ctx, tx, t)
			}
			if err := cur.write(tr); err != nil {
				return m, sum, err
			}
		case strings.HasPrefix(name, "files/"):
			if err := finish(); err != nil {
				return m, sum, err
			}
			backend, id, ok := strings.Cut(strings.TrimPrefix(name, "files/"), "/")
			if !ok {
				return m, sum, fmt.Errorf("unexpected entry %s", name)
			}
			data, err := io.ReadAll(tr)
			if err != nil {
				return m, sum, err
			}
			if h.File != nil {
				if err := h.File(ctx, tx, backend, id, data); err != nil {
					return m, sum, fmt.Errorf("restore asset %s: %w", id, err)
				}
			}
			sum.Files++
			if sum.Files%100 == 0 {
				say("restored %d files", sum.Files)
			}
		case name == "end.json":
			if err := finish(); err != nil {
				return m, sum, err
			}
			var end Summary
			if err := json.NewDecoder(tr).Decode(&end); err != nil {
				return m, sum, err
			}
			sum.Missing, sum.MissingFiles = end.Missing, end.MissingFiles
			complete = true
		default:
			return m, sum, fmt.Errorf("unexpected entry %s", name)
		}
	}
	if err := finish(); err != nil {
		return m, sum, err
	}
	if !complete {
		return m, sum, ErrIncomplete
	}
	sum.Tables = len(m.Tables)
	// Backups that were running when this one was taken never finished.
	if slices.Contains(existing, "backup_runs") {
		if _, err := tx.Exec(ctx, `UPDATE backup_runs SET state = 'failed', error = 'interrupted by the backup it was restored from', finished_at = now()
			WHERE state = 'running'`); err != nil {
			return m, sum, err
		}
	}
	say("committing")
	if err := tx.Commit(ctx); err != nil {
		return m, sum, err
	}
	return m, sum, nil
}

// tableLoad streams one table's chunks into a single COPY.
type tableLoad struct {
	table string
	pw    *io.PipeWriter
	done  chan copyResult
}

type copyResult struct {
	rows int64
	err  error
}

func loadTable(ctx context.Context, tx pgx.Tx, t Table) *tableLoad {
	pr, pw := io.Pipe()
	l := &tableLoad{table: t.Name, pw: pw, done: make(chan copyResult, 1)}
	sql := "COPY " + pgx.Identifier{t.Name}.Sanitize() + " (" + quoteColumns(t.Columns) + ") FROM STDIN"
	go func() {
		tag, err := tx.Conn().PgConn().CopyFrom(ctx, pr, sql)
		if err != nil {
			pr.CloseWithError(err)
		}
		l.done <- copyResult{tag.RowsAffected(), err}
	}()
	return l
}

func (l *tableLoad) write(r io.Reader) error {
	if _, err := io.Copy(l.pw, r); err != nil {
		res := l.wait()
		if res.err != nil {
			return fmt.Errorf("load %s: %w", l.table, res.err)
		}
		return err
	}
	return nil
}

func (l *tableLoad) wait() copyResult {
	_ = l.pw.CloseWithError(errors.New("aborted"))
	return <-l.done
}

func (l *tableLoad) close() (int64, error) {
	_ = l.pw.Close()
	res := <-l.done
	if res.err != nil {
		return 0, fmt.Errorf("load %s: %w", l.table, res.err)
	}
	return res.rows, nil
}
