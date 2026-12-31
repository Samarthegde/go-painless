package rest

import (
	"time"

	painless "github.com/Samarthegde/go-painless"
)

// Test models, in app shop. Product is the model most tests use; the others
// each cover cases Product can't.

type Category struct {
	painless.Model
	Name   string                        `painless:"max_length=100,unique"`
	Since  *painless.Date                // for declared fields that read a date through a foreign key
	Parent painless.ForeignKey[Category] `painless:"null,on_delete=set_null"`
}

type Tag struct {
	painless.Model
	Name string `painless:"max_length=50,unique"`
}

// Product has required fields of several types (title, stock, in_stock,
// category), optional ones (slug, body, price, published_at), fields that
// are never written (created_at, updated_at), a unique field with a
// verbose_name (display_title) and a blank many-to-many (tags).
type Product struct {
	painless.Model
	Title        string  `painless:"max_length=200,unique"`
	Slug         string  `painless:"max_length=50,blank,db_index"`
	Body         string  `painless:"text,blank"`
	Price        float64 `painless:"default=0"`
	Stock        int
	InStock      bool
	PublishedAt  *time.Time
	DisplayTitle *string                       `painless:"max_length=100,unique,verbose_name=product title"`
	CreatedAt    time.Time                     `painless:"auto_now_add"`
	UpdatedAt    time.Time                     `painless:"auto_now"`
	Category     painless.ForeignKey[Category] `painless:"on_delete=protect"`
	Tags         painless.ManyToMany[Tag]      `painless:"blank"`
}

func (Product) Meta() painless.Meta { return painless.Meta{Ordering: []string{"title"}} }

// Sample has a field of every type the ORM supports, and a pointer of each
// scalar type.
type Sample struct {
	painless.Model
	Label     string `painless:"max_length=50"`
	Notes     string `painless:"text"`
	Big       int64
	Int       int
	Medium    int32
	Small     int16
	Double    float64
	Real      float32
	Flag      bool
	At        time.Time
	Day       painless.Date
	LabelPtr  *string `painless:"max_length=50"`
	NotesPtr  *string `painless:"text"`
	BigPtr    *int64
	IntPtr    *int
	MediumPtr *int32
	SmallPtr  *int16
	DoublePtr *float64
	RealPtr   *float32
	FlagPtr   *bool
	AtPtr     *time.Time
	DayPtr    *painless.Date
	Category  painless.ForeignKey[Category] `painless:"on_delete=protect"`
	Parent    painless.ForeignKey[Category] `painless:"null,on_delete=set_null"`
	Tags      painless.ManyToMany[Tag]      `painless:"blank"`
}

// OrderItem has a two-word name, for the verbose name in unique messages.
type OrderItem struct {
	painless.Model
	Code     string `painless:"max_length=20,unique"`
	Quantity int    `painless:"default=1"`
}

// Listing has a unique_together set.
type Listing struct {
	painless.Model
	Title    string                        `painless:"max_length=100"`
	Category painless.ForeignKey[Category] `painless:"on_delete=protect"`
}

func (Listing) Meta() painless.Meta {
	return painless.Meta{UniqueTogether: [][]string{{"category", "title"}}}
}

// Bundle has a many-to-many without blank, which can't be empty.
type Bundle struct {
	painless.Model
	Name string `painless:"max_length=50"`
	Tags painless.ManyToMany[Tag]
}

// testModels lists the shop app's models.
func testModels() []any {
	return []any{Category{}, Tag{}, Product{}, Sample{}, OrderItem{}, Listing{}, Bundle{}}
}
