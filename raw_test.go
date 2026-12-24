package painless

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRaw(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()

	rows, err := Raw[Product](ctx, db, "SELECT title, id, price FROM catalog_product WHERE price > $1 ORDER BY price", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].Title != "Desk Lamp" || rows[0].Price != 25 || rows[2].Title != "Office Chair" {
		t.Fatalf("Raw rows = %+v", rows)
	}
	for _, p := range rows {
		if p.ID == 0 || p.Body != "" || p.Note != nil || !p.CreatedAt.IsZero() || p.Category.ID != 0 {
			t.Errorf("%s: unselected columns should stay zero, got %+v", p.Title, p)
		}
	}

	all, err := Raw[Product](ctx, db, "SELECT * FROM catalog_product WHERE title = $1", "Desk Lamp")
	if err != nil || len(all) != 1 {
		t.Fatalf("SELECT *: %+v, %v", all, err)
	}
	if p := all[0]; p.Category.ID != d.lamps || p.Note == nil || *p.Note != "50% off" || !p.CreatedAt.Equal(day(1)) ||
		p.CreatedAt.Location() != time.UTC {
		t.Errorf("SELECT * row = %+v", p)
	}

	none, err := Raw[Product](ctx, db, "SELECT id FROM catalog_product WHERE price > $1", 1000)
	if err != nil || none == nil || len(none) != 0 {
		t.Errorf("empty result = %#v, %v; want an empty, non-nil slice", none, err)
	}
}

func TestRawErrors(t *testing.T) {
	db := testDB(t)
	seed(t, db)
	ctx := context.Background()
	tests := []struct {
		sql  string
		want string
	}{
		{"SELECT title, 1 AS extra FROM catalog_product", `painless: Raw: column "extra" is not a field of catalog.Product`},
		{"SELECT title, title FROM catalog_product", `column "title" appears more than once`},
		{"SELECT nope FROM catalog_product", `column "nope" does not exist`},
	}
	for _, tt := range tests {
		if _, err := Raw[Product](ctx, db, tt.sql); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: error = %v, want %q", tt.sql, err, tt.want)
		}
	}
	// The pool is still usable after the errors closed their rows.
	if n, err := Objects[Product](db).Count(ctx); err != nil || n != 5 {
		t.Errorf("Count = %d, %v", n, err)
	}
}
