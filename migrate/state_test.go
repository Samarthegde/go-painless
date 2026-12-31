package migrate_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/migrate"
	"github.com/Samarthegde/go-painless/schema"
)

// Test models covering every field type and tag option.

type Category struct {
	painless.Model
	Name    string                        `painless:"max_length=100,unique"`
	Parent  painless.ForeignKey[Category] `painless:"null,on_delete=set_null"`
	Related painless.ManyToMany[Category]
}

type Tag struct {
	painless.Model
	Name string `painless:"max_length=50,unique"`
}

type Product struct {
	painless.Model
	Title     string                        `painless:"max_length=200,unique,verbose_name=title"`
	Body      string                        `painless:"text,blank"`
	Price     float64                       `painless:"default=0"`
	Weight    float32                       `painless:"default=1.5"`
	Stock     int                           `painless:"default=0"`
	Sold      int64                         ``
	Rank      int32                         `painless:"db_index"`
	Shelf     int16                         `painless:"default=-3"`
	InStock   bool                          `painless:"default=true,db_index"`
	Note      *string                       `painless:"max_length=500"`
	Rating    *float64                      ``
	CreatedAt time.Time                     `painless:"auto_now_add"`
	UpdatedAt time.Time                     `painless:"auto_now"`
	Category  painless.ForeignKey[Category] `painless:"on_delete=protect"`
	Tags      painless.ManyToMany[Tag]      ``
	Legacy    string                        `painless:"max_length=10,db_column=legacy_code,default='a, b'"`
	Order     int                           `painless:"default=0"`
}

func (Product) Meta() painless.Meta {
	return painless.Meta{
		Ordering:       []string{"-created_at"},
		Indexes:        []painless.Index{{Fields: []string{"category", "-created_at"}}},
		UniqueTogether: [][]string{{"category", "title"}},
	}
}

type OrderItem struct {
	painless.Model
	Product  painless.ForeignKey[Product] `painless:"on_delete=cascade,unique"`
	Quantity int16                        `painless:"default=1"`
	User     *int64                       ``
}

type Shelf struct {
	painless.Model
	Owner    painless.ForeignKey[Tag]     `painless:"on_delete=restrict"`
	Backup   painless.ForeignKey[Tag]     `painless:"null,on_delete=do_nothing"`
	Products painless.ManyToMany[Product] `painless:"db_table=shelf_products"`
}

func (Shelf) Meta() painless.Meta { return painless.Meta{Table: "custom_shelves"} }

// AModelWhoseNameIsLongEnoughToPushItsTableNamePastPostgresLimit has names
// long enough for every generated identifier to need shortening.
type AModelWhoseNameIsLongEnoughToPushItsTableNamePastPostgresLimit struct {
	painless.Model
	LongFieldNameNeedingTruncationInIndexAlpha int `painless:"db_index"`
	LongFieldNameNeedingTruncationInIndexBeta  int `painless:"db_index"`
}

type longModel = AModelWhoseNameIsLongEnoughToPushItsTableNamePastPostgresLimit

// testModels are the test models in an order where every relation points
// backwards, so creating them in this order works.
var testModels = []any{Category{}, Tag{}, Product{}, OrderItem{}, Shelf{}, longModel{}}

