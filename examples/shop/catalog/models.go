// Package catalog is the example shop's catalog app: categories, products
// and tags, written the way a Django developer writes models.py.
package catalog

import (
	"time"

	painless "github.com/Samarthegde/go-painless"
)

// Category is a product category. Categories nest through Parent; deleting
// a parent leaves its children without one.
type Category struct {
	painless.Model
	Name   string                        `painless:"max_length=100,unique"`
	Parent painless.ForeignKey[Category] `painless:"null,on_delete=set_null"`
}

// Tag labels products, such as "sale" or "new".
type Tag struct {
	painless.Model
	Name string `painless:"max_length=50,unique"`
}

// Product is something the shop sells. A category with products can't be
// deleted (on_delete=protect).
type Product struct {
	painless.Model
	Title     string                        `painless:"max_length=200,unique,verbose_name=title"`
	Body      string                        `painless:"text,blank"`
	Price     float64                       `painless:"default=0"`
	InStock   bool                          `painless:"default=true,db_index"`
	Note      *string                       `painless:"max_length=500"`
	CreatedAt time.Time                     `painless:"auto_now_add"`
	UpdatedAt time.Time                     `painless:"auto_now"`
	Category  painless.ForeignKey[Category] `painless:"on_delete=protect"`
	Tags      painless.ManyToMany[Tag]      `painless:"blank"`
}

// Meta orders products newest first and indexes them by category.
func (Product) Meta() painless.Meta {
	return painless.Meta{
		Ordering:       []string{"-created_at"},
		Indexes:        []painless.Index{{Fields: []string{"category", "-created_at"}}},
		UniqueTogether: [][]string{{"category", "title"}},
	}
}

// Models lists the app's models, for painless.App("catalog", Models()...).
func Models() []any {
	return []any{Category{}, Tag{}, Product{}}
}
