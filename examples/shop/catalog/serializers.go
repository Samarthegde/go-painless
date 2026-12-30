package catalog

import (
	"strings"

	"github.com/Samarthegde/go-painless/rest"
)

// ProductSerializer is the catalog's serializers.py entry for Product: every
// model field, plus the category's name, as DRF's
// category_name = CharField(source="category.name", read_only=True).
type ProductSerializer struct {
	rest.ModelSerializer[Product] `fields:"__all__"`
	CategoryName                  rest.CharField `source:"category.name" read_only:"true"`
}

// ValidateTitle refuses a title written in capitals, like DRF's
// validate_title.
func (*ProductSerializer) ValidateTitle(r *rest.Request, title string) string {
	if title == strings.ToUpper(title) && title != strings.ToLower(title) {
		rest.Raise(rest.ValidationError("Please don't shout."))
	}
	return title
}
