package migrate_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Samarthegde/go-painless/internal/pgtest"
	"github.com/Samarthegde/go-painless/migrate"
)

// shopMigrations are two apps: catalog's 0002 adds a foreign key into blog.
func shopMigrations() map[string][]migrate.Migration {
	return map[string][]migrate.Migration{
		"blog": {{Name: "0001_initial", Operations: []migrate.Operation{
			migrate.CreateModel{Name: "Author", Fields: []migrate.Field{
				{Name: "id", Type: migrate.Auto},
				{Name: "name", Type: migrate.Varchar, MaxLength: 50},
			}},
		}}},
		"catalog": {
			{Name: "0001_initial", Operations: []migrate.Operation{
				migrate.CreateModel{Name: "Category", Fields: []migrate.Field{
					{Name: "id", Type: migrate.Auto},
					{Name: "name", Type: migrate.Varchar, MaxLength: 50},
				}},
			}},
			{Name: "0002_product", Dependencies: []migrate.Dep{dep("blog", "0001_initial")}, Operations: []migrate.Operation{
				migrate.CreateModel{Name: "Product", Fields: []migrate.Field{
					{Name: "id", Type: migrate.Auto},
					{Name: "title", Type: migrate.Varchar, MaxLength: 100},
					{Name: "category", Type: migrate.ForeignKey, To: "catalog.Category", OnDelete: migrate.Cascade, Index: true},
					{Name: "author", Type: migrate.ForeignKey, To: "blog.Author", OnDelete: migrate.Protect, Index: true},
				}},
			}},
			{Name: "0003_note", Operations: []migrate.Operation{
				migrate.AddField{Model: "Product", Field: migrate.Field{Name: "note", Type: migrate.Text, Null: true}},
			}},
		},
	}
}

// graphOf registers apps' migrations, each depending on the one before it
// in its app as well as on what it lists.
func graphOf(t *testing.T, apps map[string][]migrate.Migration) *migrate.Graph {
	t.Helper()
	r := migrate.NewRegistry()
	for app, migrations := range apps {
		for i, m := range migrations {
			if i > 0 {
				m.Dependencies = append(m.Dependencies, dep(app, migrations[i-1].Name))
			}
			r.Register(app, m)
		}
	}
	g, err := r.Graph()
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// migrateTo runs migrate with the arguments app and name, returning its
// output and error.
func migrateTo(t *testing.T, conn *pgx.Conn, g *migrate.Graph, app, name string, planOnly bool) (string, error) {
	t.Helper()
	targets, err := migrate.Targets(g, app, name)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	e := &migrate.Executor{Graph: g, Out: &out}
	err = e.Migrate(context.Background(), conn, targets, planOnly)
	return out.String(), err
}

func mustMigrate(t *testing.T, conn *pgx.Conn, g *migrate.Graph, app, name string) string {
	t.Helper()
	out, err := migrateTo(t, conn, g, app, name, false)
	if err != nil {
		t.Fatalf("migrate %s %s: %v\n%s", app, name, err, out)
	}
	return out
}

// records lists painless_migrations in the order the migrations were applied.
func records(t *testing.T, conn *pgx.Conn) []string {
	t.Helper()
	exists := queryOne[bool](t, conn, "SELECT to_regclass('painless_migrations') IS NOT NULL")
	if !exists {
		return nil
	}
	return queryStrings(t, conn, "SELECT app || '.' || name FROM painless_migrations ORDER BY id")
}

func checkOutput(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("output:\n%s\nwant:\n%s", got, want)
	}
}

func TestMigrateAppliesInDependencyOrder(t *testing.T) {
	conn := testConn(t)
	g := graphOf(t, shopMigrations())
	checkOutput(t, mustMigrate(t, conn, g, "", ""), `Running migrations:
  Applying blog.0001_initial... OK
  Applying catalog.0001_initial... OK
  Applying catalog.0002_product... OK
  Applying catalog.0003_note... OK
`)
	checkList(t, "records", records(t, conn), []string{
		"blog.0001_initial", "catalog.0001_initial", "catalog.0002_product", "catalog.0003_note",
	})
	checkOutput(t, mustMigrate(t, conn, g, "", ""), "Running migrations:\n  No migrations to apply.\n")
}

