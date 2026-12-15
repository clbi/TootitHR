package db_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/clbi/tootithr/internal/db"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/testdb"
)

func TestLatest(t *testing.T) {
	if db.Latest() < 1 {
		t.Fatal("no migrations embedded")
	}
}

func TestMigrateUpDownUp(t *testing.T) {
	pool, schema := testdb.Empty(t)
	ctx := context.Background()
	if v, err := db.Version(ctx, pool, schema); err != nil || v != 0 {
		t.Fatalf("empty schema: version %d, %v", v, err)
	}
	if err := db.Migrate(ctx, pool, schema, nil); err != nil {
		t.Fatal(err)
	}
	if v, err := db.Version(ctx, pool, schema); err != nil || v != db.Latest() {
		t.Fatalf("after migrate: version %d, %v", v, err)
	}
	// Migrating again is a no-op.
	if err := db.Migrate(ctx, pool, schema, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.MigrateDownTo(ctx, pool, schema, 0, nil); err != nil {
		t.Fatal(err)
	}
	var tables int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema = $1 AND table_name <> 'goose_db_version'`, schema).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 0 {
		t.Fatalf("%d tables left after migrating down", tables)
	}
	if err := db.Migrate(ctx, pool, schema, nil); err != nil {
		t.Fatal(err)
	}
}

// A module's migration merged after a later-numbered one of another module
// is still applied (the ranges in docs/plan.md are merged in any order).
func TestMigrateOutOfOrder(t *testing.T) {
	pool, schema := testdb.Empty(t)
	ctx := context.Background()
	if err := db.Migrate(ctx, pool, schema, nil); err != nil {
		t.Fatal(err)
	}
	// Pretend 00200 had not been deployed yet when later ones were.
	if _, err := pool.Exec(ctx, `DROP TABLE vacation_balances, absences CASCADE; DELETE FROM goose_db_version WHERE version_id = 200`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool, schema, nil); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM absences`).Scan(&n); err != nil {
		t.Fatalf("absences not created: %v", err)
	}
}

func TestMigrateConcurrently(t *testing.T) {
	pool, schema := testdb.Empty(t)
	ctx := context.Background()
	errs := make(chan error, 3)
	for range 3 {
		go func() { errs <- db.Migrate(ctx, pool, schema, nil) }()
	}
	for range 3 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}

func TestCoreTables(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	q := dbq.New(pool)

	user, err := q.CreateUser(ctx, dbq.CreateUserParams{Email: "Ada@Example.com", Name: "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := q.GetUserByEmail(ctx, "ada@example.COM"); err != nil || got.ID != user.ID {
		t.Fatalf("email lookup is not case-insensitive: %v", err)
	}
	_, err = q.CreateUser(ctx, dbq.CreateUserParams{Email: "ADA@example.com"})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		t.Fatalf("duplicate email: %v", err)
	}
}

func TestWithTxRollsBackOnError(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	boom := errors.New("boom")
	err := db.WithTx(ctx, pool, func(tx pgx.Tx) error {
		if _, err := dbq.New(tx).CreateUser(ctx, dbq.CreateUserParams{Email: "gone@example.com"}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("users = %d, %v", n, err)
	}
}
