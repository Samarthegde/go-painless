package painless

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestOrdering(t *testing.T) {
	db := testDB(t)
	seed(t, db)
	tests := []struct {
		qs   *QuerySet[Product]
		want []string
	}{
		{Objects[Product](db), []string{"Desk Lamp", "Floor lamp", "Lamp_Shade", "Office Chair", "Stool"}}, // Meta: title
		{Objects[Product](db).OrderBy("-price", "title"), []string{"Office Chair", "Floor lamp", "Desk Lamp", "Stool", "Lamp_Shade"}},
		{Objects[Product](db).OrderBy("category", "-created_at"), []string{"Lamp_Shade", "Floor lamp", "Desk Lamp", "Stool", "Office Chair"}},
		{Objects[Product](db).OrderBy("-created_at").Limit(2), []string{"Stool", "Office Chair"}},
		{Objects[Product](db).OrderBy("-created_at").Limit(2).Offset(1), []string{"Office Chair", "Lamp_Shade"}},
		{Objects[Product](db).Offset(4), []string{"Stool"}},
		{Objects[Product](db).Limit(0), []string{}},
	}
	for i, tt := range tests {
		if got := titles(t, tt.qs); !slices.Equal(got, tt.want) {
			t.Errorf("case %d: %q, want %q", i, got, tt.want)
		}
	}
}

func TestOrdered(t *testing.T) {
	t.Cleanup(func() { registry.Store(nil) })
	if err := Setup(catalogApp()); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		got  bool
		want bool
	}{
		{"Meta ordering", Objects[Product](nil).Filter("price__gt", 1).Ordered(), true},
		{"no Meta ordering", Objects[Tag](nil).Ordered(), false},
		{"OrderBy with fields", Objects[Tag](nil).OrderBy("-name").Ordered(), true},
		{"OrderBy() clears Meta ordering", Objects[Product](nil).OrderBy().Ordered(), false},
		{"OrderBy() then OrderBy with fields", Objects[Product](nil).OrderBy().OrderBy("price").Ordered(), true},
		{"unregistered model", Objects[time.Time](nil).Ordered(), false},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s: Ordered() = %v; want %v", tt.name, tt.got, tt.want)
		}
	}
}

func TestOrderedBy(t *testing.T) {
	for _, tc := range []struct {
		name     string
		qs       *QuerySet[Product]
		fields   []string
		explicit bool
	}{
		{"Meta ordering only", Objects[Product](nil).Filter("price__gt", 1), nil, false},
		{"OrderBy", Objects[Product](nil).OrderBy("-price", "title"), []string{"-price", "title"}, true},
		{"OrderBy()", Objects[Product](nil).OrderBy(), []string{}, true},
		{"the last OrderBy", Objects[Product](nil).OrderBy("title").OrderBy("price"), []string{"price"}, true},
	} {
		fields, explicit := tc.qs.OrderedBy()
		if !slices.Equal(fields, tc.fields) || explicit != tc.explicit || (fields == nil) != (tc.fields == nil) {
			t.Errorf("%s: OrderedBy() = %q, %v; want %q, %v", tc.name, fields, explicit, tc.fields, tc.explicit)
		}
	}
	// The fields returned are a copy.
	qs := Objects[Product](nil).OrderBy("title")
	fields, _ := qs.OrderedBy()
	fields[0] = "price"
	if again, _ := qs.OrderedBy(); again[0] != "title" {
		t.Errorf("changing OrderedBy's result changed the QuerySet: %q", again)
	}
}

func TestReusingABaseQuerySet(t *testing.T) {
	db := testDB(t)
	seed(t, db)
	base := Objects[Product](db).Filter("price__lt", 100)
	cheap := base.Filter("price__lt", 20).OrderBy("-price")
	_ = base.Exclude("title", "Stool").Limit(1)
	if got, want := sortedTitles(t, base), []string{"Desk Lamp", "Floor lamp", "Lamp_Shade", "Stool"}; !slices.Equal(got, want) {
		t.Errorf("base after chaining = %q, want %q", got, want)
	}
	if got, want := titles(t, cheap), []string{"Stool", "Lamp_Shade"}; !slices.Equal(got, want) {
		t.Errorf("refined = %q, want %q", got, want)
	}
}

func TestScannedValues(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()
	p, err := Objects[Product](db).Get(ctx, "title", "Desk Lamp")
	if err != nil {
		t.Fatal(err)
	}
	if p.ID == 0 || p.Body != "bright" || p.Price != 25 || p.Stock != 5 || !p.InStock || p.Note == nil || *p.Note != "50% off" ||
		p.Category.ID != d.lamps {
		t.Errorf("Desk Lamp = %+v", p)
	}
	if !p.CreatedAt.Equal(day(1)) || p.CreatedAt.Location() != time.UTC {
		t.Errorf("created_at = %v, want %v in UTC", p.CreatedAt, day(1))
	}
	floor, err := Objects[Product](db).Get(ctx, "title", "Floor lamp")
	if err != nil || floor.Note != nil {
		t.Errorf("Floor lamp note = %v, %v; want nil", floor.Note, err)
	}
	lamps, err := Objects[Category](db).Get(ctx, "name", "Lamps")
	if err != nil || lamps.Parent.ID != 0 {
		t.Errorf("Lamps parent = %+v, %v; want ID 0 for NULL", lamps.Parent, err)
	}
}

