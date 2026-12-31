package catalog

import "github.com/Samarthegde/go-painless/rest"

// ProductViewSet is the catalog's views.py entry for products: DRF's
// ModelViewSet, filtered by category and stock, searched by title and
// body, and ordered by price, title or age, with the project's default
// filter backends and pagination.
type ProductViewSet struct {
	rest.ModelViewSet[Product] `filterset_fields:"category,in_stock" search_fields:"title,body" ordering_fields:"price,title,created_at"`
	SerializerClass            ProductSerializer

	_ rest.Action `action:"SoldOut" detail:"true" methods:"post"`
}

// SoldOut marks a product out of stock: POST /api/products/{id}/sold_out/,
// like an @action(detail=True, methods=["post"]).
func (v *ProductViewSet) SoldOut(r *rest.Request) rest.Response {
	p := v.GetObject(r)
	p.InStock = false
	rest.Save(r, p)
	return rest.Response{Data: map[string]bool{"in_stock": false}}
}
