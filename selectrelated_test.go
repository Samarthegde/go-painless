package painless

import (
	"context"
	"strings"
	"testing"
)

func TestSelectRelatedSQL(t *testing.T) {
	m := productModel(t)
	sql, args, _, err := Objects[Product](nil).SelectRelated("category__parent", "category").Filter("price__gt", 1).q.selectSQL(m, "")
	if err != nil {
		t.Fatal(err)
	}
	categoryColumns := func(alias string) string {
		return `"` + alias + `"."id", "` + alias + `"."name", "` + alias + `"."parent_id"`
	}
	want := `SELECT ` + productColumns + `, ` + categoryColumns("sr1") + `, ` + categoryColumns("sr2") +
		` FROM "catalog_product"` +
		` LEFT JOIN "catalog_category" AS "sr1" ON "sr1"."id" = "catalog_product"."category_id"` +
		` LEFT JOIN "catalog_category" AS "sr2" ON "sr2"."id" = "sr1"."parent_id"` +
		` WHERE "catalog_product"."price" > $1 ORDER BY "catalog_product"."title"`
	if sql != want {
		t.Errorf("SQL:\n got %s\nwant %s", sql, want)
	}
	if len(args) != 1 || args[0] != 1.0 {
		t.Errorf("args = %#v", args)
	}
}

func TestSelectRelatedChainInOneQuery(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()
	counted, c := counting(t, db)

	var products []Product
	var err error
	n := c.queries(func() {
		products, err = Objects[Product](counted).SelectRelated("category__parent").OrderBy("title").All(ctx)
	})
	if err != nil || n != 1 {
		t.Fatalf("SelectRelated: %v, %d queries; want 1", err, n)
	}
	n = c.queries(func() {
		for _, p := range products {
			category, ok := p.Category.Get()
			if !ok || category.ID != p.Category.ID {
				t.Errorf("%s: category not loaded: %+v, %v", p.Title, category, ok)
				continue
			}
			parent, hasParent := category.Parent.Get()
			switch category.Name {
			case "Chairs":
				if !hasParent || parent.Name != "Lamps" || parent.ID != d.lamps {
					t.Errorf("%s: Chairs' parent = %+v, %v; want Lamps", p.Title, parent, hasParent)
				}
			case "Lamps":
				if hasParent || category.Parent.ID != 0 {
					t.Errorf("%s: Lamps has no parent, but Get reports %+v, %v", p.Title, parent, hasParent)
				}
			default:
				t.Errorf("%s: unexpected category %q", p.Title, category.Name)
			}
		}
	})
	if n != 0 {
		t.Errorf("reading the loaded objects sent %d queries, want 0", n)
	}

	// Without the chain, the category is loaded and its parent is not.
	stool, err := Objects[Product](db).SelectRelated("category").Get(ctx, "title", "Stool")
	if err != nil {
		t.Fatal(err)
	}
	chairs, ok := stool.Category.Get()
	if !ok || chairs.Name != "Chairs" || chairs.Parent.ID != d.lamps {
		t.Fatalf("Get with SelectRelated: %+v, %v", chairs, ok)
	}
	if _, ok := chairs.Parent.Get(); ok {
		t.Error("the parent is loaded though only category was selected")
	}
}

func TestSelectRelatedOnANullKey(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()
	categories, err := Objects[Category](db).SelectRelated("parent").OrderBy("name").All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(categories) != 2 {
		t.Fatalf("got %d categories", len(categories))
	}
	chairs, lamps := categories[0], categories[1]
	if parent, ok := chairs.Parent.Get(); !ok || parent.ID != d.lamps || parent.Name != "Lamps" {
		t.Errorf("Chairs' parent = %+v, %v", parent, ok)
	}
	if parent, ok := lamps.Parent.Get(); ok || lamps.Parent.ID != 0 {
		t.Errorf("Lamps' NULL parent: Get = %+v, %v; want not loaded", parent, ok)
	}
	// A joined object's own ManyToMany fields can be used.
	stool, err := Objects[Product](db).SelectRelated("category").Get(ctx, "title", "Stool")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stool.Tags.All(ctx, db); err != nil {
		t.Errorf("Tags.All on a product read with SelectRelated: %v", err)
	}
}

func TestSelectRelatedErrors(t *testing.T) {
	t.Cleanup(func() { registry.Store(nil) })
	if err := Setup(catalogApp()); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		path, want string
	}{
		{"tags", "SelectRelated: catalog.Product.tags is a ManyToMany field; use PrefetchRelated for it"},
		{"price", "SelectRelated: catalog.Product.price is not a ForeignKey"},
		{"categry", "Cannot resolve keyword 'categry' into field."},
		{"category__nope", "Cannot resolve keyword 'nope' into field. Choices are: id, name, parent"},
		{"category__name", "SelectRelated: catalog.Category.name is not a ForeignKey"},
	}
	for _, tt := range tests {
		_, err := Objects[Product](nil).SelectRelated(tt.path).All(context.Background())
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("SelectRelated(%q): %v, want %q", tt.path, err, tt.want)
		}
	}
}
