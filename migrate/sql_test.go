package migrate_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Samarthegde/go-painless/internal/pgtest"
	"github.com/Samarthegde/go-painless/migrate"
	"github.com/Samarthegde/go-painless/schema"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func sqlOf(plans []migrate.OperationPlan) []string {
	var stmts []string
	for _, p := range plans {
		for _, s := range p.Steps {
			stmts = append(stmts, s.SQL)
		}
	}
	return stmts
}

func checkSQL(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got SQL:\n%s\n\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func forwardSQL(t *testing.T, app string, before []migrate.Operation, ops ...migrate.Operation) []string {
	t.Helper()
	m, s := registered(t, app, before, migrate.Migration{Name: "0002_x", Operations: ops})
	plans, _, err := m.Forwards(s)
	if err != nil {
		t.Fatal(err)
	}
	return sqlOf(plans)
}

func TestCreateModelSQL(t *testing.T) {
	category := migrate.CreateModel{Name: "Category", Fields: []migrate.Field{{Name: "id", Type: migrate.Auto}}}
	got := forwardSQL(t, "shop", []migrate.Operation{category}, migrate.CreateModel{
		Name: "Item",
		Fields: []migrate.Field{
			{Name: "id", Type: migrate.Auto},
			{Name: "name", Type: migrate.Varchar, MaxLength: 50, Unique: true},
			{Name: "category", Type: migrate.ForeignKey, To: "shop.Category", OnDelete: migrate.Protect, Index: true},
			{Name: "order", Type: migrate.BigInt, Default: 0},
			{Name: "note", Type: migrate.Text, Null: true, Default: "it's \\ fine"},
		},
		UniqueTogether: [][]string{{"category", "order"}},
	})
	checkSQL(t, got, []string{
		`CREATE TABLE "shop_item" (
    "id" bigserial NOT NULL PRIMARY KEY,
    "name" varchar(50) NOT NULL,
    "category_id" bigint NOT NULL,
    "order" bigint DEFAULT 0 NOT NULL,
    "note" text DEFAULT E'it''s \\ fine' NULL,
    CONSTRAINT "` + schema.ConstraintName("shop_item", []string{"name"}, "_uniq") + `" UNIQUE ("name"),
    CONSTRAINT "` + schema.ConstraintName("shop_item", []string{"category_id"}, "_fk") +
			`" FOREIGN KEY ("category_id") REFERENCES "shop_category" ("id") ON DELETE RESTRICT,
    CONSTRAINT "` + schema.ConstraintName("shop_item", []string{"category_id", "order"}, "_uniq") +
			`" UNIQUE ("category_id", "order")
)`,
		`CREATE INDEX "` + schema.ConstraintName("shop_item", []string{"category_id"}, "") + `" ON "shop_item" ("category_id")`,
	})
}

func TestAddFieldSQL(t *testing.T) {
	got := forwardSQL(t, "shop", baseOps(),
		migrate.AddField{Model: "Item", Field: migrate.Field{Name: "stock", Type: migrate.BigInt}, OneOffDefault: 5},
		migrate.AddField{Model: "Item", Field: migrate.Field{Name: "ratio", Type: migrate.Double, Default: 0.5, Unique: true}},
	)
	checkSQL(t, got, []string{
		`ALTER TABLE "shop_item" ADD COLUMN "stock" bigint DEFAULT 5 NOT NULL`,
		`ALTER TABLE "shop_item" ALTER COLUMN "stock" DROP DEFAULT`,
		`ALTER TABLE "shop_item" ADD COLUMN "ratio" double precision DEFAULT 0.5 NOT NULL`,
		`ALTER TABLE "shop_item" ADD CONSTRAINT "` + schema.ConstraintName("shop_item", []string{"ratio"}, "_uniq") +
			`" UNIQUE ("ratio")`,
	})
}

func TestAlterFieldSQL(t *testing.T) {
	before := append(baseOps(), migrate.AddField{Model: "Item", Field: migrate.Field{Name: "note", Type: migrate.Text, Null: true}})
	fk := schema.ConstraintName("shop_item", []string{"tag_id"}, "_fk")
	got := forwardSQL(t, "shop", before,
		migrate.AlterField{Model: "Item", Field: migrate.Field{Name: "title", Type: migrate.Varchar, MaxLength: 200, Unique: true, Default: "x"}},
		migrate.AlterField{Model: "Item", Field: migrate.Field{Name: "note", Type: migrate.Text}, OneOffDefault: ""},
		migrate.AlterField{Model: "Item", Field: migrate.Field{Name: "tag", Type: migrate.ForeignKey, To: "shop.Tag", OnDelete: migrate.Protect, Index: true}},
	)
	checkSQL(t, got, []string{
		`ALTER TABLE "shop_item" ALTER COLUMN "title" TYPE varchar(200) USING "title"::varchar(200)`,
		`ALTER TABLE "shop_item" ALTER COLUMN "title" SET DEFAULT 'x'`,
		`ALTER TABLE "shop_item" ADD CONSTRAINT "` + schema.ConstraintName("shop_item", []string{"title"}, "_uniq") + `" UNIQUE ("title")`,
		`UPDATE "shop_item" SET "note" = '' WHERE "note" IS NULL`,
		`ALTER TABLE "shop_item" ALTER COLUMN "note" SET NOT NULL`,
		`ALTER TABLE "shop_item" DROP CONSTRAINT "` + fk + `"`,
		`ALTER TABLE "shop_item" ADD CONSTRAINT "` + fk + `" FOREIGN KEY ("tag_id") REFERENCES "shop_tag" ("id") ON DELETE RESTRICT`,
	})
}

func TestRenameFieldSQL(t *testing.T) {
	name := func(columns []string, suffix string) string {
		return schema.ConstraintName("shop_item", columns, suffix)
	}
	got := forwardSQL(t, "shop", baseOps(),
		migrate.RenameField{Model: "Item", OldName: "tag", NewName: "label"},
		migrate.RenameField{Model: "Item", OldName: "code", NewName: "sku"},
	)
	checkSQL(t, got, []string{
		`ALTER TABLE "shop_item" RENAME COLUMN "tag_id" TO "label_id"`,
		`ALTER INDEX "` + name([]string{"tag_id"}, "") + `" RENAME TO "` + name([]string{"label_id"}, "") + `"`,
		`ALTER TABLE "shop_item" RENAME CONSTRAINT "` + name([]string{"tag_id"}, "_fk") + `" TO "` + name([]string{"label_id"}, "_fk") + `"`,
		`ALTER TABLE "shop_item" RENAME CONSTRAINT "` + name([]string{"title", "tag_id"}, "_uniq") +
			`" TO "` + name([]string{"title", "label_id"}, "_uniq") + `"`,
		// code keeps its custom column legacy_code, so renaming it changes nothing in the database.
	})
}

func TestLiterals(t *testing.T) {
	got := forwardSQL(t, "shop", baseOps(),
		migrate.AddField{Model: "Item", Field: migrate.Field{Name: "a", Type: migrate.Text, Default: "'; DROP TABLE shop_item; --"}},
		migrate.AddField{Model: "Item", Field: migrate.Field{Name: "b", Type: migrate.Boolean, Default: false}},
		migrate.AddField{Model: "Item", Field: migrate.Field{Name: "c", Type: migrate.Real, Default: 1e21}},
	)
	checkSQL(t, got, []string{
		`ALTER TABLE "shop_item" ADD COLUMN "a" text DEFAULT '''; DROP TABLE shop_item; --' NOT NULL`,
		`ALTER TABLE "shop_item" ADD COLUMN "b" boolean DEFAULT false NOT NULL`,
		`ALTER TABLE "shop_item" ADD COLUMN "c" real DEFAULT 1e+21 NOT NULL`,
	})
}

// TestJoinColumnsMatchSchema checks that migrations name join table columns
// exactly as the schema package does, which queries rely on.
func TestJoinColumnsMatchSchema(t *testing.T) {
	r := testRegistry(t)
	s := migrate.FromRegistry(r)
	ops := createOps(s, "catalog", "Category", "Tag", "Product", "OrderItem", "Shelf")
	stmts := strings.Join(forwardSQL(t, "catalog", nil, ops...), "\n")
	checked := 0
	for _, m := range r.Models() {
		for _, f := range m.Fields {
			if f.Type != schema.TypeManyToMany {
				continue
			}
			want := fmt.Sprintf("CREATE TABLE %q (\n    \"id\" bigserial NOT NULL PRIMARY KEY,\n    %q bigint NOT NULL,\n    %q bigint NOT NULL,",
				f.JoinTable, f.JoinFromColumn, f.JoinToColumn)
			if !strings.Contains(stmts, want) {
				t.Errorf("%s.%s: SQL lacks %q", m.Label(), f.Name, want)
			}
			checked++
		}
	}
	if checked != 3 {
		t.Errorf("checked %d many-to-many fields, want 3", checked)
	}
}

var schemaCount atomic.Int64

// testConn connects to the test database with a schema of its own, so tests
// don't see each other's tables.
func testConn(t *testing.T) *pgx.Conn {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("test_%d", schemaCount.Add(1))
	for _, sql := range []string{"CREATE SCHEMA " + name, "SET search_path TO " + name} {
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		ctx := context.Background()
		if _, err := conn.Exec(ctx, "DROP SCHEMA "+name+" CASCADE"); err != nil {
			t.Errorf("dropping schema %s: %v", name, err)
		}
		if err := conn.Close(ctx); err != nil {
			t.Errorf("closing connection: %v", err)
		}
	})
	return conn
}

