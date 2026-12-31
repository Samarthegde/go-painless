package rest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/internal/pgtest"
	"github.com/Samarthegde/go-painless/migrate"
	"github.com/Samarthegde/go-painless/schema"
)

// testApp is the test models' app label.
const testApp = "shop"

var schemaCount atomic.Int64

// testDB returns a pool on a fresh Postgres schema of the test's own, whose
// tables were made by running the test app's initial migration, as
// makemigrations would write it.
func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return migratedDB(t, initialMigrations(t))
}

// migratedDB returns a pool on a fresh Postgres schema of the test's own,
// whose tables were made by running migrations.
func migratedDB(t *testing.T, migrations *migrate.Registry) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	u := schemaURL(t, fmt.Sprintf("rest_test_%d", schemaCount.Add(1)))
	g, err := migrations.Graph()
	if err != nil {
		t.Fatal(err)
	}
	targets, err := migrate.Targets(g, "", "")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&migrate.Executor{Graph: g, Out: io.Discard}).Migrate(ctx, conn, targets, false); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(ctx); err != nil {
		t.Fatal(err)
	}
	pool, err := painless.Connect(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// initialMigrations returns the test app's initial migration.
func initialMigrations(t *testing.T) *migrate.Registry {
	t.Helper()
	return appMigrations(t, testApp, testModels()...)
}

// appMigrations returns an app's initial migration, made by the autodetector
// from its models.
func appMigrations(t *testing.T, label string, models ...any) *migrate.Registry {
	t.Helper()
	reg, err := schema.Build(schema.AppSpec{Label: label, Models: models})
	if err != nil {
		t.Fatal(err)
	}
	empty, err := migrate.NewRegistry().Graph()
	if err != nil {
		t.Fatal(err)
	}
	a := &migrate.Autodetector{Graph: empty, Models: migrate.FromRegistry(reg), Apps: reg.Apps(), Questioner: migrate.NonInteractiveQuestioner{}}
	changes, err := a.Changes(nil, "")
	if err != nil {
		t.Fatal(err)
	}
	r := migrate.NewRegistry()
	for _, m := range changes {
		r.Register(m.App(), *m)
	}
	return r
}

// schemaURL creates a schema named name in the test database and returns a
// URL whose search_path is that schema.
func schemaURL(t *testing.T, name string) string {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(ctx); err != nil {
			t.Errorf("closing connection: %v", err)
		}
	}()
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", name)
	u.RawQuery = q.Encode()
	return u.String()
}

// queryCounter is a pgx tracer that counts the statements sent.
type queryCounter struct{ n atomic.Int64 }

func (c *queryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}

func (c *queryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// counting returns a pool on db's database whose statements are counted.
func counting(t *testing.T, db *pgxpool.Pool) (*pgxpool.Pool, *queryCounter) {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(db.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	c := &queryCounter{}
	cfg.ConnConfig.Tracer = c
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.n.Store(0)
	return pool, c
}

// queries runs fn and returns how many statements it sent.
func (c *queryCounter) queries(fn func()) int64 {
	before := c.n.Load()
	fn()
	return c.n.Load() - before
}

// assertJSON fails the test unless got is the JSON document want, compared
// as values, so key order and spacing don't matter.
func assertJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	if !jsonEqual(t, got, []byte(want)) {
		t.Errorf("body\n  %s\nwant\n  %s", got, want)
	}
}

// jsonEqual reports whether a and b hold the same JSON value. Numbers are
// compared as written, so 10 and 10.0 differ.
func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	decode := func(data []byte) any {
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			t.Fatalf("invalid JSON %q: %v", data, err)
		}
		return v
	}
	return reflect.DeepEqual(decode(a), decode(b))
}

func TestTestDB(t *testing.T) {
	db := testDB(t)
	counted, c := counting(t, db)
	ctx := context.Background()
	if n := c.queries(func() {
		count, err := painless.Objects[Product](counted).Count(ctx)
		if err != nil || count != 0 {
			t.Errorf("Count: %d, %v; want 0, nil", count, err)
		}
	}); n != 1 {
		t.Errorf("Count sent %d statements; want 1", n)
	}
	for _, table := range []string{"shop_category", "shop_tag", "shop_product", "shop_product_tags",
		"shop_sample", "shop_sample_tags", "shop_orderitem", "shop_listing", "shop_bundle", "shop_bundle_tags"} {
		var exists bool
		if err := db.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil || !exists {
			t.Errorf("table %s: exists %v, error %v; want it made by the migration", table, exists, err)
		}
	}
}
