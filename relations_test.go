package painless

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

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

func TestForeignKeyGetAndFetch(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()
	counted, c := counting(t, db)

	p, err := Objects[Product](db).Get(ctx, "title", "Stool")
	if err != nil {
		t.Fatal(err)
	}
	if p.Category.ID != d.chairs {
		t.Errorf("Category.ID = %d, want %d", p.Category.ID, d.chairs)
	}
	if _, ok := p.Category.Get(); ok {
		t.Error("Get reports the category loaded without SelectRelated or Fetch")
	}
	var chairs Category
	if n := c.queries(func() { chairs, err = p.Category.Fetch(ctx, counted) }); err != nil || n != 1 {
		t.Fatalf("Fetch: %v, %d queries; want 1", err, n)
	}
	if chairs.Name != "Chairs" || chairs.Parent.ID != d.lamps {
		t.Errorf("fetched %+v", chairs)
	}
	if got, ok := p.Category.Get(); !ok || got.Name != "Chairs" {
		t.Errorf("Get after Fetch = %+v, %v", got, ok)
	}
	p.Category.ID = d.lamps
	if _, ok := p.Category.Get(); ok {
		t.Error("Get still reports the old category after ID changed")
	}

	lamps, err := Objects[Category](db).Get(ctx, "name", "Lamps")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lamps.Parent.Fetch(ctx, db); !errors.Is(err, ErrDoesNotExist) || !strings.Contains(err.Error(), "is NULL") {
		t.Errorf("Fetch of a NULL key: %v", err)
	}
	if _, ok := lamps.Parent.Get(); ok {
		t.Error("Get reports a NULL key as loaded")
	}
}

// tagIDs creates tags named after the letters given and returns their ids.
func tagIDs(t *testing.T, db DB, names ...string) []int64 {
	t.Helper()
	ids := make([]int64, len(names))
	for i, name := range names {
		tag := Tag{Name: name}
		if err := Save(context.Background(), db, &tag); err != nil {
			t.Fatal(err)
		}
		ids[i] = tag.ID
	}
	return ids
}