// run executes plans in one transaction, as the executor will.
func run(ctx context.Context, conn *pgx.Conn, plans []migrate.OperationPlan) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	for _, p := range plans {
		for _, s := range p.Steps {
			if s.Code != nil {
				err = s.Code(ctx, tx)
			} else {
				_, err = tx.Exec(ctx, s.SQL)
			}
			if err != nil {
				return errors.Join(fmt.Errorf("%s: %q: %w", p.Operation.Describe(), s.SQL, err), tx.Rollback(ctx))
			}
		}
	}
	return tx.Commit(ctx)
}

// migrateForwards applies ops as one migration to a database whose models
// stand as in before, and returns the state afterwards.
func migrateForwards(t *testing.T, conn *pgx.Conn, before *migrate.State, m *migrate.Migration) *migrate.State {
	t.Helper()
	plans, after, err := m.Forwards(before)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), conn, plans); err != nil {
		t.Fatalf("%s forwards: %v", m.Key(), err)
	}
	return after
}

func queryStrings(t *testing.T, conn *pgx.Conn, sql string, args ...any) []string {
	t.Helper()
	rows, err := conn.Query(context.Background(), sql, args...)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// columns lists a table's columns as "name type NULL|NOT NULL", sorted.
func columns(t *testing.T, conn *pgx.Conn, table string) []string {
	return queryStrings(t, conn, `
		SELECT a.attname || ' ' || format_type(a.atttypid, a.atttypmod) || CASE WHEN a.attnotnull THEN ' NOT NULL' ELSE ' NULL' END
		FROM pg_attribute a
		WHERE a.attrelid = quote_ident($1)::regclass AND a.attnum > 0 AND NOT a.attisdropped
		ORDER BY a.attname`, table)
}

// constraints lists a table's constraints as Postgres describes them, sorted.
// NOT NULL constraints are left out: columns shows nullability.
func constraints(t *testing.T, conn *pgx.Conn, table string) []string {
	return queryStrings(t, conn, `
		SELECT pg_get_constraintdef(oid) FROM pg_constraint
		WHERE conrelid = quote_ident($1)::regclass AND contype <> 'n' ORDER BY 1`, table)
}

// indexes lists a table's indexes that don't back a constraint, as their
// definitions from USING on, sorted.
func indexes(t *testing.T, conn *pgx.Conn, table string) []string {
	return queryStrings(t, conn, `
		SELECT regexp_replace(indexdef, '^.* USING ', '') FROM pg_indexes
		WHERE schemaname = current_schema() AND tablename = $1
		  AND indexname NOT IN (SELECT conname FROM pg_constraint WHERE connamespace = current_schema()::regnamespace)
		ORDER BY 1`, table)
}

func checkList(t *testing.T, what string, got, want []string) {
	t.Helper()
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got  %q\n want %q", what, got, want)
	}
}