func TestMigrateBackwards(t *testing.T) {
	conn := testConn(t)
	g := graphOf(t, shopMigrations())
	mustMigrate(t, conn, g, "blog", "")
	mustMigrate(t, conn, g, "catalog", "0001")
	before := snapshot(t, conn)

	mustMigrate(t, conn, g, "", "")
	checkOutput(t, mustMigrate(t, conn, g, "catalog", "0001"), `Running migrations:
  Unapplying catalog.0003_note... OK
  Unapplying catalog.0002_product... OK
`)
	if got := snapshot(t, conn); got != before {
		t.Errorf("rolling back to catalog 0001 did not restore the catalog:\ngot:\n%s\n\nwant:\n%s", got, before)
	}
	checkList(t, "records after rollback", records(t, conn), []string{"blog.0001_initial", "catalog.0001_initial"})

	mustMigrate(t, conn, g, "catalog", "zero")
	if got := queryStrings(t, conn, `SELECT tablename FROM pg_tables
		WHERE schemaname = current_schema() AND tablename LIKE 'catalog%'`); len(got) != 0 {
		t.Errorf("catalog tables left after migrate catalog zero: %v", got)
	}
	checkList(t, "records after zero", records(t, conn), []string{"blog.0001_initial"})

	// Rolling back blog also rolls back the catalog migrations that depend on it.
	mustMigrate(t, conn, g, "", "")
	checkOutput(t, mustMigrate(t, conn, g, "blog", "zero"), `Running migrations:
  Unapplying catalog.0003_note... OK
  Unapplying catalog.0002_product... OK
  Unapplying blog.0001_initial... OK
`)
	checkList(t, "records after blog zero", records(t, conn), []string{"catalog.0001_initial"})
}

func TestIrreversibleRollbackChangesNothing(t *testing.T) {
	conn := testConn(t)
	apps := shopMigrations()
	apps["catalog"] = append(apps["catalog"],
		migrate.Migration{Name: "0004_x", Operations: []migrate.Operation{
			migrate.RunSQL{SQL: "UPDATE catalog_category SET name = upper(name)"},
		}},
		migrate.Migration{Name: "0005_y", Operations: []migrate.Operation{
			migrate.AddField{Model: "Category", Field: migrate.Field{Name: "slug", Type: migrate.Text, Null: true}},
		}},
	)
	g := graphOf(t, apps)
	mustMigrate(t, conn, g, "", "")
	before, beforeRecords := snapshot(t, conn), records(t, conn)

	_, err := migrateTo(t, conn, g, "catalog", "0003", false)
	var irreversible *migrate.IrreversibleError
	if !errors.As(err, &irreversible) || err.Error() != "Operation RunSQL in catalog.0004_x is not reversible" {
		t.Fatalf("error = %v, want Operation RunSQL in catalog.0004_x is not reversible", err)
	}
	if got := snapshot(t, conn); got != before {
		t.Errorf("the refused rollback changed the catalog:\n%s", got)
	}
	checkList(t, "records", records(t, conn), beforeRecords)
}

func TestFailingMigrationIsNotRecorded(t *testing.T) {
	conn := testConn(t)
	apps := shopMigrations()
	apps["catalog"] = append(apps["catalog"], migrate.Migration{Name: "0004_bad", Operations: []migrate.Operation{
		migrate.AddField{Model: "Category", Field: migrate.Field{Name: "slug", Type: migrate.Text, Null: true}},
		migrate.RunSQL{SQL: "SELECT * FROM no_such_table"},
	}})
	g := graphOf(t, apps)
	out, err := migrateTo(t, conn, g, "", "", false)
	if err == nil || !strings.Contains(err.Error(), "Applying catalog.0004_bad: Raw SQL operation: ") {
		t.Fatalf("error = %v, want one naming catalog.0004_bad", err)
	}
	if !strings.HasSuffix(out, "  Applying catalog.0003_note... OK\n  Applying catalog.0004_bad... FAILED\n") {
		t.Errorf("output:\n%s", out)
	}
	checkList(t, "records", records(t, conn), []string{
		"blog.0001_initial", "catalog.0001_initial", "catalog.0002_product", "catalog.0003_note",
	})
	checkList(t, "catalog_category columns", columns(t, conn, "catalog_category"), []string{
		"id bigint NOT NULL", "name character varying(50) NOT NULL",
	})
}

