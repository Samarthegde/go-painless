package schema_test

import (
	"reflect"
	"testing"
	"time"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/schema"
)

// Test models covering every field type and tag option.

type Category struct {
	painless.Model
	Name   string                        `painless:"max_length=100,unique"`
	Parent painless.ForeignKey[Category] `painless:"null,on_delete=set_null"`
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
	Computed  string                        `painless:"-"`
	cache     string
}

func (Product) Meta() painless.Meta {
	return painless.Meta{
		Ordering:       []string{"-created_at"},
		Indexes:        []painless.Index{{Fields: []string{"category", "-created_at"}}, {Fields: []string{"title"}, Name: "product_title_idx"}},
		UniqueTogether: [][]string{{"category", "title"}},
	}
}

type OrderItem struct {
	painless.Model
	Product  painless.ForeignKey[Product] `painless:"on_delete=cascade,unique"`
	Quantity int16                        `painless:"default=1"`
	Comment  *string                      `painless:"text"`
}

type Shelf struct {
	painless.Model
	Label string                   `painless:"max_length=20"`
	Tags  painless.ManyToMany[Tag] `painless:"db_table=shelf_tag_links"`
}

func (*Shelf) Meta() painless.Meta { return painless.Meta{Table: "legacy_shelves"} }

type Node struct {
	painless.Model
	Links painless.ManyToMany[Node]
}

func buildCatalog(t *testing.T) *schema.Registry {
	t.Helper()
	r, err := schema.Build(schema.AppSpec{Label: "catalog", Models: []any{
		Category{}, Tag{}, &Product{}, OrderItem{}, Shelf{}, Node{},
	}})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return r
}

func model(t *testing.T, r *schema.Registry, v any) *schema.ModelInfo {
	t.Helper()
	m, ok := r.Model(reflect.TypeOf(v))
	if !ok {
		t.Fatalf("%T is not registered", v)
	}
	return m
}

func TestTableNames(t *testing.T) {
	r := buildCatalog(t)
	tests := []struct {
		model any
		label string
		table string
	}{
		{Product{}, "catalog.Product", "catalog_product"},
		{OrderItem{}, "catalog.OrderItem", "catalog_orderitem"},
		{Shelf{}, "catalog.Shelf", "legacy_shelves"},
	}
	for _, tt := range tests {
		m := model(t, r, tt.model)
		if m.Label() != tt.label || m.Table != tt.table {
			t.Errorf("%T: label %q table %q, want %q %q", tt.model, m.Label(), m.Table, tt.label, tt.table)
		}
	}
	if m, ok := r.Model(reflect.TypeFor[*Product]()); !ok || m.Name != "Product" {
		t.Errorf("Model(*Product) = %v, %v, want catalog.Product", m, ok)
	}
}

// want describes the expected column-level facts of one field.
type want struct {
	column     string
	colType    string
	null       bool
	unique     bool
	dbIndex    bool
	def        any
	autoNow    bool
	autoNowAdd bool
	blank      bool
	verbose    string
	onDelete   schema.OnDelete
	related    string
}