// TestCatalogMatchesModels creates the test models' tables and reads back
// what Postgres made of them (AC1).
func TestCatalogMatchesModels(t *testing.T) {
	conn := testConn(t)
	ctx := context.Background()
	r := testRegistry(t)
	long := r.Models()[5]
	ops := createOps(migrate.FromRegistry(r), "catalog", "Category", "Tag", "Product", "OrderItem", "Shelf", long.Name)
	m, before := registered(t, "catalog", nil, migrate.Migration{Name: "0002_all", Operations: ops})
	migrateForwards(t, conn, before, m)

	checkList(t, "catalog_product columns", columns(t, conn, "catalog_product"), []string{
		"id bigint NOT NULL", "title character varying(200) NOT NULL", "body text NOT NULL",
		"price double precision NOT NULL", "weight real NOT NULL", "stock bigint NOT NULL", "sold bigint NOT NULL",
		"rank integer NOT NULL", "shelf smallint NOT NULL", "in_stock boolean NOT NULL",
		"note character varying(500) NULL", "rating double precision NULL",
		"created_at timestamp with time zone NOT NULL", "updated_at timestamp with time zone NOT NULL",
		"category_id bigint NOT NULL", "legacy_code character varying(10) NOT NULL", "order bigint NOT NULL",
	})
	checkList(t, "catalog_product constraints", constraints(t, conn, "catalog_product"), []string{
		"PRIMARY KEY (id)", "UNIQUE (title)", "UNIQUE (category_id, title)",
		"FOREIGN KEY (category_id) REFERENCES catalog_category(id) ON DELETE RESTRICT",
	})
	checkList(t, "catalog_product indexes", indexes(t, conn, "catalog_product"), []string{
		"btree (rank)", "btree (in_stock)", "btree (category_id)", "btree (category_id, created_at DESC)",
	})
	var inStockDefault string
	if err := conn.QueryRow(ctx, `SELECT pg_get_expr(adbin, adrelid) FROM pg_attrdef
		WHERE adrelid = 'catalog_product'::regclass AND adnum = (SELECT attnum FROM pg_attribute
		WHERE attrelid = 'catalog_product'::regclass AND attname = 'in_stock')`).Scan(&inStockDefault); err != nil {
		t.Fatal(err)
	}
	if inStockDefault != "true" {
		t.Errorf("in_stock default = %q, want true", inStockDefault)
	}

	// Every default works, and keyword columns such as "order" are quoted.
	var (
		price, weight float64
		stock, shelf  int64
		inStock       bool
		legacy        string
		order         int64
	)
	err := conn.QueryRow(ctx, `
		WITH c AS (INSERT INTO catalog_category (name) VALUES ('Lamps') RETURNING id)
		INSERT INTO catalog_product (title, body, sold, rank, created_at, updated_at, category_id)
		SELECT 'Lamp', '', 0, 1, now(), now(), id FROM c
		RETURNING price, weight, stock, shelf, in_stock, legacy_code, "order"`).
		Scan(&price, &weight, &stock, &shelf, &inStock, &legacy, &order)
	if err != nil {
		t.Fatal(err)
	}
	if price != 0 || weight != 1.5 || stock != 0 || shelf != -3 || !inStock || legacy != "a, b" || order != 0 {
		t.Errorf("defaults: price %v weight %v stock %v shelf %v in_stock %v legacy %q order %v",
			price, weight, stock, shelf, inStock, legacy, order)
	}

	checkList(t, "catalog_product_tags columns", columns(t, conn, "catalog_product_tags"), []string{
		"id bigint NOT NULL", "product_id bigint NOT NULL", "tag_id bigint NOT NULL",
	})
	checkList(t, "catalog_product_tags constraints", constraints(t, conn, "catalog_product_tags"), []string{
		"PRIMARY KEY (id)", "UNIQUE (product_id, tag_id)",
		"FOREIGN KEY (product_id) REFERENCES catalog_product(id) ON DELETE CASCADE",
		"FOREIGN KEY (tag_id) REFERENCES catalog_tag(id) ON DELETE CASCADE",
	})
	checkList(t, "catalog_product_tags indexes", indexes(t, conn, "catalog_product_tags"), []string{"btree (tag_id)"})

	checkList(t, "catalog_category constraints", constraints(t, conn, "catalog_category"), []string{
		"PRIMARY KEY (id)", "UNIQUE (name)",
		"FOREIGN KEY (parent_id) REFERENCES catalog_category(id) ON DELETE SET NULL",
	})
	checkList(t, "catalog_category_related columns", columns(t, conn, "catalog_category_related"), []string{
		"id bigint NOT NULL", "from_category_id bigint NOT NULL", "to_category_id bigint NOT NULL",
	})
	checkList(t, "catalog_orderitem columns", columns(t, conn, "catalog_orderitem"), []string{
		"id bigint NOT NULL", "product_id bigint NOT NULL", "quantity smallint NOT NULL", "user bigint NULL",
	})
	checkList(t, "catalog_orderitem constraints", constraints(t, conn, "catalog_orderitem"), []string{
		"PRIMARY KEY (id)", "UNIQUE (product_id)",
		"FOREIGN KEY (product_id) REFERENCES catalog_product(id) ON DELETE CASCADE",
	})
	checkList(t, "catalog_orderitem indexes (a unique key needs no other)", indexes(t, conn, "catalog_orderitem"), nil)
	checkList(t, "custom_shelves constraints", constraints(t, conn, "custom_shelves"), []string{
		"PRIMARY KEY (id)",
		"FOREIGN KEY (owner_id) REFERENCES catalog_tag(id) ON DELETE RESTRICT",
		"FOREIGN KEY (backup_id) REFERENCES catalog_tag(id)", // NO ACTION, the default, is not printed
	})
	checkList(t, "shelf_products columns", columns(t, conn, "shelf_products"), []string{
		"id bigint NOT NULL", "shelf_id bigint NOT NULL", "product_id bigint NOT NULL",
	})
	checkList(t, "long table indexes", indexes(t, conn, long.Table), []string{
		"btree (long_field_name_needing_truncation_in_index_alpha)",
		"btree (long_field_name_needing_truncation_in_index_beta)",
	})
}

