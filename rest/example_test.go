package rest_test

import (
	"context"
	"log"
	"net/http"
	"os"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/rest"
)

// Author is the library app's model.
type Author struct {
	painless.Model
	Name string `painless:"max_length=100"`
}

// AuthorViewSet serves authors, sorted and searched by name.
type AuthorViewSet struct {
	rest.ModelViewSet[Author] `search_fields:"name" ordering:"name"`
}

// Customer is the sales app's model.
type Customer struct {
	painless.Model
	Email string `painless:"max_length=254,unique"`
}

// A project's urls.go includes each app's URLs under a prefix, and each app
// registers its own viewsets. Both apps here share one API root at /api/.
func ExampleURLPatterns() {
	urls := rest.URLPatterns(
		rest.Include("api/", func(router *rest.Router) {
			router.Register("authors", &AuthorViewSet{})
		}),
		rest.Include("api/", func(router *rest.Router) {
			router.Register("customers", rest.Resource[Customer](rest.Allow("GET")))
		}),
	)
	if err := painless.Setup(painless.App("library", Author{}), painless.App("sales", Customer{})); err != nil {
		log.Fatal(err)
	}
	db, err := painless.Connect(context.Background(), os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	handler, err := urls.Handler(db, rest.Settings{DefaultPaginationClass: rest.PageNumberPagination{PageSize: 20}})
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(http.ListenAndServe(":8000", handler))
}
