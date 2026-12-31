package catalog

import "github.com/Samarthegde/go-painless/rest"

// URLs registers the catalog's viewsets, like the app's urls.py with a
// DefaultRouter. The project's urls.go includes it under api/.
func URLs(router *rest.Router) {
	router.Register("categories", rest.Resource[Category]())
	router.Register("tags", rest.Resource[Tag](rest.Allow("GET")))
	router.Register("products", &ProductViewSet{})
}