func testRegistry(t *testing.T) *schema.Registry {
	t.Helper()
	r, err := schema.Build(schema.AppSpec{Label: "catalog", Models: testModels})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// createOps turns a state's models into CreateModel operations, in the
// order of testModels.
func createOps(s *migrate.State, app string, names ...string) []migrate.Operation {
	var ops []migrate.Operation
	for _, name := range names {
		m := s.Model(app, name)
		ops = append(ops, migrate.CreateModel{
			Name: m.Name, Table: m.Table, Fields: m.Fields, Indexes: m.Indexes, UniqueTogether: m.UniqueTogether,
		})
	}
	return ops
}

func replay(t *testing.T, app string, ops ...migrate.Operation) *migrate.State {
	t.Helper()
	m := migrate.Migration{Name: "0001_test", Operations: ops}
	r := migrate.NewRegistry()
	r.Register(app, m)
	g, err := r.Graph()
	if err != nil {
		t.Fatal(err)
	}
	s, err := g.State(g.Order())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestFromRegistryMatchesHandWrittenMigration checks that the state read from
// models equals the state replayed from CreateModel operations written the
// way a migration file writes them, with default names left out.
func TestFromRegistryMatchesHandWrittenMigration(t *testing.T) {
	r := testRegistry(t)
	got := migrate.FromRegistry(r)

	productIndex := schema.IndexName("catalog_product", []string{"category_id", "-created_at"})
	long := r.Models()[5]
	want := replay(t, "catalog",
		migrate.CreateModel{Name: "Category", Fields: []migrate.Field{
			{Name: "id", Type: migrate.Auto},
			{Name: "name", Type: migrate.Varchar, MaxLength: 100, Unique: true},
			{Name: "parent", Type: migrate.ForeignKey, To: "catalog.Category", OnDelete: migrate.SetNull, Null: true, Index: true},
			{Name: "related", Type: migrate.ManyToMany, To: "catalog.Category"},
		}},
		migrate.CreateModel{Name: "Tag", Fields: []migrate.Field{
			{Name: "id", Type: migrate.Auto},
			{Name: "name", Type: migrate.Varchar, MaxLength: 50, Unique: true},
		}},
		migrate.CreateModel{
			Name: "Product",
			Fields: []migrate.Field{
				{Name: "id", Type: migrate.Auto},
				{Name: "title", Type: migrate.Varchar, MaxLength: 200, Unique: true},
				{Name: "body", Type: migrate.Text},
				{Name: "price", Type: migrate.Double, Default: 0},
				{Name: "weight", Type: migrate.Real, Default: 1.5},
				{Name: "stock", Type: migrate.BigInt, Default: 0},
				{Name: "sold", Type: migrate.BigInt},
				{Name: "rank", Type: migrate.Integer, Index: true},
				{Name: "shelf", Type: migrate.SmallInt, Default: -3},
				{Name: "in_stock", Type: migrate.Boolean, Default: true, Index: true},
				{Name: "note", Type: migrate.Varchar, MaxLength: 500, Null: true},
				{Name: "rating", Type: migrate.Double, Null: true},
				{Name: "created_at", Type: migrate.Timestamp},
				{Name: "updated_at", Type: migrate.Timestamp},
				{Name: "category", Type: migrate.ForeignKey, To: "catalog.Category", OnDelete: migrate.Protect, Index: true},
				{Name: "tags", Type: migrate.ManyToMany, To: "catalog.Tag"},
				{Name: "legacy", Type: migrate.Varchar, MaxLength: 10, Column: "legacy_code", Default: "a, b"},
				{Name: "order", Type: migrate.BigInt, Default: 0},
			},
			Indexes:        []migrate.Index{{Name: productIndex, Fields: []string{"category", "-created_at"}}},
			UniqueTogether: [][]string{{"category", "title"}},
		},
		migrate.CreateModel{Name: "OrderItem", Fields: []migrate.Field{
			{Name: "id", Type: migrate.Auto},
			{Name: "product", Type: migrate.ForeignKey, To: "catalog.Product", OnDelete: migrate.Cascade, Unique: true},
			{Name: "quantity", Type: migrate.SmallInt, Default: 1},
			{Name: "user", Type: migrate.BigInt, Null: true},
		}},
		migrate.CreateModel{Name: "Shelf", Table: "custom_shelves", Fields: []migrate.Field{
			{Name: "id", Type: migrate.Auto},
			{Name: "owner", Type: migrate.ForeignKey, To: "catalog.Tag", OnDelete: migrate.Restrict, Index: true},
			{Name: "backup", Type: migrate.ForeignKey, To: "catalog.Tag", OnDelete: migrate.DoNothing, Null: true, Index: true},
			{Name: "products", Type: migrate.ManyToMany, To: "catalog.Product", JoinTable: "shelf_products"},
		}},
		migrate.CreateModel{Name: long.Name, Fields: []migrate.Field{
			{Name: "id", Type: migrate.Auto},
			{Name: "long_field_name_needing_truncation_in_index_alpha", Type: migrate.BigInt, Index: true},
			{Name: "long_field_name_needing_truncation_in_index_beta", Type: migrate.BigInt, Index: true},
		}},
	)
	if !reflect.DeepEqual(got.Models(), want.Models()) {
		for i, m := range got.Models() {
			if w := want.Models()[i]; !reflect.DeepEqual(m, w) {
				t.Errorf("%s:\n got  %+v\n want %+v", m.Label(), m, w)
			}
		}
	}
	if n := len(long.Table); n != schema.MaxIdentifierLength {
		t.Errorf("long table name %q has %d characters, want it shortened to %d", long.Table, n, schema.MaxIdentifierLength)
	}
}

func baseOps() []migrate.Operation {
	return []migrate.Operation{
		migrate.CreateModel{Name: "Tag", Fields: []migrate.Field{
			{Name: "id", Type: migrate.Auto},
			{Name: "name", Type: migrate.Varchar, MaxLength: 50},
		}},
		migrate.CreateModel{
			Name: "Item",
			Fields: []migrate.Field{
				{Name: "id", Type: migrate.Auto},
				{Name: "title", Type: migrate.Varchar, MaxLength: 100},
				{Name: "code", Type: migrate.Varchar, MaxLength: 10, Column: "legacy_code"},
				{Name: "tag", Type: migrate.ForeignKey, To: "shop.Tag", OnDelete: migrate.Cascade, Index: true},
				{Name: "tags", Type: migrate.ManyToMany, To: "shop.Tag"},
				{Name: "links", Type: migrate.ManyToMany, To: "shop.Tag", JoinTable: "custom_links"},
			},
			Indexes:        []migrate.Index{{Name: "item_title_idx", Fields: []string{"-title", "code"}}},
			UniqueTogether: [][]string{{"title", "tag"}},
		},
	}
}

func TestStateChanges(t *testing.T) {
	tests := []struct {
		name  string
		ops   []migrate.Operation
		check func(t *testing.T, s *migrate.State)
	}{
		{
			name: "RenameModel moves default names and references",
			ops:  []migrate.Operation{migrate.RenameModel{OldName: "Tag", NewName: "Label"}},
			check: func(t *testing.T, s *migrate.State) {
				if s.Model("shop", "Tag") != nil {
					t.Error("old model still there")
				}
				if got := s.Model("shop", "Label").Table; got != "shop_label" {
					t.Errorf("table = %q, want shop_label", got)
				}
				item := s.Model("shop", "Item")
				for _, name := range []string{"tag", "tags", "links"} {
					if got := item.Field(name).To; got != "shop.Label" {
						t.Errorf("%s.To = %q, want shop.Label", name, got)
					}
				}
			},
		},
		{
			name: "RenameModel moves join tables with default names only",
			ops:  []migrate.Operation{migrate.RenameModel{OldName: "Item", NewName: "Product"}},
			check: func(t *testing.T, s *migrate.State) {
				p := s.Model("shop", "Product")
				if p.Table != "shop_product" || p.Field("tags").JoinTable != "shop_product_tags" ||
					p.Field("links").JoinTable != "custom_links" {
					t.Errorf("got table %q, join tables %q and %q", p.Table, p.Field("tags").JoinTable, p.Field("links").JoinTable)
				}
			},
		},
		{
			name: "RenameModel keeps a custom table",
			ops: []migrate.Operation{
				migrate.AlterModelTable{Name: "Item", Table: "things"},
				migrate.RenameModel{OldName: "Item", NewName: "Product"},
			},
			check: func(t *testing.T, s *migrate.State) {
				if got := s.Model("shop", "Product").Table; got != "things" {
					t.Errorf("table = %q, want things", got)
				}
			},
		},
		{
			name: "AlterModelTable moves default join tables, and empty means the default",
			ops: []migrate.Operation{
				migrate.AlterModelTable{Name: "Item", Table: "things"},
			},
			check: func(t *testing.T, s *migrate.State) {
				item := s.Model("shop", "Item")
				if item.Table != "things" || item.Field("tags").JoinTable != "things_tags" {
					t.Errorf("got table %q, join table %q", item.Table, item.Field("tags").JoinTable)
				}
				back := replay(t, "shop", append(baseOps(),
					migrate.AlterModelTable{Name: "Item", Table: "things"},
					migrate.AlterModelTable{Name: "Item"})...)
				if got := back.Model("shop", "Item"); got.Table != "shop_item" || got.Field("tags").JoinTable != "shop_item_tags" {
					t.Errorf("after resetting: table %q, join table %q", got.Table, got.Field("tags").JoinTable)
				}
			},
		},
		{
			name: "RenameField moves a default column and the field's references",
			ops: []migrate.Operation{
				migrate.RenameField{Model: "Item", OldName: "title", NewName: "name"},
				migrate.RenameField{Model: "Item", OldName: "code", NewName: "sku"},
				migrate.RenameField{Model: "Item", OldName: "tag", NewName: "label"},
				migrate.RenameField{Model: "Item", OldName: "tags", NewName: "labels"},
				migrate.RenameField{Model: "Item", OldName: "links", NewName: "refs"},
			},
			check: func(t *testing.T, s *migrate.State) {
				item := s.Model("shop", "Item")
				cols := map[string]string{"name": "name", "sku": "legacy_code", "label": "label_id"}
				for field, want := range cols {
					if got := item.Field(field).Column; got != want {
						t.Errorf("%s column = %q, want %q", field, got, want)
					}
				}
				if got := item.Field("labels").JoinTable; got != "shop_item_labels" {
					t.Errorf("labels join table = %q", got)
				}
				if got := item.Field("refs").JoinTable; got != "custom_links" {
					t.Errorf("refs join table = %q", got)
				}
				if got := item.Indexes[0].Fields; !reflect.DeepEqual(got, []string{"-name", "sku"}) {
					t.Errorf("index fields = %v", got)
				}
				if got := item.UniqueTogether; !reflect.DeepEqual(got, [][]string{{"name", "label"}}) {
					t.Errorf("unique_together = %v", got)
				}
			},
		},
		{
			name: "AddField, AlterField and RemoveField",
			ops: []migrate.Operation{
				migrate.AddField{Model: "Item", Field: migrate.Field{Name: "price", Type: migrate.Double, Default: 2}},
				migrate.AlterField{Model: "Item", Field: migrate.Field{Name: "title", Type: migrate.Text, Null: true}},
				migrate.RemoveField{Model: "Item", Name: "links"},
			},
			check: func(t *testing.T, s *migrate.State) {
				item := s.Model("shop", "Item")
				want := migrate.Field{Name: "price", Type: migrate.Double, Column: "price", Default: 2.0}
				if got := *item.Field("price"); got != want {
					t.Errorf("price = %+v, want %+v", got, want)
				}
				want = migrate.Field{Name: "title", Type: migrate.Text, Column: "title", Null: true}
				if got := *item.Field("title"); got != want {
					t.Errorf("title = %+v, want %+v", got, want)
				}
				if item.Field("links") != nil {
					t.Error("links not removed")
				}
			},
		},
		{
			name: "indexes and unique_together",
			ops: []migrate.Operation{
				migrate.RemoveIndex{Model: "Item", Name: "item_title_idx"},
				migrate.AddIndex{Model: "Item", Index: migrate.Index{Name: "item_code_idx", Fields: []string{"code"}}},
				migrate.AlterUniqueTogether{Model: "Item", UniqueTogether: [][]string{{"code", "tag"}, {"title"}}},
			},
			check: func(t *testing.T, s *migrate.State) {
				item := s.Model("shop", "Item")
				if want := []migrate.Index{{Name: "item_code_idx", Fields: []string{"code"}}}; !reflect.DeepEqual(item.Indexes, want) {
					t.Errorf("indexes = %v", item.Indexes)
				}
				if want := [][]string{{"code", "tag"}, {"title"}}; !reflect.DeepEqual(item.UniqueTogether, want) {
					t.Errorf("unique_together = %v", item.UniqueTogether)
				}
			},
		},
		{
			name: "DeleteModel after its references are gone; RunSQL and RunGo change nothing",
			ops: []migrate.Operation{
				migrate.DeleteModel{Name: "Item"},
				migrate.DeleteModel{Name: "Tag"},
				migrate.RunSQL{SQL: "SELECT 1"},
			},
			check: func(t *testing.T, s *migrate.State) {
				if len(s.Models()) != 0 {
					t.Errorf("models left: %v", s.Models())
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.check(t, replay(t, "shop", append(baseOps(), tt.ops...)...))
		})
	}
}

func TestStateErrors(t *testing.T) {
	tests := []struct {
		op   migrate.Operation
		want string
	}{
		{migrate.AddField{Model: "Nope", Field: migrate.Field{Name: "x", Type: migrate.BigInt}},
			"shop.0002_bad: operation 1 (Add field x to nope): model shop.Nope does not exist at this point in the migrations"},
		{migrate.AddField{Model: "Item", Field: migrate.Field{Name: "title", Type: migrate.BigInt}},
			"shop.Item already has a field title"},
		{migrate.AddField{Model: "Item", Field: migrate.Field{Name: "other", Type: migrate.BigInt, Column: "legacy_code"}},
			`field other uses column "legacy_code", already used by code`},
		{migrate.AddField{Model: "Item", Field: migrate.Field{Name: "cat", Type: migrate.ForeignKey, To: "shop.Missing", OnDelete: migrate.Cascade}},
			"field cat points to shop.Missing, which does not exist at this point in the migrations"},
		{migrate.AddField{Model: "Item", Field: migrate.Field{Name: "cat", Type: migrate.ForeignKey, To: "shop.Tag"}},
			"OnDelete must be one of"},
		{migrate.AddField{Model: "Item", Field: migrate.Field{Name: "cat", Type: migrate.ForeignKey, To: "shop.Tag", OnDelete: migrate.SetNull}},
			"OnDelete set_null needs Null"},
		{migrate.AddField{Model: "Item", Field: migrate.Field{Name: "s", Type: migrate.Varchar}},
			"a Varchar needs a positive MaxLength"},
		{migrate.AddField{Model: "Item", Field: migrate.Field{Name: "n", Type: migrate.BigInt, Default: "abc"}},
			"field n: default abc (string) is not a whole number"},
		{migrate.AddField{Model: "Item", Field: migrate.Field{Name: "n", Type: migrate.SmallInt, Default: 40000}},
			"40000 does not fit a smallint column"},
		{migrate.AddField{Model: "Item", Field: migrate.Field{Name: "n", Type: "decimal"}},
			`unknown type "decimal"`},
		{migrate.AddField{Model: "Item", Field: migrate.Field{Name: "n", Type: migrate.BigInt, Null: true}, OneOffDefault: 0},
			"OneOffDefault is only for a non-null field without a Default"},
		{migrate.AddField{Model: "Item", Field: migrate.Field{Name: "at", Type: migrate.Timestamp}, OneOffDefault: "yesterday"},
			`OneOffDefault yesterday (string) is not "now" or an RFC 3339 time`},
		{migrate.AddField{Model: "Item", Field: migrate.Field{Name: "at", Type: migrate.Timestamp, Default: "now"}},
			"a Timestamp can't have a Default"},
		{migrate.AddField{Model: "Item", Field: migrate.Field{Name: "t", Type: migrate.ManyToMany, To: "shop.Tag", JoinTable: "shop_item"}},
			`table "shop_item" is already used by shop.Item`},
		{migrate.RemoveField{Model: "Item", Name: "code"}, "shop.Item.code is used by index item_title_idx; remove the index first"},
		{migrate.RemoveField{Model: "Item", Name: "tag"}, "shop.Item.tag is used by unique_together; alter it first"},
		{migrate.RemoveField{Model: "Item", Name: "id"}, "the id primary key of shop.Item can't be changed"},
		{migrate.RemoveField{Model: "Item", Name: "nope"}, "shop.Item has no field nope"},
		{migrate.AlterField{Model: "Item", Field: migrate.Field{Name: "tags", Type: migrate.BigInt}},
			"AlterField can't turn tags into or out of a ManyToMany"},
		{migrate.AlterField{Model: "Item", Field: migrate.Field{Name: "tags", Type: migrate.ManyToMany, To: "shop.Item"}},
			"AlterField can't change what ManyToMany tags points to"},
		{migrate.AlterField{Model: "Item", Field: migrate.Field{Name: "title", Type: migrate.Text}, OneOffDefault: "x"},
			"OneOffDefault is only for a nullable field becoming non-null"},
		{migrate.RenameField{Model: "Item", OldName: "title", NewName: "code"}, "shop.Item already has a field code"},
		{migrate.DeleteModel{Name: "Tag"}, "shop.Tag is still referred to by shop.Item.tag, shop.Item.tags, shop.Item.links"},
		{migrate.CreateModel{Name: "Tag"}, "model shop.Tag already exists"},
		{migrate.CreateModel{Name: "Bare", Fields: []migrate.Field{{Name: "x", Type: migrate.BigInt}}},
			"a model needs exactly one Auto field"},
		{migrate.CreateModel{Name: "Other", Table: "shop_tag", Fields: []migrate.Field{{Name: "id", Type: migrate.Auto}}},
			`table "shop_tag" is already used by shop.Tag`},
		{migrate.RenameModel{OldName: "Item", NewName: "Tag"}, "model shop.Tag already exists"},
		{migrate.AlterModelTable{Name: "Item", Table: "shop_tag"}, `table "shop_tag" is already used by shop.Tag`},
		{migrate.AddIndex{Model: "Tag", Index: migrate.Index{Name: "item_title_idx", Fields: []string{"name"}}},
			`index name "item_title_idx" is already used by shop.Item`},
		{migrate.AddIndex{Model: "Item", Index: migrate.Index{Name: "x_idx", Fields: []string{"tags"}}},
			`index x_idx refers to "tags", which is not a field with a column on shop.Item`},
		{migrate.RemoveIndex{Model: "Item", Name: "nope"}, "shop.Item has no index nope"},
		{migrate.AlterUniqueTogether{Model: "Item", UniqueTogether: [][]string{{"nope"}}},
			`unique_together refers to "nope", which is not a field with a column on shop.Item`},
		{migrate.RunSQL{}, "RunSQL needs SQL"},
		{migrate.RunGo{}, "RunGo needs Code"},
	}
	for _, tt := range tests {
		t.Run(tt.op.Describe(), func(t *testing.T) {
			r := migrate.NewRegistry()
			r.Register("shop", migrate.Migration{Name: "0001_initial", Operations: baseOps()})
			r.Register("shop", migrate.Migration{
				Name:         "0002_bad",
				Dependencies: []migrate.Dep{{App: "shop", Name: "0001_initial"}},
				Operations:   []migrate.Operation{tt.op},
			})
			g, err := r.Graph()
			if err != nil {
				t.Fatal(err)
			}
			_, err = g.State(g.Order())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v\nwant it to contain %q", err, tt.want)
			}
		})
	}
}

func TestCloneIsIndependent(t *testing.T) {
	s := replay(t, "shop", baseOps()...)
	c := s.Clone()
	c.Model("shop", "Item").Fields[1].MaxLength = 999
	c.Model("shop", "Item").Indexes[0].Fields[0] = "changed"
	c.Model("shop", "Item").UniqueTogether[0][0] = "changed"
	item := s.Model("shop", "Item")
	if item.Fields[1].MaxLength != 100 || item.Indexes[0].Fields[0] != "-title" || item.UniqueTogether[0][0] != "title" {
		t.Errorf("changing the clone changed the original: %+v", item)
	}
}

func TestTimestampOneOffDefault(t *testing.T) {
	for _, v := range []string{migrate.TimestampNow, "2026-01-02T15:04:05Z", "2026-01-02T15:04:05+05:30"} {
		replay(t, "shop", append(baseOps(),
			migrate.AddField{Model: "Item", Field: migrate.Field{Name: "at", Type: migrate.Timestamp}, OneOffDefault: v},
		)...)
	}
}
