// Package testdb gives integration tests an isolated, migrated schema.
//
// Tests are skipped unless TOOTITHR_TEST_DATABASE_URL is set; CI sets it.
// Locally: docker compose up -d postgres, then
// TOOTITHR_TEST_DATABASE_URL=postgres://tootithr:tootithr@localhost:5432/tootithr?sslmode=disable make test-go
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/clbi/tootithr/internal/db"
)

// URL returns the test database URL, or skips the test when none is set.
func URL(t testing.TB) string {
	t.Helper()
	url := os.Getenv("TOOTITHR_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TOOTITHR_TEST_DATABASE_URL not set")
	}
	return url
}

// New returns a pool bound to a fresh schema with all migrations applied.
// The schema is dropped when the test ends.
func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	pool, schema := Empty(t)
	if err := db.Migrate(context.Background(), pool, schema, nil); err != nil {
		t.Fatal(err)
	}
	return pool
}

// Empty returns a pool bound to a fresh, empty schema, and the schema's
// name. The schema is dropped when the test ends.
func Empty(t testing.TB) (*pgxpool.Pool, string) {
	t.Helper()
	url := URL(t)
	schema := Schema(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, url, schema)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		pool.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		pool.Close()
	})
	return pool, schema
}

// Schema returns a random schema name for one test.
func Schema(t testing.TB) string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "test_" + hex.EncodeToString(b)
}