// snapshot describes every table, column, constraint and index in the
// connection's schema. Names Postgres picks itself (primary keys, sequences,
// NOT NULL constraints) are left out, since a rename does not change them.
func snapshot(t *testing.T, conn *pgx.Conn) string {
	t.Helper()
	cols := queryStrings(t, conn, `
		SELECT concat_ws(' ', c.relname, a.attname, format_type(a.atttypid, a.atttypmod),
			CASE WHEN a.attnotnull THEN 'NOT NULL' ELSE 'NULL' END,
			regexp_replace(coalesce(pg_get_expr(d.adbin, d.adrelid), ''), 'nextval\(''[^'']*''::regclass\)', 'nextval'))
		FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid
		LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		WHERE c.relnamespace = current_schema()::regnamespace AND c.relkind = 'r' AND a.attnum > 0 AND NOT a.attisdropped
		ORDER BY 1`)
	cons := queryStrings(t, conn, `
		SELECT conrelid::regclass::text || ' ' || CASE WHEN contype = 'p' THEN '' ELSE conname END || ' ' || pg_get_constraintdef(oid)
		FROM pg_constraint WHERE connamespace = current_schema()::regnamespace AND contype <> 'n' ORDER BY 1`)
	idxs := queryStrings(t, conn, `
		SELECT replace(indexdef, current_schema() || '.', '') FROM pg_indexes
		WHERE schemaname = current_schema()
		  AND indexname NOT IN (SELECT conname FROM pg_constraint WHERE connamespace = current_schema()::regnamespace)
		ORDER BY 1`)
	return strings.Join(slices.Concat(cols, cons, idxs), "\n")
}