func TestRunGoRunsInsideTheTransaction(t *testing.T) {
	conn := testConn(t)
	other := sameSchemaConn(t, conn)
	var seenInside, seenOutside int64
	apps := shopMigrations()
	apps["catalog"] = append(apps["catalog"], migrate.Migration{Name: "0004_data", Operations: []migrate.Operation{
		migrate.RunGo{Code: func(ctx context.Context, tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "INSERT INTO catalog_category (name) VALUES ('from go')"); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM catalog_category").Scan(&seenInside); err != nil {
				return err
			}
			return other.QueryRow(ctx, "SELECT count(*) FROM catalog_category").Scan(&seenOutside)
		}},
		migrate.RunSQL{SQL: "SELECT * FROM no_such_table"},
	}})
	g := graphOf(t, apps)
	if _, err := migrateTo(t, conn, g, "", "", false); err == nil {
		t.Fatal("migrate succeeded, want the RunSQL to fail")
	}
	if seenInside != 1 || seenOutside != 0 {
		t.Errorf("RunGo saw %d rows itself and %d from another connection, want 1 and 0", seenInside, seenOutside)
	}
	if got := queryOne[int64](t, conn, "SELECT count(*) FROM catalog_category"); got != 0 {
		t.Errorf("RunGo's row survived the failed migration: %d rows", got)
	}
}

// sameSchemaConn opens another connection that sees conn's tables.
func sameSchemaConn(t *testing.T, conn *pgx.Conn) *pgx.Conn {
	t.Helper()
	ctx := context.Background()
	schemaName := queryOne[string](t, conn, "SELECT current_schema()")
	other, err := pgx.Connect(ctx, pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := other.Close(context.Background()); err != nil {
			t.Errorf("closing connection: %v", err)
		}
	})
	if _, err := other.Exec(ctx, "SET search_path TO "+pgx.Identifier{schemaName}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	return other
}

func TestConcurrentMigrateRunsOnce(t *testing.T) {
	first := testConn(t)
	second := sameSchemaConn(t, first)
	watcher := sameSchemaConn(t, first)
	started, release := make(chan struct{}), make(chan struct{})
	apps := shopMigrations()
	apps["blog"][0].Operations = append(apps["blog"][0].Operations, migrate.RunGo{
		Code: func(context.Context, pgx.Tx) error {
			close(started)
			<-release
			return nil
		},
	})
	g := graphOf(t, apps)

	var wg sync.WaitGroup
	var firstOut, secondOut bytes.Buffer
	var firstErr, secondErr error
	all, err := migrate.Targets(g, "", "")
	if err != nil {
		t.Fatal(err)
	}
	wg.Go(func() {
		firstErr = (&migrate.Executor{Graph: g, Out: &firstOut}).Migrate(context.Background(), first, all, false)
	})
	<-started // the first run holds the lock and is inside blog.0001
	wg.Go(func() {
		secondErr = (&migrate.Executor{Graph: g, Out: &secondOut}).Migrate(context.Background(), second, all, false)
	})
	waitForLockWaiter(t, watcher)
	close(release)
	wg.Wait()

	if firstErr != nil || secondErr != nil {
		t.Fatalf("errors: first %v, second %v", firstErr, secondErr)
	}
	if !strings.Contains(firstOut.String(), "Applying catalog.0003_note... OK") {
		t.Errorf("first run output:\n%s", firstOut.String())
	}
	checkOutput(t, secondOut.String(), "Waiting for another migrate to finish...\nRunning migrations:\n  No migrations to apply.\n")
	checkList(t, "records", records(t, first), []string{
		"blog.0001_initial", "catalog.0001_initial", "catalog.0002_product", "catalog.0003_note",
	})
}

