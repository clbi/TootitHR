package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/db"
	"github.com/clbi/tootithr/internal/testdb"
)

const pass = "a long enough passphrase"

func TestMain(m *testing.M) {
	workFactor = 10
	os.Exit(m.Run())
}

func TestOrder(t *testing.T) {
	list := []Table{{Name: "file_updates"}, {Name: "files"}, {Name: "projects"}, {Name: "teams"}, {Name: "users"}}
	deps := map[string][]string{
		"file_updates": {"files", "users"},
		"files":        {"projects", "files"}, // self reference
		"projects":     {"teams"},
		"teams":        {"users"},
	}
	var got []string
	for _, t := range order(list, deps) {
		got = append(got, t.Name)
	}
	pos := map[string]int{}
	for i, n := range got {
		pos[n] = i
	}
	for child, parents := range deps {
		for _, p := range parents {
			if p != child && pos[p] > pos[child] {
				t.Fatalf("order %v: %s before %s", got, child, p)
			}
		}
	}
	if len(got) != len(list) {
		t.Fatalf("order: %v", got)
	}
	if n := len(order([]Table{{Name: "a"}, {Name: "b"}}, map[string][]string{"a": {"b"}, "b": {"a"}})); n != 2 {
		t.Fatalf("cycle: %d tables", n)
	}
}

func TestSchedule(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if got := Slot(2, at("2026-12-08T01:59:00Z")); !got.Equal(at("2026-12-07T02:00:00Z")) {
		t.Fatalf("before the hour: %s", got)
	}
	if got := Slot(2, at("2026-12-08T02:00:00Z")); !got.Equal(at("2026-12-08T02:00:00Z")) {
		t.Fatalf("at the hour: %s", got)
	}
	if got := Next(2, at("2026-12-08T10:00:00Z")); !got.Equal(at("2026-12-09T02:00:00Z")) {
		t.Fatalf("next: %s", got)
	}
}

func TestFolder(t *testing.T) {
	ctx := context.Background()
	f := Folder(t.TempDir())
	if err := f.Put(ctx, "backups/x/part-00001.age", "", []byte("hi")); err != nil {
		t.Fatal(err)
	}
	if b, err := f.Get(ctx, "backups/x/part-00001.age"); err != nil || string(b) != "hi" {
		t.Fatalf("get: %q %v", b, err)
	}
	for _, bad := range []string{"../x", "/etc/passwd"} {
		if err := f.Put(ctx, bad, "", nil); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
	if err := f.Delete(ctx, "backups/x/part-00001.age"); err != nil {
		t.Fatal(err)
	}
	if err := f.Delete(ctx, "backups/x/part-00001.age"); err != nil {
		t.Fatalf("delete twice: %v", err)
	}
	if _, err := os.Stat(filepath.Join(string(f), "backups", "x")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty folder left: %v", err)
	}
}

func TestEncryptAndParts(t *testing.T) {
	var enc bytes.Buffer
	w, err := Encrypt(&enc, pass)
	if err != nil {
		t.Fatal(err)
	}
	plain := bytes.Repeat([]byte("TootitHR backup "), 5000)
	w.Write(plain)
	w.Close()
	if _, err := Decrypt(bytes.NewReader(enc.Bytes()), "another passphrase!"); err == nil || !strings.Contains(err.Error(), "wrong passphrase") {
		t.Fatalf("wrong passphrase: %v", err)
	}

	// Split into parts on disk, as the target holds them, and read back.
	dir := t.TempDir()
	data := enc.Bytes()
	for i, n := 0, 1; i < len(data); i, n = i+1000, n+1 {
		os.WriteFile(filepath.Join(dir, partName(n)), data[i:min(i+1000, len(data))], 0o600)
	}
	rc, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Decrypt(rc, pass)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("round trip: %v, %d bytes", err, len(got))
	}

	// A missing part is noticed.
	os.Remove(filepath.Join(dir, partName(2)))
	rc, _ = Open(dir)
	if r, err := Decrypt(rc, pass); err == nil {
		if _, err := io.ReadAll(r); err == nil {
			t.Fatal("read a backup with a missing part")
		}
	}

	// With an index, a damaged part is named.
	pw := &partWriter{ctx: context.Background(), t: Folder(dir), name: "x", size: 1000}
	pw.Write(data)
	pw.flush()
	idx := `{"parts":[`
	for i, p := range pw.parts {
		if i > 0 {
			idx += ","
		}
		idx += fmt.Sprintf(`{"name":%q,"size":%d,"sha256":%q}`, p.Name, p.Size, p.SHA256)
	}
	idx += `]}`
	sub := filepath.Join(dir, "backups", "x")
	os.WriteFile(filepath.Join(sub, "index.json"), []byte(idx), 0o600)
	b, _ := os.ReadFile(filepath.Join(sub, partName(1)))
	b[100] ^= 1
	os.WriteFile(filepath.Join(sub, partName(1)), b, 0o600)
	rc, _ = Open(sub)
	if _, err := io.ReadAll(rc); err == nil || !strings.Contains(err.Error(), "part-00001.age is damaged") {
		t.Fatalf("damaged part: %v", err)
	}
}