func queryOne[T any](t *testing.T, conn *pgx.Conn, sql string) T {
	t.Helper()
	var v T
	if err := conn.QueryRow(context.Background(), sql).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func roundTripMigrations() []migrate.Migration {
	return []migrate.Migration{
		{Name: "0001_initial", Operations: []migrate.Operation{
			migrate.CreateModel{Name: "Category", Fields: []migrate.Field{
				{Name: "id", Type: migrate.Auto},
				{Name: "name", Type: migrate.Varchar, MaxLength: 50, Unique: true},
				{Name: "parent", Type: migrate.ForeignKey, To: "shop.Category", OnDelete: migrate.SetNull, Null: true, Index: true},
			}},
			migrate.CreateModel{Name: "Tag", Fields: []migrate.Field{
				{Name: "id", Type: migrate.Auto},
				{Name: "name", Type: migrate.Varchar, MaxLength: 30},
			}},
			migrate.CreateModel{Name: "Item", Fields: []migrate.Field{
				{Name: "id", Type: migrate.Auto},
				{Name: "title", Type: migrate.Varchar, MaxLength: 100},
				{Name: "price", Type: migrate.Double, Default: 0},
				{Name: "category", Type: migrate.ForeignKey, To: "shop.Category", OnDelete: migrate.Protect, Index: true},
				{Name: "note", Type: migrate.Text, Null: true},
			}},
		}},
		{Name: "0002_more", Operations: []migrate.Operation{
			migrate.AddField{Model: "Item", Field: migrate.Field{Name: "tags", Type: migrate.ManyToMany, To: "shop.Tag"}},
			migrate.AddField{Model: "Item", Field: migrate.Field{Name: "stock", Type: migrate.BigInt}, OneOffDefault: 5},
			migrate.AddField{Model: "Item", Field: migrate.Field{Name: "extra", Type: migrate.Text, Null: true}},
		}},
		{Name: "0003_alter", Operations: []migrate.Operation{
			migrate.AlterField{Model: "Item", Field: migrate.Field{Name: "title", Type: migrate.Varchar, MaxLength: 200, Unique: true}},
			migrate.AlterField{Model: "Item", Field: migrate.Field{Name: "price", Type: migrate.Double, Default: 1.5}},
			migrate.AlterField{Model: "Category", Field: migrate.Field{Name: "parent", Type: migrate.ForeignKey, To: "shop.Category",
				OnDelete: migrate.Cascade, Null: true, Index: true}},
			migrate.AddIndex{Model: "Item", Index: migrate.Index{Name: "shop_item_cat_price_idx", Fields: []string{"category", "-price"}}},
			migrate.AlterUniqueTogether{Model: "Item", UniqueTogether: [][]string{{"category", "title"}}},
		}},
		{Name: "0004_rename_fields", Operations: []migrate.Operation{
			migrate.RenameField{Model: "Item", OldName: "title", NewName: "name"},
			migrate.RenameField{Model: "Item", OldName: "tags", NewName: "labels"},
			migrate.RenameField{Model: "Item", OldName: "category", NewName: "group"},
		}},
		{Name: "0005_rename_model", Operations: []migrate.Operation{
			migrate.RenameModel{OldName: "Item", NewName: "Product"},
			migrate.AlterModelTable{Name: "Tag", Table: "shop_tags_custom"},
		}},
		{Name: "0006_alter_more", Operations: []migrate.Operation{
			// These find constraints by the names the renames gave them.
			migrate.AlterField{Model: "Product", Field: migrate.Field{Name: "name", Type: migrate.Varchar, MaxLength: 200}},
			migrate.AlterField{Model: "Product", Field: migrate.Field{Name: "group", Type: migrate.ForeignKey, To: "shop.Category",
				OnDelete: migrate.SetNull, Null: true, Index: true}},
			migrate.AlterField{Model: "Product", Field: migrate.Field{Name: "note", Type: migrate.Text}, OneOffDefault: ""},
			migrate.RemoveIndex{Model: "Product", Name: "shop_item_cat_price_idx"},
			migrate.AlterUniqueTogether{Model: "Product"},
			migrate.RemoveField{Model: "Product", Name: "extra"},
			migrate.RunSQL{SQL: "INSERT INTO shop_category (name) VALUES ('from sql');", ReverseSQL: "DELETE FROM shop_category WHERE name = 'from sql'"},
			migrate.RunGo{
				Code: func(ctx context.Context, tx pgx.Tx) error {
					_, err := tx.Exec(ctx, "UPDATE shop_category SET name = upper(name)")
					return err
				},
				ReverseCode: func(ctx context.Context, tx pgx.Tx) error {
					_, err := tx.Exec(ctx, "UPDATE shop_category SET name = lower(name)")
					return err
				},
			},
		}},
		{Name: "0007_drop", Operations: []migrate.Operation{
			migrate.RemoveField{Model: "Product", Name: "labels"},
			migrate.DeleteModel{Name: "Product"},
			migrate.DeleteModel{Name: "Tag"},
		}},
	}
}

// TestRoundTrip applies every kind of operation and rolls each migration
// back, checking that the catalog returns to what it was each time, and that
// a schema reached through renames is the same as one created fresh.
func TestRoundTrip(t *testing.T) {
	conn := testConn(t)
	ctx := context.Background()
	migrations := roundTripMigrations()
	states := []*migrate.State{migrate.NewState()}
	snaps := []string{snapshot(t, conn)}
	r := migrate.NewRegistry()
	for i, m := range migrations {
		if i > 0 {
			m.Dependencies = []migrate.Dep{{App: "shop", Name: migrations[i-1].Name}}
		}
		r.Register("shop", m)
	}
	g, err := r.Graph()
	if err != nil {
		t.Fatal(err)
	}
	for i, key := range g.Order() {
		states = append(states, migrateForwards(t, conn, states[i], g.Migration(key)))
		snaps = append(snaps, snapshot(t, conn))
		switch key.Name {
		case "0001_initial":
			if _, err := conn.Exec(ctx, `INSERT INTO shop_category (name) VALUES ('books');
				INSERT INTO shop_item (title, category_id) VALUES ('Lamp', 1)`); err != nil {
				t.Fatal(err)
			}
		case "0002_more":
			if got := queryOne[int64](t, conn, "SELECT stock FROM shop_item"); got != 5 {
				t.Errorf("one-off default filled stock = %d, want 5", got)
			}
			if got := queryOne[bool](t, conn, `SELECT column_default IS NULL FROM information_schema.columns
				WHERE table_schema = current_schema() AND table_name = 'shop_item' AND column_name = 'stock'`); !got {
				t.Error("one-off default was kept as the column default")
			}
		case "0006_alter_more":
			if got := queryOne[string](t, conn, "SELECT note FROM shop_product"); got != "" {
				t.Errorf("one-off default filled note = %q, want empty", got)
			}
			if got := queryOne[int64](t, conn, "SELECT count(*) FROM shop_category WHERE name IN ('BOOKS', 'FROM SQL')"); got != 2 {
				t.Errorf("RunSQL and RunGo: %d matching categories, want 2", got)
			}
			checkSameAsFresh(t, states[i+1], snaps[i+1])
		}
	}
	for i := len(g.Order()) - 1; i >= 0; i-- {
		m := g.Migration(g.Order()[i])
		plans, err := m.Backwards(states[i])
		if err != nil {
			t.Fatal(err)
		}
		if err := run(ctx, conn, plans); err != nil {
			t.Fatalf("%s backwards: %v", m.Key(), err)
		}
		if got := snapshot(t, conn); got != snaps[i] {
			t.Errorf("after rolling back %s the catalog differs from before it.\ngot:\n%s\n\nwant:\n%s", m.Key(), got, snaps[i])
		}
	}
}

// checkSameAsFresh creates the models of state in a new schema and compares
// the result with want.
func checkSameAsFresh(t *testing.T, state *migrate.State, want string) {
	t.Helper()
	conn := testConn(t)
	ops := createOps(state, "shop", "Category", "Tag", "Product")
	m, before := registered(t, "shop", nil, migrate.Migration{Name: "0002_fresh", Operations: ops})
	migrateForwards(t, conn, before, m)
	if got := snapshot(t, conn); got != want {
		t.Errorf("schema created fresh differs from the migrated one.\nfresh:\n%s\n\nmigrated:\n%s", got, want)
	}
}

// TestFailingMigrationChangesNothing runs a migration whose second
// operation fails, and checks the first was rolled back with it.
func TestFailingMigrationChangesNothing(t *testing.T) {
	conn := testConn(t)
	base, before := registered(t, "shop", nil, migrate.Migration{Name: "0002_base", Operations: baseOps()})
	state := migrateForwards(t, conn, before, base)
	snap := snapshot(t, conn)
	bad := migrate.Migration{Name: "0003_bad", Operations: []migrate.Operation{
		migrate.AddField{Model: "Item", Field: migrate.Field{Name: "note", Type: migrate.Text, Null: true}},
		migrate.RunSQL{SQL: "SELECT * FROM no_such_table"},
	}}
	r := migrate.NewRegistry()
	r.Register("shop", bad)
	g, err := r.Graph()
	if err != nil {
		t.Fatal(err)
	}
	plans, _, err := g.Migration(migrate.Dep{App: "shop", Name: "0003_bad"}).Forwards(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), conn, plans); err == nil || !strings.Contains(err.Error(), "no_such_table") {
		t.Fatalf("run error = %v, want one naming no_such_table", err)
	}
	if got := snapshot(t, conn); got != snap {
		t.Errorf("a failed migration changed the catalog:\n%s", got)
	}
}

// TestNamesStayWithinLimit checks that every generated constraint and index
// name is one Postgres keeps as written.
func TestNamesStayWithinLimit(t *testing.T) {
	r := testRegistry(t)
	long := r.Models()[5]
	ops := createOps(migrate.FromRegistry(r), "catalog", "Category", "Tag", "Product", "OrderItem", "Shelf", long.Name)
	names := regexp.MustCompile(`(?:CONSTRAINT|INDEX) "([^"]+)"`)
	seen := map[string]bool{}
	for _, stmt := range forwardSQL(t, "catalog", nil, ops...) {
		for _, match := range names.FindAllStringSubmatch(stmt, -1) {
			name := match[1]
			if len(name) > schema.MaxIdentifierLength {
				t.Errorf("name %q has %d characters", name, len(name))
			}
			if seen[name] {
				t.Errorf("name %q is used twice", name)
			}
			seen[name] = true
		}
	}
	// 31 = Category 3 + its join table 4, Tag 1, Product 7 + its join table 4,
	// OrderItem 2, Shelf 4 + its join table 4, the long model 2.
	if len(seen) != 31 {
		t.Errorf("found %d names, want 31", len(seen))
	}
}
