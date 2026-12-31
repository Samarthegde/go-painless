package painless

import (
	"context"
	"fmt"
	"io"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Samarthegde/go-painless/migrate"
)

// Test models for QuerySets, in app catalog.

type Category struct {
	Model
	Name   string               `painless:"max_length=100,unique"`
	Parent ForeignKey[Category] `painless:"null,on_delete=set_null"`
}

type Tag struct {
	Model
	Name string `painless:"max_length=50,unique"`
}

type Product struct {
	Model
	Title     string               `painless:"max_length=200,unique"`
	Body      string               `painless:"text,blank"`
	Price     float64              `painless:"default=0"`
	Stock     int32                `painless:"default=1"`
	InStock   bool                 `painless:"default=true"`
	Label     string               `painless:"max_length=20,default=new"`
	Note      *string              `painless:"max_length=500"`
	CreatedAt time.Time            `painless:"auto_now_add"`
	UpdatedAt time.Time            `painless:"auto_now"`
	Category  ForeignKey[Category] `painless:"on_delete=protect"`
	Tags      ManyToMany[Tag]
}

func (Product) Meta() Meta {
	return Meta{Ordering: []string{"title"}, UniqueTogether: [][]string{{"category", "label"}}}
}

// Review covers the on_delete modes the other models don't: cascade,
// restrict and do_nothing.
type Review struct {
	Model
	Text    string              `painless:"text"`
	Product ForeignKey[Product] `painless:"on_delete=cascade"`
	Tag     ForeignKey[Tag]     `painless:"null,on_delete=restrict"`
	Backup  ForeignKey[Tag]     `painless:"null,on_delete=do_nothing"`
}

// Bundle has no column but id, so saving it writes no fields.
type Bundle struct {
	Model
	Tags ManyToMany[Tag]
}

// Event has every kind of date field.
type Event struct {
	Model
	Name     string `painless:"max_length=50"`
	ListedOn Date
	Ends     *Date
	Opens    Date `painless:"default=2026-01-01"`
	AddedOn  Date `painless:"auto_now_add"`
	SeenOn   Date `painless:"auto_now"`
}

func catalogApp() AppConfig {
	return App("catalog", Category{}, Tag{}, Product{}, Review{}, Bundle{}, Event{})
}

var schemaCount atomic.Int64

// testDB registers the catalog app, creates its tables in a schema of their
// own by running its initial migration, and returns a pool using that
// schema.
func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	t.Cleanup(func() { registry.Store(nil) })
	if err := Setup(catalogApp()); err != nil {
		t.Fatal(err)
	}
	url := schemaURL(t, fmt.Sprintf("qs_test_%d", schemaCount.Add(1)))
	g, err := initialMigrations(t, catalogApp()).Graph()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	targets, err := migrate.Targets(g, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := (&migrate.Executor{Graph: g, Out: io.Discard}).Migrate(ctx, conn, targets, false); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(ctx); err != nil {
		t.Fatal(err)
	}
	pool, err := Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// dataset holds the ids of seeded rows.
type dataset struct {
	lamps, chairs int64
}

// seed fills the catalog with a fixed dataset:
//
//	title         body    price  stock  in_stock  label  note        category  created_at
//	Desk Lamp     bright  25     5      true      a      50% off     Lamps     2026-01-01
//	Floor lamp    tall    80     0      false     b      NULL        Lamps     2026-01-02
//	Lamp_Shade    cloth   10     12     true      c      5000 off    Lamps     2026-01-03
//	Office Chair  comfy   150    3      true      a      NULL        Chairs    2026-01-04
//	Stool                 10.5   7      true      b      old stock   Chairs    2026-01-05
//
// updated_at equals created_at.
// Chairs has Lamps as its parent; Lamps has none.
func seed(t *testing.T, db DB) dataset {
	t.Helper()
	ctx := context.Background()
	var d dataset
	if err := db.QueryRow(ctx, `INSERT INTO catalog_category (name) VALUES ('Lamps') RETURNING id`).Scan(&d.lamps); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO catalog_category (name, parent_id) VALUES ('Chairs', $1) RETURNING id`, d.lamps).Scan(&d.chairs); err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		title, body  string
		label        string
		price        float64
		stock        int32
		inStock      bool
		note         *string
		category     int64
		createdOnDay int
	}{
		{"Desk Lamp", "bright", "a", 25, 5, true, ptr("50% off"), d.lamps, 1},
		{"Floor lamp", "tall", "b", 80, 0, false, nil, d.lamps, 2},
		{"Lamp_Shade", "cloth", "c", 10, 12, true, ptr("5000 off"), d.lamps, 3},
		{"Office Chair", "comfy", "a", 150, 3, true, nil, d.chairs, 4},
		{"Stool", "", "b", 10.5, 7, true, ptr("old stock"), d.chairs, 5},
	}
	for _, r := range rows {
		_, err := db.Exec(ctx, `INSERT INTO catalog_product
			(title, body, label, price, stock, in_stock, note, created_at, updated_at, category_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8, $9)`,
			r.title, r.body, r.label, r.price, r.stock, r.inStock, r.note, day(r.createdOnDay), r.category)
		if err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func ptr[T any](v T) *T { return &v }

func day(n int) time.Time { return time.Date(2026, 1, n, 12, 0, 0, 0, time.UTC) }

// titles returns the titles of the products a QuerySet gives, in its order.
func titles(t *testing.T, qs *QuerySet[Product]) []string {
	t.Helper()
	products, err := qs.All(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, p := range products {
		out = append(out, p.Title)
	}
	return out
}

func sortedTitles(t *testing.T, qs *QuerySet[Product]) []string {
	t.Helper()
	got := titles(t, qs)
	slices.Sort(got)
	return got
}