// seed fills a migrated schema with a user and enough audit history to
// span several backup parts.
func seed(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO users (id, email, name) VALUES ('00000000-0000-0000-0000-000000000001', 'a@example.com', 'Ada')`,
		`INSERT INTO audit_log (actor_id, action, details) SELECT '00000000-0000-0000-0000-000000000001', 'test.' || g, jsonb_build_object('n', md5(g::text)) FROM generate_series(1, 2000) g`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func TestBackupAndRestore(t *testing.T) {
	ctx := context.Background()
	src := testdb.New(t)
	seed(t, src)
	dir := t.TempDir()
	svc := &Service{Pool: src, Target: Folder(dir), TargetName: "folder", Passphrase: pass, Keep: 2, Hour: 2,
		Version: "test", PartSize: 4096}

	run, err := svc.RunNow(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if run.State != StateSucceeded || run.Parts < 2 || run.Files != 0 || run.Missing != 0 || run.Rows < 2000 {
		t.Fatalf("run: %+v", run)
	}
	// A second backup cannot start while one runs.
	if _, err := src.Exec(ctx, `INSERT INTO backup_runs (name, trigger, state, target) VALUES ('busy', 'manual', 'running', 'folder')`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RunNow(ctx); !errors.Is(err, ErrRunning) {
		t.Fatalf("second run: %v", err)
	}
	// Until it has been quiet for too long.
	if _, err := src.Exec(ctx, `UPDATE backup_runs SET updated_at = now() - interval '1 hour' WHERE name = 'busy'`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RunNow(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(t, src, `SELECT count(*) FROM backup_runs WHERE name = 'busy' AND state = 'failed'`); n != 1 {
		t.Fatal("stale run not failed")
	}

	// Restore into an empty schema.
	dst, schema := testdb.Empty(t)
	open := func() (io.ReadCloser, error) { return OpenTarget(ctx, svc.Target, run.Name) }
	rep, err := RestoreDatabase(ctx, dst, open, RestoreOptions{Schema: schema, Passphrase: pass})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Migrated != db.Latest() || rep.Summary.Missing != 0 {
		t.Fatalf("report: %+v", rep)
	}
	for _, q := range []string{
		`SELECT count(*) FROM users`, `SELECT count(*) FROM audit_log WHERE action LIKE 'test.%'`,
	} {
		if got, want := count(t, dst, q), count(t, src, q); got != want {
			t.Errorf("%s: %d, want %d", q, got, want)
		}
	}
	// Identity sequences go on after the restored rows.
	if _, err := dst.Exec(ctx, `INSERT INTO audit_log (action) VALUES ('after.restore')`); err != nil {
		t.Fatalf("insert after restore: %v", err)
	}

	// A database with data is refused without Replace, and the wrong
	// passphrase changes nothing.
	if _, err := RestoreDatabase(ctx, dst, open, RestoreOptions{Schema: schema, Passphrase: pass}); err == nil || !strings.Contains(err.Error(), "--replace") {
		t.Fatalf("restore over data: %v", err)
	}
	if _, err := RestoreDatabase(ctx, dst, open, RestoreOptions{Schema: schema, Passphrase: "wrong passphrase!!", Replace: true}); err == nil {
		t.Fatal("wrong passphrase accepted")
	}
	if n := count(t, dst, `SELECT count(*) FROM audit_log WHERE action = 'after.restore'`); n != 1 {
		t.Fatalf("audit rows after refused restores: %d", n)
	}
	// With Replace everything is replaced.
	if _, err = RestoreDatabase(ctx, dst, open, RestoreOptions{Schema: schema, Passphrase: pass, Replace: true}); err != nil {
		t.Fatal(err)
	}
	if count(t, dst, `SELECT count(*) FROM audit_log WHERE action = 'after.restore'`) != 0 {
		t.Fatal("replace kept rows")
	}

	// Retention keeps the newest two successful backups.
	if _, err := svc.RunNow(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(t, src, `SELECT count(*) FROM backup_runs WHERE deleted_at IS NOT NULL AND name = $1`, run.Name); n != 1 {
		t.Fatal("oldest backup not pruned")
	}
	if _, err := os.Stat(filepath.Join(dir, "backups", run.Name)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pruned backup still on disk: %v", err)
	}
	runs, err := svc.List(ctx, 10)
	if err != nil || len(runs) != 4 {
		t.Fatalf("list: %d %v", len(runs), err)
	}
}

func TestDue(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	svc := &Service{Pool: pool, Target: Folder(t.TempDir()), TargetName: "folder", Passphrase: pass, Keep: 7, Hour: 2,
		Background: ctx}
	day := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	// Outside the window nothing starts.
	if started, err := svc.Due(ctx, day.Add(9*time.Hour)); err != nil || started {
		t.Fatalf("late: %v %v", started, err)
	}
	// The run records the real start time; Due compares it with the slot,
	// so test with now as the clock.
	now := time.Now().UTC()
	svc.Hour = now.Hour()
	if started, err := svc.Due(ctx, now); err != nil || !started {
		t.Fatalf("due: %v %v", started, err)
	}
	if started, err := svc.Due(ctx, now); err != nil || started {
		t.Fatalf("twice: %v %v", started, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for count(t, pool, `SELECT count(*) FROM backup_runs WHERE state = 'running'`) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("scheduled backup did not finish")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if n := count(t, pool, `SELECT count(*) FROM backup_runs WHERE trigger = 'scheduled' AND state = 'succeeded'`); n != 1 {
		t.Fatalf("scheduled runs: %d", n)
	}
}
