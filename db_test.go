package painless

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Samarthegde/go-painless/internal/pgtest"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

// connect opens a pool to the test package's database, closed when the test
// ends.
func connect(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := Connect(context.Background(), pgtest.URL(t))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestConnect(t *testing.T) {
	pool := connect(t)
	var version string
	if err := pool.QueryRow(context.Background(), "SHOW server_version").Scan(&version); err != nil {
		t.Fatalf("query through the pool: %v", err)
	}
	if version == "" {
		t.Error("server_version is empty")
	}
}

func TestConnectFailsWhenTheDatabaseDoesNotAnswer(t *testing.T) {
	_, err := Connect(context.Background(), "postgres://nobody:secret@127.0.0.1:1/missing?connect_timeout=2")
	if err == nil || !strings.HasPrefix(err.Error(), "painless: connect:") {
		t.Errorf("Connect to a closed port: error = %v, want a painless: connect: error", err)
	}
	if err != nil && strings.Contains(err.Error(), "secret") {
		t.Errorf("Connect error shows the password: %v", err)
	}
	if _, err := Connect(context.Background(), "not a url ::"); err == nil {
		t.Error("Connect with a malformed URL succeeded")
	}
}

// Begin on a transaction is a savepoint, which Atomic relies on for nesting.
func TestPoolAndTransactionShareTheDBInterface(t *testing.T) {
	ctx := context.Background()
	var db DB = connect(t)
	if _, err := db.Exec(ctx, "CREATE TABLE dbtest_note (body text NOT NULL)"); err != nil {
		t.Fatal(err)
	}

	outer, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var tx DB = outer
	if _, err := tx.Exec(ctx, "INSERT INTO dbtest_note VALUES ('kept')"); err != nil {
		t.Fatal(err)
	}
	inner, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inner.Exec(ctx, "INSERT INTO dbtest_note VALUES ('dropped')"); err != nil {
		t.Fatal(err)
	}
	if err := inner.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := outer.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	rows, err := db.Query(ctx, "SELECT body FROM dbtest_note ORDER BY body")
	if err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for rows.Next() {
		var b string
		if err := rows.Scan(&b); err != nil {
			t.Fatal(err)
		}
		bodies = append(bodies, b)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if strings.Join(bodies, ",") != "kept" {
		t.Errorf("rows after savepoint rollback = %v, want only [kept]", bodies)
	}
}