// waitForLockWaiter waits until a session is blocked on an advisory lock.
func waitForLockWaiter(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if queryOne[int64](t, conn, "SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted") > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the second migrate never waited for the lock")
}

func TestConflictRunsNothing(t *testing.T) {
	conn := testConn(t)
	apps := shopMigrations()
	apps["catalog"] = apps["catalog"][:2]
	g := graphOf(t, apps)
	r := migrate.NewRegistry()
	for _, d := range g.Order() {
		r.Register(d.App, *g.Migration(d))
	}
	r.Register("catalog", migrate.Migration{Name: "0002_other", Dependencies: []migrate.Dep{dep("catalog", "0001_initial")}})
	conflicted, err := r.Graph()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err = (&migrate.Executor{Graph: conflicted, Out: &out}).Migrate(context.Background(), conn, nil, false)
	var conflict *migrate.ConflictError
	if !errors.As(err, &conflict) || !strings.Contains(err.Error(), "(0002_other, 0002_product in catalog)") {
		t.Fatalf("error = %v, want a conflict naming 0002_other and 0002_product", err)
	}
	if got := snapshot(t, conn); got != "" {
		t.Errorf("a conflicted migrate changed the database:\n%s", got)
	}
}

func TestPlanOnly(t *testing.T) {
	conn := testConn(t)
	g := graphOf(t, shopMigrations())
	out, err := migrateTo(t, conn, g, "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	checkOutput(t, out, `Planned operations:
blog.0001_initial
    Create model Author
catalog.0001_initial
    Create model Category
catalog.0002_product
    Create model Product
catalog.0003_note
    Add field note to product
`)
	if got := snapshot(t, conn); got != "" {
		t.Errorf("--plan changed the database:\n%s", got)
	}

	mustMigrate(t, conn, g, "", "")
	out, err = migrateTo(t, conn, g, "catalog", "0002", true)
	if err != nil {
		t.Fatal(err)
	}
	checkOutput(t, out, "Planned operations:\ncatalog.0003_note\n    Undo Add field note to product\n")
	out, err = migrateTo(t, conn, g, "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	checkOutput(t, out, "Planned operations:\n  No planned migration operations.\n")
}

func TestInconsistentHistory(t *testing.T) {
	conn := testConn(t)
	g := graphOf(t, shopMigrations())
	mustMigrate(t, conn, g, "catalog", "0001")
	if _, err := conn.Exec(context.Background(),
		"INSERT INTO painless_migrations (app, name, applied_at) VALUES ('catalog', '0002_product', now())"); err != nil {
		t.Fatal(err)
	}
	_, err := migrateTo(t, conn, g, "", "", false)
	want := "inconsistent migration history: catalog.0002_product is applied before its dependency blog.0001_initial"
	if err == nil || err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
}

func TestTargets(t *testing.T) {
	g := graphOf(t, shopMigrations())
	tests := []struct {
		app, name string
		want      []migrate.Dep
		err       string
	}{
		{want: []migrate.Dep{dep("blog", "0001_initial"), dep("catalog", "0003_note")}},
		{app: "catalog", want: []migrate.Dep{dep("catalog", "0003_note")}},
		{app: "catalog", name: "zero", want: []migrate.Dep{dep("catalog", migrate.Zero)}},
		{app: "catalog", name: "0002", want: []migrate.Dep{dep("catalog", "0002_product")}},
		{app: "catalog", name: "0009", err: "Cannot find a migration matching '0009' from app 'catalog'."},
		{app: "shop", err: "App 'shop' does not have migrations."},
	}
	for _, tt := range tests {
		got, err := migrate.Targets(g, tt.app, tt.name)
		switch {
		case tt.err != "" && (err == nil || err.Error() != tt.err):
			t.Errorf("Targets(%q, %q) error = %v, want %q", tt.app, tt.name, err, tt.err)
		case tt.err == "" && (err != nil || !slices.Equal(got, tt.want)):
			t.Errorf("Targets(%q, %q) = %v, %v; want %v", tt.app, tt.name, got, err, tt.want)
		}
	}
}
