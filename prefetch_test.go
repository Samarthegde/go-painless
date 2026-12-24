package painless

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// twentyTaggedProducts adds products to the seeded five to make twenty, and
// tags product i with the tags whose index divides i+1.
func twentyTaggedProducts(t *testing.T, db DB, d dataset) (tags []int64, want map[string][]string) {
	t.Helper()
	ctx := context.Background()
	tags = tagIDs(t, db, "t1", "t2", "t3")
	for i := range 15 {
		p := newProduct(fmt.Sprintf("Extra %02d", i), fmt.Sprintf("x%d", i), d.chairs)
		if err := Save(ctx, db, &p); err != nil {
			t.Fatal(err)
		}
	}
	products, err := Objects[Product](db).OrderBy("id").All(ctx)
	if err != nil || len(products) != 20 {
		t.Fatalf("products: %d, %v", len(products), err)
	}
	want = map[string][]string{}
	for i, p := range products {
		var ids []int64
		var names []string
		for k, id := range tags {
			if (i+1)%(k+1) == 0 {
				ids, names = append(ids, id), append(names, fmt.Sprintf("t%d", k+1))
			}
		}
		if i == 19 {
			ids, names = nil, nil // the last product has no tags
		}
		if err := p.Tags.Set(ctx, db, ids...); err != nil {
			t.Fatal(err)
		}
		want[p.Title] = names
	}
	return tags, want
}

func TestPrefetchRelatedTwentyProductsInTwoQueries(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()
	tags, want := twentyTaggedProducts(t, db, d)
	counted, c := counting(t, db)

	var products []Product
	var err error
	n := c.queries(func() { products, err = Objects[Product](counted).PrefetchRelated("tags").All(ctx) })
	if err != nil || n != 2 {
		t.Fatalf("PrefetchRelated on 20 products: %v, %d queries; want 2", err, n)
	}
	if len(products) != 20 {
		t.Fatalf("got %d products", len(products))
	}
	n = c.queries(func() {
		for _, p := range products {
			objs, ok := p.Tags.Objects()
			if !ok {
				t.Errorf("%s: tags not loaded", p.Title)
				continue
			}
			names := []string{}
			for _, tag := range objs {
				names = append(names, tag.Name)
			}
			wantNames := want[p.Title]
			if wantNames == nil {
				wantNames = []string{}
			}
			if !slices.Equal(names, wantNames) {
				t.Errorf("%s: tags %q, want %q", p.Title, names, wantNames)
			}
			ids, ok := p.Tags.IDs()
			if !ok || len(ids) != len(wantNames) {
				t.Errorf("%s: IDs %v, %v", p.Title, ids, ok)
			}
		}
	})
	if n != 0 {
		t.Errorf("reading prefetched tags sent %d queries, want 0", n)
	}
	if len(tags) != 3 {
		t.Fatalf("tags = %v", tags)
	}
}

func TestPrefetchWithSelectRelatedAndGet(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()
	twentyTaggedProducts(t, db, d)
	counted, c := counting(t, db)

	var products []Product
	var err error
	n := c.queries(func() {
		products, err = Objects[Product](counted).SelectRelated("category__parent").PrefetchRelated("tags", "tags").
			Filter("title__startswith", "Extra").All(ctx)
	})
	if err != nil || n != 2 || len(products) != 15 {
		t.Fatalf("SelectRelated with PrefetchRelated: %d products, %v, %d queries; want 15 in 2 queries", len(products), err, n)
	}
	if _, ok := products[0].Category.Get(); !ok {
		t.Error("category not loaded alongside the prefetch")
	}

	var desk Product
	n = c.queries(func() { desk, err = Objects[Product](counted).PrefetchRelated("tags").Get(ctx, "title", "Desk Lamp") })
	if err != nil || n != 2 {
		t.Fatalf("Get with PrefetchRelated: %v, %d queries", err, n)
	}
	if objs, ok := desk.Tags.Objects(); !ok || len(objs) != 1 || objs[0].Name != "t1" {
		t.Errorf("Desk Lamp tags = %+v, %v", objs, ok)
	}

	n = c.queries(func() {
		products, err = Objects[Product](counted).PrefetchRelated("tags").Filter("price__gt", 1000).All(ctx)
	})
	if err != nil || n != 1 || len(products) != 0 {
		t.Errorf("PrefetchRelated with no rows: %d, %v, %d queries; want 1 query", len(products), err, n)
	}
}

func TestPrefetchRelatedErrors(t *testing.T) {
	t.Cleanup(func() { registry.Store(nil) })
	if err := Setup(catalogApp()); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, want string
	}{
		{"category", "PrefetchRelated: catalog.Product.category is not a ManyToMany field; use SelectRelated for a ForeignKey"},
		{"tagz", "Cannot resolve keyword 'tagz' into field."},
		{"tags__name", `PrefetchRelated("tags__name"): only ManyToMany fields of catalog.Product itself can be prefetched`},
	}
	for _, tt := range tests {
		_, err := Objects[Product](nil).PrefetchRelated(tt.name).All(context.Background())
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("PrefetchRelated(%q): %v, want %q", tt.name, err, tt.want)
		}
	}
}