// links reads a product's tag ids straight from the join table.
func links(t *testing.T, db DB, productID int64) []int64 {
	t.Helper()
	rows, err := db.Query(context.Background(),
		"SELECT tag_id FROM catalog_product_tags WHERE product_id = $1 ORDER BY tag_id", productID)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func TestManyToMany(t *testing.T) {
	db := testDB(t)
	seed(t, db)
	ctx := context.Background()
	tags := tagIDs(t, db, "a", "b", "c", "d")

	p, err := Objects[Product](db).Get(ctx, "title", "Desk Lamp")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.Tags.IDs(); ok {
		t.Error("IDs reports ids known before anything loaded them")
	}
	if err := p.Tags.Set(ctx, db, tags[0], tags[1]); err != nil {
		t.Fatal(err)
	}
	if err := p.Tags.Set(ctx, db, tags[2], tags[1], tags[1]); err != nil {
		t.Fatal(err)
	}
	want := []int64{tags[1], tags[2]}
	if got := links(t, db, p.ID); !slices.Equal(got, want) {
		t.Errorf("after Set(a, b) then Set(c, b) the links are %v, want %v", got, want)
	}
	if ids, ok := p.Tags.IDs(); !ok || !slices.Equal(ids, want) {
		t.Errorf("IDs = %v, %v; want %v", ids, ok, want)
	}

	if err := p.Tags.Add(ctx, db, tags[1]); err != nil {
		t.Fatalf("Add of an existing link: %v", err)
	}
	if got := links(t, db, p.ID); !slices.Equal(got, want) {
		t.Errorf("Add of an existing link changed the links to %v", got)
	}
	if err := p.Tags.Add(ctx, db, tags[3]); err != nil {
		t.Fatal(err)
	}
	if err := p.Tags.Remove(ctx, db, tags[1], 999999); err != nil {
		t.Fatal(err)
	}
	want = []int64{tags[2], tags[3]}
	if got := links(t, db, p.ID); !slices.Equal(got, want) {
		t.Errorf("after Add(d) and Remove(b) the links are %v, want %v", got, want)
	}
	if ids, _ := p.Tags.IDs(); !slices.Equal(ids, want) {
		t.Errorf("IDs after Add and Remove = %v, want %v", ids, want)
	}

	all, err := p.Tags.All(ctx, db)
	if err != nil || len(all) != 2 || all[0].Name != "c" || all[1].Name != "d" {
		t.Errorf("All = %+v, %v; want tags c and d", all, err)
	}
	if objs, ok := p.Tags.Objects(); !ok || len(objs) != 2 {
		t.Errorf("Objects after All = %+v, %v", objs, ok)
	}

	// A product read again sees the links; other products have none.
	again, err := Objects[Product](db).Get(ctx, "id", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := again.Tags.All(ctx, db); err != nil || len(got) != 2 {
		t.Errorf("All on a product read again = %+v, %v", got, err)
	}
	other, err := Objects[Product](db).Get(ctx, "title", "Stool")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := other.Tags.All(ctx, db); err != nil || len(got) != 0 || got == nil {
		t.Errorf("All on a product without tags = %#v, %v; want an empty slice", got, err)
	}

	if err := p.Tags.Set(ctx, db); err != nil {
		t.Fatal(err)
	}
	if got := links(t, db, p.ID); len(got) != 0 {
		t.Errorf("Set with no ids left links %v", got)
	}
}

func TestManyToManyWithMissingIDChangesNothing(t *testing.T) {
	db := testDB(t)
	seed(t, db)
	ctx := context.Background()
	tags := tagIDs(t, db, "a", "b")
	p, err := Objects[Product](db).Get(ctx, "title", "Desk Lamp")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Tags.Set(ctx, db, tags[0]); err != nil {
		t.Fatal(err)
	}
	var ie *IntegrityError
	if err := p.Tags.Set(ctx, db, tags[1], 999999); !errors.As(err, &ie) {
		t.Errorf("Set with a missing id: %v, want an *IntegrityError", err)
	}
	if err := p.Tags.Add(ctx, db, tags[1], 999999); !errors.As(err, &ie) {
		t.Errorf("Add with a missing id: %v, want an *IntegrityError", err)
	}
	if got := links(t, db, p.ID); !slices.Equal(got, []int64{tags[0]}) {
		t.Errorf("after failed Set and Add the links are %v, want only %v", got, tags[0])
	}
	if ids, _ := p.Tags.IDs(); !slices.Equal(ids, []int64{tags[0]}) {
		t.Errorf("IDs after failed changes = %v", ids)
	}
}

func TestManyToManyNeedsASavedOwner(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()
	tags := tagIDs(t, db, "a")

	p := New[Product]()
	p.Title, p.Category.ID = "New lamp", d.lamps
	if err := p.Tags.Set(ctx, db, tags[0]); err == nil || !strings.Contains(err.Error(), "needs to be saved") {
		t.Errorf("Set before Save: %v", err)
	}
	if err := Save(ctx, db, &p); err != nil {
		t.Fatal(err)
	}
	if err := p.Tags.Set(ctx, db, tags[0]); err != nil {
		t.Errorf("Set after Save: %v", err)
	}
	if got := links(t, db, p.ID); !slices.Equal(got, tags) {
		t.Errorf("links = %v, want %v", got, tags)
	}
	if err := Delete(ctx, db, &p); err != nil {
		t.Fatal(err)
	}
	if err := p.Tags.Add(ctx, db, tags[0]); err == nil {
		t.Error("Add after Delete: want an error")
	}
}

func TestDeletingATagRemovesItsLinks(t *testing.T) {
	db := testDB(t)
	seed(t, db)
	ctx := context.Background()
	tags := tagIDs(t, db, "a", "b")
	p, err := Objects[Product](db).Get(ctx, "title", "Desk Lamp")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Tags.Set(ctx, db, tags...); err != nil {
		t.Fatal(err)
	}
	a := Tag{Model: Model{ID: tags[0]}}
	if err := Delete(ctx, db, &a); err != nil {
		t.Fatal(err)
	}
	if got := links(t, db, p.ID); !slices.Equal(got, tags[1:]) {
		t.Errorf("after deleting tag a the links are %v, want %v", got, tags[1:])
	}
	if err := Delete(ctx, db, &p); err != nil {
		t.Fatal(err)
	}
	if got := links(t, db, p.ID); len(got) != 0 {
		t.Errorf("after deleting the product its links are %v", got)
	}
}

func TestEveryOnDeleteMode(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()

	// protect: products point to Chairs.
	chairs := Category{Model: Model{ID: d.chairs}}
	if err := Delete(ctx, db, &chairs); !errors.Is(err, ErrProtected) {
		t.Errorf("protect: %v, want ErrProtected", err)
	}

	// set_null: Chairs' parent is Lamps; once Lamps' products are gone,
	// deleting Lamps clears it.
	if _, err := Objects[Product](db).Filter("category", d.lamps).Delete(ctx); err != nil {
		t.Fatal(err)
	}
	lamps := Category{Model: Model{ID: d.lamps}}
	if err := Delete(ctx, db, &lamps); err != nil {
		t.Fatalf("set_null: %v", err)
	}
	if c, err := Objects[Category](db).Get(ctx, "id", d.chairs); err != nil || c.Parent.ID != 0 {
		t.Errorf("set_null: Chairs = %+v, %v; want its parent cleared", c, err)
	}

	stool, err := Objects[Product](db).Get(ctx, "title", "Stool")
	if err != nil {
		t.Fatal(err)
	}
	tags := tagIDs(t, db, "restricted", "kept")
	reviews := []Review{
		{Text: "a", Product: ForeignKey[Product]{ID: stool.ID}, Tag: ForeignKey[Tag]{ID: tags[0]}},
		{Text: "b", Product: ForeignKey[Product]{ID: stool.ID}, Backup: ForeignKey[Tag]{ID: tags[1]}},
	}
	for i := range reviews {
		if err := Save(ctx, db, &reviews[i]); err != nil {
			t.Fatal(err)
		}
	}

	// restrict and do_nothing both refuse while a review points to the tag.
	for i, mode := range []string{"restrict", "do_nothing"} {
		tag := Tag{Model: Model{ID: tags[i]}}
		if err := Delete(ctx, db, &tag); !errors.Is(err, ErrProtected) {
			t.Errorf("%s: %v, want ErrProtected", mode, err)
		}
	}

	// cascade: deleting the product deletes its reviews.
	if err := Delete(ctx, db, &stool); err != nil {
		t.Fatalf("cascade: %v", err)
	}
	if n, err := Objects[Review](db).Count(ctx); err != nil || n != 0 {
		t.Errorf("cascade: %d reviews left, %v; want 0", n, err)
	}
	for _, id := range tags {
		tag := Tag{Model: Model{ID: id}}
		if err := Delete(ctx, db, &tag); err != nil {
			t.Errorf("deleting a tag no review points to: %v", err)
		}
	}
}
