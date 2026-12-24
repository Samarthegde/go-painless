package painless

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestEveryLookup(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	lampsCategory := Category{Model: Model{ID: d.lamps}}
	tests := []struct {
		lookup string
		value  any
		want   []string
	}{
		{"title", "Stool", []string{"Stool"}},
		{"title__exact", "Stool", []string{"Stool"}},
		{"title__iexact", "desk LAMP", []string{"Desk Lamp"}},
		{"title__contains", "Lamp", []string{"Desk Lamp", "Lamp_Shade"}},
		{"title__icontains", "LAMP", []string{"Desk Lamp", "Floor lamp", "Lamp_Shade"}},
		{"note__icontains", "50%", []string{"Desk Lamp"}},
		{"title__contains", "_", []string{"Lamp_Shade"}},
		{"title__contains", `\`, []string{}},
		{"title__startswith", "Lamp", []string{"Lamp_Shade"}},
		{"title__startswith", "lamp", []string{}},
		{"title__istartswith", "lamp", []string{"Lamp_Shade"}},
		{"title__endswith", "lamp", []string{"Floor lamp"}},
		{"title__iendswith", "LAMP", []string{"Desk Lamp", "Floor lamp"}},
		{"price__gt", 25, []string{"Floor lamp", "Office Chair"}},
		{"price__gte", 25.0, []string{"Desk Lamp", "Floor lamp", "Office Chair"}},
		{"price__lt", 10.5, []string{"Lamp_Shade"}},
		{"price__lte", 10.5, []string{"Lamp_Shade", "Stool"}},
		{"price__in", []float64{10, 150}, []string{"Lamp_Shade", "Office Chair"}},
		{"stock__in", []int{0, 3}, []string{"Floor lamp", "Office Chair"}},
		{"title__in", []string{}, []string{}},
		{"note__isnull", true, []string{"Floor lamp", "Office Chair"}},
		{"note__isnull", false, []string{"Desk Lamp", "Lamp_Shade", "Stool"}},
		{"price__range", []float64{10, 25}, []string{"Desk Lamp", "Lamp_Shade", "Stool"}},
		{"created_at__range", [2]any{day(2), day(3)}, []string{"Floor lamp", "Lamp_Shade"}},
		{"created_at__gte", day(5), []string{"Stool"}},
		{"in_stock", false, []string{"Floor lamp"}},
		{"note", nil, []string{"Floor lamp", "Office Chair"}},
		{"note", ptr("old stock"), []string{"Stool"}},
		{"category", d.chairs, []string{"Office Chair", "Stool"}},
		{"category", lampsCategory, []string{"Desk Lamp", "Floor lamp", "Lamp_Shade"}},
		{"category", &lampsCategory, []string{"Desk Lamp", "Floor lamp", "Lamp_Shade"}},
		{"category_id", d.chairs, []string{"Office Chair", "Stool"}},
		{"category__in", []int64{d.chairs}, []string{"Office Chair", "Stool"}},
		{"category__isnull", false, []string{"Desk Lamp", "Floor lamp", "Lamp_Shade", "Office Chair", "Stool"}},
	}
	for _, tt := range tests {
		got := sortedTitles(t, Objects[Product](db).Filter(tt.lookup, tt.value))
		if !slices.Equal(got, tt.want) {
			t.Errorf("Filter(%q, %#v) = %q, want %q", tt.lookup, tt.value, got, tt.want)
		}
	}

	categories, err := Objects[Category](db).Filter("parent__isnull", true).All(context.Background())
	if err != nil || len(categories) != 1 || categories[0].Name != "Lamps" {
		t.Errorf("categories without a parent = %+v, %v; want Lamps", categories, err)
	}
	stool, err := Objects[Product](db).Get(context.Background(), "title", "Stool")
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(t, Objects[Product](db).Filter("pk", stool.ID)); !slices.Equal(got, []string{"Stool"}) {
		t.Errorf("Filter(pk) = %q", got)
	}
}

func TestExcludeInvertsAndKeepsNulls(t *testing.T) {
	db := testDB(t)
	seed(t, db)
	tests := []struct {
		lookup string
		value  any
		want   []string
	}{
		{"note__icontains", "off", []string{"Floor lamp", "Office Chair", "Stool"}},
		{"price__gte", 25, []string{"Lamp_Shade", "Stool"}},
		{"title__in", []string{}, []string{"Desk Lamp", "Floor lamp", "Lamp_Shade", "Office Chair", "Stool"}},
		{"note__isnull", true, []string{"Desk Lamp", "Lamp_Shade", "Stool"}},
	}
	for _, tt := range tests {
		got := sortedTitles(t, Objects[Product](db).Exclude(tt.lookup, tt.value))
		if !slices.Equal(got, tt.want) {
			t.Errorf("Exclude(%q, %#v) = %q, want %q", tt.lookup, tt.value, got, tt.want)
		}
	}
	got := sortedTitles(t, Objects[Product](db).Filter("price__lt", 100).Exclude("title__icontains", "lamp"))
	if want := []string{"Stool"}; !slices.Equal(got, want) {
		t.Errorf("Filter then Exclude = %q, want %q", got, want)
	}
}

func TestInjectionAttemptIsData(t *testing.T) {
	db := testDB(t)
	seed(t, db)
	ctx := context.Background()
	for _, lookup := range []string{"title", "title__icontains", "title__startswith"} {
		got := titles(t, Objects[Product](db).Filter(lookup, "'; DROP TABLE catalog_product; --"))
		if len(got) != 0 {
			t.Errorf("Filter(%q, injection) = %q, want no rows", lookup, got)
		}
	}
	if n, err := Objects[Product](db).Count(ctx); err != nil || n != 5 {
		t.Errorf("after the injection attempts Count = %d, %v; want the table intact with 5 rows", n, err)
	}
}

// TestLookupErrors needs no database: every mistake is found while the SQL
// is built, before the QuerySet's DB is used.
func TestLookupErrors(t *testing.T) {
	t.Cleanup(func() { registry.Store(nil) })
	if err := Setup(catalogApp()); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		qs   *QuerySet[Product]
		want string
	}{
		{Objects[Product](nil).Filter("pricee", 1),
			"painless: Cannot resolve keyword 'pricee' into field. Choices are: body, category, created_at, id, in_stock, label, note, price, stock, tags, title, updated_at"},
		{Objects[Product](nil).OrderBy("-pricee"), "Cannot resolve keyword 'pricee' into field."},
		{Objects[Product](nil).Filter("price__foo", 1), "painless: Unsupported lookup 'foo' for field 'price'. Lookups are: exact, iexact,"},
		{Objects[Product](nil).Filter("category__name", "Lamps"), "Unsupported lookup 'name' for field 'category'"},
		{Objects[Product](nil).Filter("price", "abc"), `painless: Field 'price' expected a number but got "abc" (string)`},
		{Objects[Product](nil).Filter("title", 3), "Field 'title' expected a string but got 3 (int)"},
		{Objects[Product](nil).Filter("created_at__gt", "2026-01-01"), "Field 'created_at' expected a time.Time"},
		{Objects[Product](nil).Filter("category", "Lamps"), "Field 'category' expected an id or a model"},
		{Objects[Product](nil).Filter("price__in", []any{1, "x"}), `Field 'price' expected a number but got "x" (string)`},
		{Objects[Product](nil).Filter("price__in", 3), "lookup 'in' on price needs a slice of values, not 3 (int)"},
		{Objects[Product](nil).Filter("price__range", []int{1}), "lookup 'range' on price needs two values, low and high, not 1"},
		{Objects[Product](nil).Filter("note__isnull", "yes"), "lookup 'isnull' on note needs true or false"},
		{Objects[Product](nil).Filter("price__contains", "1"), "lookup 'contains' is for string fields, and price is a double field"},
		{Objects[Product](nil).Filter("title__icontains", 1), "lookup 'icontains' on title needs a string, not 1 (int)"},
		{Objects[Product](nil).Filter("price__gt", nil), "lookup 'gt' on price needs a value, not nil"},
		{Objects[Product](nil).Filter("tags", 1), "catalog.Product.tags is a ManyToMany field; filtering or ordering on it is not supported"},
	}
	for _, tt := range tests {
		_, err := tt.qs.All(context.Background())
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("error = %v, want it to contain %q", err, tt.want)
		}
	}
}