func TestProductFieldsMapToColumns(t *testing.T) {
	m := model(t, buildCatalog(t), Product{})
	expected := map[string]want{
		"id":         {column: "id", colType: "bigserial", verbose: "ID"},
		"title":      {column: "title", colType: "varchar(200)", unique: true, verbose: "title"},
		"body":       {column: "body", colType: "text", blank: true, verbose: "body"},
		"price":      {column: "price", colType: "double precision", def: 0.0, verbose: "price"},
		"weight":     {column: "weight", colType: "real", def: 1.5, verbose: "weight"},
		"stock":      {column: "stock", colType: "bigint", def: int64(0), verbose: "stock"},
		"sold":       {column: "sold", colType: "bigint", verbose: "sold"},
		"rank":       {column: "rank", colType: "integer", dbIndex: true, verbose: "rank"},
		"shelf":      {column: "shelf", colType: "smallint", def: int64(-3), verbose: "shelf"},
		"in_stock":   {column: "in_stock", colType: "boolean", def: true, dbIndex: true, verbose: "in stock"},
		"note":       {column: "note", colType: "varchar(500)", null: true, verbose: "note"},
		"rating":     {column: "rating", colType: "double precision", null: true, verbose: "rating"},
		"created_at": {column: "created_at", colType: "timestamptz", autoNowAdd: true, verbose: "created at"},
		"updated_at": {column: "updated_at", colType: "timestamptz", autoNow: true, verbose: "updated at"},
		"category":   {column: "category_id", colType: "bigint", dbIndex: true, onDelete: schema.Protect, related: "catalog.Category", verbose: "category"},
		"tags":       {column: "", colType: "", related: "catalog.Tag", verbose: "tags"},
		"legacy":     {column: "legacy_code", colType: "varchar(10)", def: "a, b", verbose: "legacy"},
		"order":      {column: "order", colType: "bigint", def: int64(0), verbose: "order"},
	}
	var names []string
	for _, f := range m.Fields {
		names = append(names, f.Name)
	}
	wantOrder := []string{"id", "title", "body", "price", "weight", "stock", "sold", "rank", "shelf", "in_stock",
		"note", "rating", "created_at", "updated_at", "category", "tags", "legacy", "order"}
	if !reflect.DeepEqual(names, wantOrder) {
		t.Fatalf("fields = %v, want %v (Computed and cache are not fields)", names, wantOrder)
	}
	for _, f := range m.Fields {
		w := expected[f.Name]
		related := ""
		if f.Related != nil {
			related = f.Related.Label()
		}
		got := want{f.Column, f.ColumnType(), f.Null, f.Unique, f.DBIndex, f.Default, f.AutoNow, f.AutoNowAdd,
			f.Blank, f.VerboseName, f.OnDelete, related}
		if !reflect.DeepEqual(got, w) {
			t.Errorf("field %s = %+v\nwant           %+v", f.Name, got, w)
		}
	}
	if id := m.Field("id"); !id.PrimaryKey || id.Type != schema.TypeAuto {
		t.Errorf("id field = %+v, want the auto primary key", id)
	}
}

func TestFieldsReadAndWriteTheirStructField(t *testing.T) {
	m := model(t, buildCatalog(t), Product{})
	p := Product{Title: "Lamp", Category: painless.ForeignKey[Category]{ID: 7}}
	p.ID = 3
	v := reflect.ValueOf(p)
	if got := v.FieldByIndex(m.Field("id").Index).Int(); got != 3 {
		t.Errorf("id index reads %d, want 3", got)
	}
	if got := v.FieldByIndex(m.Field("title").Index).String(); got != "Lamp" {
		t.Errorf("title index reads %q, want Lamp", got)
	}
	if got := v.FieldByIndex(m.Field("category").Index).Field(0).Int(); got != 7 {
		t.Errorf("category index reads ID %d, want 7", got)
	}
}

func TestRelations(t *testing.T) {
	r := buildCatalog(t)

	parent := model(t, r, Category{}).Field("parent")
	if parent.Column != "parent_id" || !parent.Null || parent.OnDelete != schema.SetNull || parent.Related.Label() != "catalog.Category" {
		t.Errorf("self-referencing parent = %+v, want nullable parent_id to catalog.Category with set_null", parent)
	}

	product := model(t, r, OrderItem{}).Field("product")
	if !product.Unique || product.DBIndex || product.OnDelete != schema.Cascade {
		t.Errorf("unique foreign key = %+v, want unique, not separately indexed, cascade", product)
	}

	tags := model(t, r, Product{}).Field("tags")
	if tags.JoinTable != "catalog_product_tags" || tags.JoinFromColumn != "product_id" || tags.JoinToColumn != "tag_id" {
		t.Errorf("tags join = %s(%s, %s), want catalog_product_tags(product_id, tag_id)",
			tags.JoinTable, tags.JoinFromColumn, tags.JoinToColumn)
	}

	shelfTags := model(t, r, Shelf{}).Field("tags")
	if shelfTags.JoinTable != "shelf_tag_links" || shelfTags.JoinFromColumn != "shelf_id" {
		t.Errorf("db_table join = %s(%s, ...), want shelf_tag_links(shelf_id, ...)", shelfTags.JoinTable, shelfTags.JoinFromColumn)
	}

	links := model(t, r, Node{}).Field("links")
	if links.JoinTable != "catalog_node_links" || links.JoinFromColumn != "from_node_id" || links.JoinToColumn != "to_node_id" {
		t.Errorf("self many-to-many = %s(%s, %s), want catalog_node_links(from_node_id, to_node_id)",
			links.JoinTable, links.JoinFromColumn, links.JoinToColumn)
	}
}