func TestGetAndFirst(t *testing.T) {
	db := testDB(t)
	seed(t, db)
	ctx := context.Background()
	products := Objects[Product](db)

	if p, err := products.Get(ctx, "title__iexact", "stool"); err != nil || p.Title != "Stool" {
		t.Errorf("Get one = %q, %v", p.Title, err)
	}
	if p, err := products.Filter("price__gt", 100).Get(ctx); err != nil || p.Title != "Office Chair" {
		t.Errorf("Get from a filtered QuerySet = %q, %v", p.Title, err)
	}
	if p, err := products.Get(ctx, "in_stock", true, "price__lt", 10.2); err != nil || p.Title != "Lamp_Shade" {
		t.Errorf("Get with two lookups = %q, %v", p.Title, err)
	}
	_, err := products.Get(ctx, "title", "Sofa")
	if !errors.Is(err, ErrDoesNotExist) || !strings.Contains(err.Error(), "catalog.Product matching query does not exist") {
		t.Errorf("Get none: %v, want ErrDoesNotExist", err)
	}
	_, err = products.Get(ctx, "in_stock", true)
	if !errors.Is(err, ErrMultipleObjectsReturned) || !strings.Contains(err.Error(), "get() returned more than one Product -- it returned 4") {
		t.Errorf("Get several: %v, want ErrMultipleObjectsReturned", err)
	}
	if _, err := products.Get(ctx, "title"); err == nil || !strings.Contains(err.Error(), "in pairs") {
		t.Errorf("Get with an odd lookup list: %v", err)
	}
	if _, err := products.Get(ctx, 1, "x"); err == nil || !strings.Contains(err.Error(), "not a string") {
		t.Errorf("Get with a non-string lookup: %v", err)
	}

	if p, err := products.OrderBy("-price").First(ctx); err != nil || p.Title != "Office Chair" {
		t.Errorf("First by -price = %q, %v", p.Title, err)
	}
	if p, err := products.OrderBy().First(ctx); err != nil || p.Title != "Desk Lamp" {
		t.Errorf("First unordered (by id) = %q, %v", p.Title, err)
	}
	if _, err := products.Filter("price__gt", 1000).First(ctx); !errors.Is(err, ErrDoesNotExist) {
		t.Errorf("First on an empty QuerySet: %v, want ErrDoesNotExist", err)
	}
}

func TestCountAndExists(t *testing.T) {
	db := testDB(t)
	seed(t, db)
	ctx := context.Background()
	tests := []struct {
		qs     *QuerySet[Product]
		count  int64
		exists bool
	}{
		{Objects[Product](db), 5, true},
		{Objects[Product](db).Filter("title__icontains", "lamp"), 3, true},
		{Objects[Product](db).Filter("price__gt", 1000), 0, false},
		{Objects[Product](db).Limit(2), 2, true},
		{Objects[Product](db).Offset(4), 1, true},
		{Objects[Product](db).Offset(5), 0, false},
	}
	for i, tt := range tests {
		n, err := tt.qs.Count(ctx)
		if err != nil || n != tt.count {
			t.Errorf("case %d: Count = %d, %v; want %d", i, n, err, tt.count)
		}
		ok, err := tt.qs.Exists(ctx)
		if err != nil || ok != tt.exists {
			t.Errorf("case %d: Exists = %v, %v; want %v", i, ok, err, tt.exists)
		}
	}
}

func TestBulkUpdateAndDelete(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()

	n, err := Objects[Product](db).Filter("category", d.lamps).Update(ctx, Set{"in_stock": false, "note": nil})
	if err != nil || n != 3 {
		t.Fatalf("Update = %d, %v; want 3", n, err)
	}
	if got := sortedTitles(t, Objects[Product](db).Filter("in_stock", false).Filter("note__isnull", true)); !slices.Equal(got,
		[]string{"Desk Lamp", "Floor lamp", "Lamp_Shade"}) {
		t.Errorf("after Update: %q", got)
	}
	if _, err := Objects[Product](db).Filter("title", "Stool").Update(ctx, Set{"title": "Desk Lamp"}); !isIntegrityError(err, "title") {
		t.Errorf("Update to a duplicate title: %v, want an IntegrityError naming title", err)
	}

	n, err = Objects[Product](db).Filter("price__lt", 20).Delete(ctx)
	if err != nil || n != 2 {
		t.Fatalf("Delete = %d, %v; want 2", n, err)
	}
	if count, err := Objects[Product](db).Count(ctx); err != nil || count != 3 {
		t.Errorf("after Delete Count = %d, %v; want 3", count, err)
	}
	if _, err := Objects[Category](db).Filter("id", d.chairs).Delete(ctx); !errors.Is(err, ErrProtected) {
		t.Errorf("deleting a category products still point to: %v, want ErrProtected", err)
	}
	if count, err := Objects[Category](db).Count(ctx); err != nil || count != 2 {
		t.Errorf("after the refused Delete Count = %d, %v; want 2", count, err)
	}
}

func isIntegrityError(err error, fields ...string) bool {
	var ie *IntegrityError
	return errors.As(err, &ie) && slices.Equal(ie.Fields, fields)
}

func TestUnregisteredModel(t *testing.T) {
	db := testDB(t)
	if _, err := Objects[Author](db).All(context.Background()); err == nil || !strings.Contains(err.Error(), "painless.Author is not a registered model") {
		t.Errorf("unregistered model: %v", err)
	}
	registry.Store(nil)
	if _, err := Objects[Product](db).Count(context.Background()); err == nil || !strings.Contains(err.Error(), "call painless.Setup") {
		t.Errorf("without Setup: %v", err)
	}
}
