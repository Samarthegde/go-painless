package painless

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Samarthegde/go-painless/schema"
)

func productModel(t *testing.T) *schema.ModelInfo {
	t.Helper()
	t.Cleanup(func() { registry.Store(nil) })
	if err := Setup(catalogApp()); err != nil {
		t.Fatal(err)
	}
	m, err := model[Product]()
	if err != nil {
		t.Fatal(err)
	}
	return m
}

const productColumns = `"catalog_product"."id", "catalog_product"."title", "catalog_product"."body", "catalog_product"."price", ` +
	`"catalog_product"."stock", "catalog_product"."in_stock", "catalog_product"."label", "catalog_product"."note", ` +
	`"catalog_product"."created_at", "catalog_product"."updated_at", "catalog_product"."category_id"`

func checkBuilt(t *testing.T, gotSQL string, gotArgs []any, err error, wantSQL string, wantArgs ...any) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if gotSQL != wantSQL {
		t.Errorf("SQL:\n got %s\nwant %s", gotSQL, wantSQL)
	}
	if len(gotArgs) != 0 || len(wantArgs) != 0 {
		if !reflect.DeepEqual(gotArgs, wantArgs) {
			t.Errorf("args = %#v, want %#v", gotArgs, wantArgs)
		}
	}
}

func TestSelectSQL(t *testing.T) {
	m := productModel(t)
	q := Objects[Product](nil).
		Filter("price__gte", 10).
		Exclude("title__icontains", "50%_off").
		OrderBy("-created_at", "title").
		Limit(20).Offset(40).q
	sql, args, _, err := q.selectSQL(m, "")
	checkBuilt(t, sql, args, err,
		`SELECT `+productColumns+` FROM "catalog_product" WHERE "catalog_product"."price" >= $1 `+
			`AND NOT COALESCE("catalog_product"."title" ILIKE $2, FALSE) `+
			`ORDER BY "catalog_product"."created_at" DESC, "catalog_product"."title" LIMIT 20 OFFSET 40`,
		10.0, `%50\%\_off%`)

	// Meta ordering applies when OrderBy is not called, and OrderBy() drops it.
	sql, _, _, err = Objects[Product](nil).q.selectSQL(m, "")
	checkBuilt(t, sql, nil, err, `SELECT `+productColumns+` FROM "catalog_product" ORDER BY "catalog_product"."title"`)
	sql, _, _, err = Objects[Product](nil).OrderBy().q.selectSQL(m, "")
	checkBuilt(t, sql, nil, err, `SELECT `+productColumns+` FROM "catalog_product"`)
	sql, _, _, err = Objects[Product](nil).OrderBy().q.selectSQL(m, "id")
	checkBuilt(t, sql, nil, err, `SELECT `+productColumns+` FROM "catalog_product" ORDER BY "catalog_product"."id"`)
}

func TestConditionSQL(t *testing.T) {
	m := productModel(t)
	tests := []struct {
		f    filter
		sql  string
		args []any
	}{
		{filter{lookup: "note", value: nil}, `"catalog_product"."note" IS NULL`, nil},
		{filter{lookup: "title__iexact", value: "x"}, `UPPER("catalog_product"."title") = UPPER($1)`, []any{"x"}},
		{filter{lookup: "title__startswith", value: `a\b`}, `"catalog_product"."title" LIKE $1`, []any{`a\\b%`}},
		{filter{lookup: "title__iendswith", value: "x"}, `"catalog_product"."title" ILIKE $1`, []any{"%x"}},
		{filter{lookup: "stock__in", value: []int32{1, 2}}, `"catalog_product"."stock" IN ($1, $2)`, []any{int64(1), int64(2)}},
		{filter{lookup: "stock__in", value: []int32{}}, `FALSE`, nil},
		{filter{lookup: "price__range", value: []int{1, 2}}, `"catalog_product"."price" BETWEEN $1 AND $2`, []any{1.0, 2.0}},
		{filter{lookup: "note__isnull", value: false}, `"catalog_product"."note" IS NOT NULL`, nil},
		{filter{lookup: "category_id", value: uint8(3), negate: true}, `NOT COALESCE("catalog_product"."category_id" = $1, FALSE)`, []any{int64(3)}},
	}
	for _, tt := range tests {
		b := &builder{}
		got, err := b.condition(m, tt.f)
		if err != nil || got != tt.sql || !reflect.DeepEqual(b.args, tt.args) {
			t.Errorf("%+v: got %s %#v, %v; want %s %#v", tt.f, got, b.args, err, tt.sql, tt.args)
		}
	}
}

