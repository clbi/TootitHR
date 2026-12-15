package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/clbi/tootithr/internal/db"
	"github.com/clbi/tootithr/internal/testdb"
)

// syncBuffer is a bytes.Buffer safe for the server goroutine to write.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestRunVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"version"}, envOf(nil), &out, &errOut, nil); code != 0 {
		t.Fatalf("exit code = %d, stderr %q", code, errOut.String())
	}
	if !strings.HasPrefix(out.String(), "tootithr ") {
		t.Errorf("output = %q, want it to start with \"tootithr \"", out.String())
	}
}

func TestRunUnknownCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"nope"}, envOf(nil), &out, &errOut, nil); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), "usage") {
		t.Errorf("stderr = %q, want usage", errOut.String())
	}
}

func TestRunBadConfig(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"serve"}, envOf(nil), &out, &errOut, nil); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "TOOTITHR_DATABASE_URL") {
		t.Errorf("stderr = %q", errOut.String())
	}
}

// TestServeAndShutdown starts the real server against the test database,
// checks the health endpoints and stops it the way SIGTERM does.
func TestServeAndShutdown(t *testing.T) {
	url := testdb.URL(t)
	schema := testdb.Schema(t)
	env := envOf(map[string]string{
		"TOOTITHR_DATABASE_URL":    url,
		"TOOTITHR_DATABASE_SCHEMA": schema,
		"TOOTITHR_HTTP_ADDR":       "127.0.0.1:0",
		"TOOTITHR_LOG_FORMAT":      "text",
	})
	t.Cleanup(func() { dropSchema(t, url, schema) })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan string, 1)
	done := make(chan int, 1)
	var out syncBuffer
	go func() { done <- run(ctx, nil, env, &out, &out, ready) }()

	var addr string
	select {
	case addr = <-ready:
	case code := <-done:
		t.Fatalf("server exited with %d: %s", code, out.String())
	case <-time.After(30 * time.Second):
		t.Fatal("server did not start")
	}

	for _, path := range []string{"/healthz", "/readyz"} {
		res, err := http.Get("http://" + addr + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Errorf("%s: %d %s", path, res.StatusCode, body)
		}
	}

	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit code %d: %s", code, out.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("server did not shut down")
	}
	if !strings.Contains(out.String(), "stopped") {
		t.Errorf("log = %s", out.String())
	}

	// With migrations already applied, `tootithr migrate` is a no-op.
	var migOut bytes.Buffer
	if code := run(context.Background(), []string{"migrate"}, env, &migOut, &migOut, nil); code != 0 {
		t.Fatalf("migrate exit code %d: %s", code, migOut.String())
	}
}

func dropSchema(t *testing.T, url, schema string) {
	t.Helper()
	pool, err := db.Open(context.Background(), url, "public")
	if err != nil {
		t.Log(err)
		return
	}
	defer pool.Close()
	_, _ = pool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
}

func TestBackupCommand(t *testing.T) {
	url := testdb.URL(t)
	src, dst := testdb.Schema(t), testdb.Schema(t)
	t.Cleanup(func() { dropSchema(t, url, src); dropSchema(t, url, dst) })
	dir := t.TempDir()
	envFor := func(schema string) func(string) string {
		return envOf(map[string]string{
			"TOOTITHR_DATABASE_URL":      url,
			"TOOTITHR_DATABASE_SCHEMA":   schema,
			"TOOTITHR_LOG_FORMAT":        "text",
			"TOOTITHR_BACKUP_TARGET":     "folder",
			"TOOTITHR_BACKUP_DIR":        dir,
			"TOOTITHR_BACKUP_PASSPHRASE": "a long enough passphrase",
		})
	}
	ctx := context.Background()
	var out bytes.Buffer
	if code := run(ctx, []string{"migrate"}, envFor(src), &out, &out, nil); code != 0 {
		t.Fatalf("migrate: %s", out.String())
	}
	out.Reset()
	if code := run(ctx, []string{"backup", "run"}, envFor(src), &out, &out, nil); code != 0 {
		t.Fatalf("backup run: %s", out.String())
	}
	_, after, ok := strings.Cut(out.String(), "done: ")
	if !ok {
		t.Fatalf("backup run output: %s", out.String())
	}
	name, _, _ := strings.Cut(after, ",")
	out.Reset()
	if code := run(ctx, []string{"backup", "list"}, envFor(src), &out, &out, nil); code != 0 || !strings.Contains(out.String(), name) {
		t.Fatalf("backup list: %s", out.String())
	}
	out.Reset()
	if code := run(ctx, []string{"backup", "restore", "--name", name}, envFor(dst), &out, &out, nil); code != 0 || !strings.Contains(out.String(), "restored the backup") {
		t.Fatalf("backup restore: %s", out.String())
	}
	out.Reset()
	if code := run(ctx, []string{"backup", "nope"}, envFor(src), &out, &out, nil); code == 0 {
		t.Fatal("unknown backup command accepted")
	}
}
