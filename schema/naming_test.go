package schema

import (
	"strings"
	"testing"
)

func TestSnakeCase(t *testing.T) {
	tests := map[string]string{
		"Title":      "title",
		"InStock":    "in_stock",
		"CreatedAt":  "created_at",
		"ID":         "id",
		"CategoryID": "category_id",
		"TagIDs":     "tag_ids",
		"HTTPServer": "http_server",
		"URLPath":    "url_path",
		"Address2":   "address2",
		"V2Name":     "v2_name",
		"Order":      "order",
		"already_ok": "already_ok",
	}
	for in, want := range tests {
		if got := SnakeCase(in); got != want {
			t.Errorf("SnakeCase(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTableName(t *testing.T) {
	tests := []struct{ app, model, want string }{
		{"catalog", "Product", "catalog_product"},
		{"catalog", "OrderItem", "catalog_orderitem"},
		{"shop", "HTTPLog", "shop_httplog"},
	}
	for _, tt := range tests {
		if got := TableName(tt.app, tt.model); got != tt.want {
			t.Errorf("TableName(%q, %q) = %q, want %q", tt.app, tt.model, got, tt.want)
		}
	}
	if got, want := JoinTableName("catalog_product", "tags"), "catalog_product_tags"; got != want {
		t.Errorf("JoinTableName() = %q, want %q", got, want)
	}
}

// The expected names below were computed with a separate transcription of
// Django's truncate_name, _create_index_name and Index.set_name_with_model.
func TestTruncateName(t *testing.T) {
	long := "warehouse_" + strings.Repeat("a", 60)
	if got, want := TruncateName(long), "warehouse_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaacec7"; got != want {
		t.Errorf("TruncateName(long) = %q, want %q", got, want)
	}
	if got := TruncateName("catalog_product"); got != "catalog_product" {
		t.Errorf("TruncateName(short) = %q, want it unchanged", got)
	}
	if got := TableName("warehouse", strings.Repeat("A", 60)); len(got) != MaxIdentifierLength {
		t.Errorf("TableName(long) has %d characters, want %d", len(got), MaxIdentifierLength)
	}
}

func TestConstraintName(t *testing.T) {
	tests := []struct {
		table   string
		columns []string
		suffix  string
		want    string
	}{
		{"catalog_product", []string{"in_stock"}, "", "catalog_product_in_stock_12f749c1"},
		{"catalog_product", []string{"title"}, "_uniq", "catalog_product_title_d4d0b119_uniq"},
		{"catalog_product", []string{"category_id", "title"}, "_uniq", "catalog_product_category_id_title_d79458df_uniq"},
		{"catalog_product", []string{"category_id"}, "_fk_catalog_category_id", "catalog_product_category_id_35bf920b_fk_catalog_category_id"},
	}
	for _, tt := range tests {
		if got := ConstraintName(tt.table, tt.columns, tt.suffix); got != tt.want {
			t.Errorf("ConstraintName(%q, %q, %q) = %q, want %q", tt.table, tt.columns, tt.suffix, got, tt.want)
		}
	}
}

func TestConstraintNameTooLongIsTruncatedWithAHashAndStaysUnique(t *testing.T) {
	table := "inventory_warehousestoragelocationassignment"
	a := ConstraintName(table, []string{"primary_storage_location_identifier", "secondary_storage_location_identifier"}, "_uniq")
	b := ConstraintName(table, []string{"primary_storage_location_identifier", "tertiary_storage_location_identifier"}, "_uniq")
	if want := "inventory_warehousestora_primary_storage_location_0d83a71b_uniq"; a != want {
		t.Errorf("ConstraintName(long) = %q, want %q", a, want)
	}
	if want := "inventory_warehousestora_primary_storage_location_7b322c43_uniq"; b != want {
		t.Errorf("ConstraintName(long, other columns) = %q, want %q", b, want)
	}
	if len(a) > MaxIdentifierLength || len(b) > MaxIdentifierLength {
		t.Errorf("names longer than %d: %q (%d), %q (%d)", MaxIdentifierLength, a, len(a), b, len(b))
	}
	if a == b {
		t.Errorf("different columns gave the same name %q", a)
	}
}

func TestIndexName(t *testing.T) {
	if got, want := IndexName("catalog_product", []string{"category_id", "-created_at"}), "catalog_pro_categor_17efd9_idx"; got != want {
		t.Errorf("IndexName(desc) = %q, want %q", got, want)
	}
	if got, want := IndexName("catalog_product", []string{"category_id", "created_at"}), "catalog_pro_categor_9950d8_idx"; got != want {
		t.Errorf("IndexName(asc) = %q, want %q", got, want)
	}
}
