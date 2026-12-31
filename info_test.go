package painless

import (
	"slices"
	"strings"
	"testing"

	"github.com/Samarthegde/go-painless/schema"
)

func TestInfo(t *testing.T) {
	t.Cleanup(func() { registry.Store(nil) })
	if err := Setup(catalogApp()); err != nil {
		t.Fatal(err)
	}
	info, err := Info[Product]()
	if err != nil {
		t.Fatal(err)
	}
	if info.Label() != "catalog.Product" || info.Table != "catalog_product" {
		t.Errorf("label %q, table %q; want catalog.Product, catalog_product", info.Label(), info.Table)
	}
	var names []string
	for _, f := range info.Fields {
		names = append(names, f.Name)
	}
	want := []string{"id", "title", "body", "price", "stock", "in_stock", "label", "note",
		"created_at", "updated_at", "category", "tags"}
	if !slices.Equal(names, want) {
		t.Errorf("fields %v; want %v", names, want)
	}
	title := info.Field("title")
	if title.MaxLength != 200 || !title.Unique || title.Blank || title.Type != schema.TypeVarchar {
		t.Errorf("title: max_length %d, unique %v, blank %v, type %s; want 200, true, false, varchar",
			title.MaxLength, title.Unique, title.Blank, title.Type)
	}
	if note := info.Field("note"); !note.Null {
		t.Error("note: Null is false; want true for a *string field")
	}
	if c := info.Field("category"); c.Related == nil || c.Related.Name != "Category" {
		t.Errorf("category: Related %v; want the Category model", c.Related)
	}
	if !slices.Equal(info.UniqueTogether[0], []string{"category", "label"}) {
		t.Errorf("UniqueTogether %v; want [[category label]]", info.UniqueTogether)
	}
}

func TestInfoErrors(t *testing.T) {
	t.Cleanup(func() { registry.Store(nil) })
	registry.Store(nil)
	if _, err := Info[Product](); err == nil || !strings.Contains(err.Error(), "call painless.Setup") {
		t.Errorf("before Setup: error %v; want one saying to call painless.Setup", err)
	}
	if err := Setup(App("catalog", Tag{})); err != nil {
		t.Fatal(err)
	}
	if _, err := Info[Product](); err == nil || !strings.Contains(err.Error(), "is not a registered model") {
		t.Errorf("unregistered model: error %v; want one saying it is not registered", err)
	}
}
