package painless

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestWhereWithQObjects(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	products := func() *QuerySet[Product] { return Objects[Product](db) }
	for _, tc := range []struct {
		name string
		qs   *QuerySet[Product]
		want []string
	}{
		{"or", products().Where(Q("price__lt", 20).Or(Q("in_stock", false))),
			[]string{"Floor lamp", "Lamp_Shade", "Stool"}},
		{"and", products().Where(And(Q("category", d.lamps), Q("stock__gt", 0))),
			[]string{"Desk Lamp", "Lamp_Shade"}},
		{"and method", products().Where(Q("category", d.lamps).And(Q("stock__gt", 0))),
			[]string{"Desk Lamp", "Lamp_Shade"}},
		{"or of three", products().Where(Or(Q("title", "Stool"), Q("title", "Desk Lamp"), Q("label", "c"))),
			[]string{"Desk Lamp", "Lamp_Shade", "Stool"}},
		{"not keeps NULL", products().Where(Not(Q("note__icontains", "off"))),
			[]string{"Floor lamp", "Office Chair", "Stool"}},
		{"not of or", products().Where(Not(Q("title__startswith", "Desk").Or(Q("title__startswith", "Floor")))),
			[]string{"Lamp_Shade", "Office Chair", "Stool"}},
		{"not not", products().Where(Not(Not(Q("label", "a")))),
			[]string{"Desk Lamp", "Office Chair"}},
		{"nested", products().Where(Or(And(Q("category", d.chairs), Q("price__gt", 100)), Not(Q("in_stock", true)))),
			[]string{"Floor lamp", "Office Chair"}},
		{"with filter", products().Filter("category", d.lamps).Where(Q("price__lt", 20).Or(Q("stock", 0))),
			[]string{"Floor lamp", "Lamp_Shade"}},
		{"two wheres", products().Where(Q("label", "a").Or(Q("label", "b"))).Where(Q("category", d.chairs)),
			[]string{"Office Chair", "Stool"}},
		{"empty Q", products().Where(Condition{}), []string{"Desk Lamp", "Floor lamp", "Lamp_Shade", "Office Chair", "Stool"}},
		{"empty and", products().Where(And()), []string{"Desk Lamp", "Floor lamp", "Lamp_Shade", "Office Chair", "Stool"}},
		{"empty or", products().Where(Or(Condition{})), []string{"Desk Lamp", "Floor lamp", "Lamp_Shade", "Office Chair", "Stool"}},
	} {
		if got := sortedTitles(t, tc.qs); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q; want %q", tc.name, got, tc.want)
		}
	}

	// Not matches Exclude, NULL rows included.
	if not, excl := sortedTitles(t, products().Where(Not(Q("note__icontains", "off")))),
		sortedTitles(t, products().Exclude("note__icontains", "off")); !slices.Equal(not, excl) {
		t.Errorf("Not %q but Exclude %q", not, excl)
	}

	ctx := context.Background()
	cheap := Q("price__lt", 20).Or(Q("in_stock", false))
	if n, err := products().Where(cheap).Count(ctx); err != nil || n != 3 {
		t.Errorf("Count = %d, %v; want 3", n, err)
	}
	if n, err := products().Where(cheap).Update(ctx, Set{"stock": 99}); err != nil || n != 3 {
		t.Errorf("Update = %d, %v; want 3", n, err)
	}
	if got := sortedTitles(t, products().Filter("stock", 99)); !slices.Equal(got, []string{"Floor lamp", "Lamp_Shade", "Stool"}) {
		t.Errorf("updated %q", got)
	}
}

func TestQValuesAreParameters(t *testing.T) {
	db := testDB(t)
	seed(t, db)
	ctx := context.Background()
	attack := "'; DROP TABLE catalog_product; --"
	if got := titles(t, Objects[Product](db).Where(Q("title", attack).Or(Q("body__icontains", attack)))); len(got) != 0 {
		t.Errorf("matched %q", got)
	}
	if n, err := Objects[Product](db).Count(ctx); err != nil || n != 5 {
		t.Errorf("after the attempt: %d products, %v; want the table and its 5 rows", n, err)
	}

	m, err := model[Product]()
	if err != nil {
		t.Fatal(err)
	}
	b := &builder{}
	sql, err := query{conditions: []Condition{Not(Q("title", attack).Or(Q("price__gte", 3)))}}.where(m, b)
	if err != nil {
		t.Fatal(err)
	}
	want := ` WHERE NOT COALESCE(("catalog_product"."title" = $1 OR "catalog_product"."price" >= $2), FALSE)`
	if sql != want || len(b.args) != 2 || b.args[0] != attack {
		t.Errorf("SQL %s with %v; want %s with the values as parameters", sql, b.args, want)
	}
}

func TestQErrors(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	for cond, want := range map[*Condition]string{
		ptr(Q("price__near", 1)):                  "painless: Unsupported lookup 'near' for field 'price'",
		ptr(Q("title", "x").Or(Q("colour", 1))):   "painless: Cannot resolve keyword 'colour' into field.",
		ptr(Not(And(Q("price", "cheap")))):        "painless: Field 'price' expected a number but got \"cheap\" (string)",
		ptr(Or(Q("title", "x"), Q("stock", 1.5))): "painless: Field 'stock'",
	} {
		_, err := Objects[Product](db).Where(*cond).All(ctx)
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("error %v; want it to start with %s", err, want)
		}
	}
}