func TestMeta(t *testing.T) {
	m := model(t, buildCatalog(t), Product{})
	if !reflect.DeepEqual(m.Ordering, []string{"-created_at"}) {
		t.Errorf("Ordering = %v", m.Ordering)
	}
	wantIndexes := []schema.Index{
		{Fields: []string{"category", "-created_at"}, Name: "catalog_pro_categor_17efd9_idx"},
		{Fields: []string{"title"}, Name: "product_title_idx"},
	}
	if !reflect.DeepEqual(m.Indexes, wantIndexes) {
		t.Errorf("Indexes = %+v, want %+v", m.Indexes, wantIndexes)
	}
	if !reflect.DeepEqual(m.UniqueTogether, [][]string{{"category", "title"}}) {
		t.Errorf("UniqueTogether = %v", m.UniqueTogether)
	}
	if got := model(t, buildCatalog(t), Tag{}); got.Ordering != nil || got.Indexes != nil {
		t.Errorf("a model without Meta has ordering %v and indexes %v, want none", got.Ordering, got.Indexes)
	}
}

func TestFieldNamesAreSorted(t *testing.T) {
	m := model(t, buildCatalog(t), Category{})
	if got, want := m.FieldNames(), []string{"id", "name", "parent"}; !reflect.DeepEqual(got, want) {
		t.Errorf("FieldNames() = %v, want %v", got, want)
	}
}

// Event has every kind of date field.
type Event struct {
	painless.Model
	On    painless.Date
	Ends  *painless.Date
	Opens painless.Date `painless:"default=2026-01-01"`
	Added painless.Date `painless:"auto_now_add"`
	Seen  painless.Date `painless:"auto_now"`
}

func TestDateFieldsMapToDateColumns(t *testing.T) {
	r, err := schema.Build(schema.AppSpec{Label: "catalog", Models: []any{Event{}}})
	if err != nil {
		t.Fatal(err)
	}
	m := model(t, r, Event{})
	for _, tc := range []struct {
		name                      string
		null, autoNow, autoNowAdd bool
		def                       any
	}{
		{name: "on"},
		{name: "ends", null: true},
		{name: "opens", def: painless.Date{Year: 2026, Month: time.January, Day: 1}},
		{name: "added", autoNowAdd: true},
		{name: "seen", autoNow: true},
	} {
		f := m.Field(tc.name)
		if f.Type != schema.TypeDate || f.ColumnType() != "date" || f.Null != tc.null || f.Default != tc.def ||
			f.AutoNow != tc.autoNow || f.AutoNowAdd != tc.autoNowAdd {
			t.Errorf("%s: type %s, column %s, null %v, default %#v, auto_now %v, auto_now_add %v; want %+v",
				tc.name, f.Type, f.ColumnType(), f.Null, f.Default, f.AutoNow, f.AutoNowAdd, tc)
		}
	}
}

type BadDate struct {
	painless.Model
	Soon painless.Date `painless:"default=soon"`
	Feb  painless.Date `painless:"default=2026-02-30"`
}

func TestDateDefaultMustBeADate(t *testing.T) {
	expectExactly(t, problems(t, app("catalog", BadDate{})),
		"catalog.BadDate.soon: default=soon is not a valid date such as 2026-01-02",
		"catalog.BadDate.feb: default=2026-02-30 is not a valid date such as 2026-01-02")
}