// TestForeignKeyValues checks what a foreign key takes: an id, a saved
// instance of its model or a ForeignKey to it, where an unset ForeignKey on a
// nullable key means NULL, as Save stores it.
func TestForeignKeyValues(t *testing.T) {
	productModel(t)
	m, err := model[Category]()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		value any
		sql   string
		args  []any
	}{
		{ForeignKey[Category]{}, `"catalog_category"."parent_id" IS NULL`, nil},
		{&ForeignKey[Category]{}, `"catalog_category"."parent_id" IS NULL`, nil},
		{ForeignKey[Category]{ID: 2}, `"catalog_category"."parent_id" = $1`, []any{int64(2)}},
		{Category{Model: Model{ID: 2}}, `"catalog_category"."parent_id" = $1`, []any{int64(2)}},
		{int64(2), `"catalog_category"."parent_id" = $1`, []any{int64(2)}},
	}
	for _, tt := range tests {
		b := &builder{}
		got, err := b.condition(m, filter{lookup: "parent", value: tt.value})
		if err != nil || got != tt.sql || !reflect.DeepEqual(b.args, tt.args) {
			t.Errorf("parent = %#v: got %s %#v, %v; want %s %#v", tt.value, got, b.args, err, tt.sql, tt.args)
		}
	}
	sql, args, err := Objects[Category](nil).q.updateSQL(m, Set{"parent": ForeignKey[Category]{}})
	checkBuilt(t, sql, args, err, `UPDATE "catalog_category" SET "parent_id" = $1`, nil)
}

func TestCountExistsUpdateDeleteSQL(t *testing.T) {
	m := productModel(t)
	filtered := Objects[Product](nil).Filter("in_stock", true)

	sql, args, err := filtered.q.countSQL(m)
	checkBuilt(t, sql, args, err, `SELECT count(*) FROM "catalog_product" WHERE "catalog_product"."in_stock" = $1`, true)
	sql, args, err = filtered.Limit(2).q.countSQL(m)
	checkBuilt(t, sql, args, err,
		`SELECT count(*) FROM (SELECT 1 FROM "catalog_product" WHERE "catalog_product"."in_stock" = $1 LIMIT 2) AS sliced`, true)
	sql, args, err = filtered.Offset(1).q.existsSQL(m)
	checkBuilt(t, sql, args, err,
		`SELECT EXISTS (SELECT 1 FROM "catalog_product" WHERE "catalog_product"."in_stock" = $1 OFFSET 1)`, true)

	sql, args, err = filtered.q.updateSQL(m, Set{"price": 9.5, "note": nil, "category": Category{Model: Model{ID: 4}}})
	checkBuilt(t, sql, args, err,
		`UPDATE "catalog_product" SET "category_id" = $1, "note" = $2, "price" = $3 WHERE "catalog_product"."in_stock" = $4`,
		int64(4), nil, 9.5, true)
	sql, args, err = filtered.q.deleteSQL(m)
	checkBuilt(t, sql, args, err, `DELETE FROM "catalog_product" WHERE "catalog_product"."in_stock" = $1`, true)
	sql, _, err = Objects[Product](nil).q.deleteSQL(m)
	checkBuilt(t, sql, nil, err, `DELETE FROM "catalog_product"`)
}

func TestBuildErrors(t *testing.T) {
	m := productModel(t)
	all := Objects[Product](nil)
	tests := []struct {
		build func() error
		want  string
	}{
		{func() error { _, _, _, err := all.Limit(-1).q.selectSQL(m, ""); return err }, "Limit and Offset can't be negative"},
		{func() error { _, _, err := all.Offset(-1).q.countSQL(m); return err }, "Limit and Offset can't be negative"},
		{func() error { _, _, err := all.Limit(1).q.updateSQL(m, Set{"price": 1}); return err }, "Cannot use Limit or Offset with Update"},
		{func() error { _, _, err := all.Offset(1).q.deleteSQL(m); return err }, "Cannot use Limit or Offset with Delete"},
		{func() error { _, _, err := all.q.updateSQL(m, Set{}); return err }, "Update needs at least one field"},
		{func() error { _, _, err := all.q.updateSQL(m, Set{"titel": "x"}); return err }, "Cannot resolve keyword 'titel'"},
		{func() error { _, _, err := all.q.updateSQL(m, Set{"title": nil}); return err }, "Field 'title' can't be set to NULL"},
		{func() error { _, _, err := all.q.updateSQL(m, Set{"price": "x"}); return err }, "Field 'price' expected a number"},
		{func() error { _, _, err := all.q.updateSQL(m, Set{"tags": 1}); return err }, "is a ManyToMany field"},
		{func() error { _, _, err := all.Filter("category", Tag{Model: Model{ID: 1}}).q.countSQL(m); return err },
			`painless: Cannot query "Tag object (1)": Must be "Category" instance.`},
		{func() error { _, _, err := all.Filter("category", &ForeignKey[Tag]{ID: 1}).q.countSQL(m); return err },
			`painless: Cannot query "Tag object (1)": Must be "Category" instance.`},
		{func() error { _, _, err := all.q.updateSQL(m, Set{"category": Tag{Model: Model{ID: 2}}}); return err },
			`painless: Cannot query "Tag object (2)": Must be "Category" instance.`},
		{func() error { _, _, err := all.Filter("category", Category{}).q.countSQL(m); return err },
			"painless: Model instances passed to related filters must be saved."},
		{func() error { _, _, err := all.Filter("category", struct{ ID int64 }{ID: 1}).q.countSQL(m); return err },
			"Field 'category' expected an id or a model but got"},
		{func() error { _, _, err := all.Filter("id", Product{Model: Model{ID: 1}}).q.countSQL(m); return err },
			"Field 'id' expected a whole number but got"},
	}
	for _, tt := range tests {
		if err := tt.build(); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("error = %v, want %q", err, tt.want)
		}
	}
}
