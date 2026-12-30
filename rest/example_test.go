package rest_test

import (
	"context"
	"log"
	"net/http"
	"os"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/rest"
)

// A project's urls.go includes each app's URLs under a prefix; an app's URLs
// function registers its viewsets. The API root at /api/ lists both apps'.
func ExampleURLPatterns() {
	urls := rest.URLPatterns(
		rest.Include("api/", func(router *rest.Router) {
			router.Register("books", &BookViewSet{})
		}),
		rest.Include("api/", func(router *rest.Router) {
			router.Register("catalog", rest.Resource[Book](rest.Allow("GET")))
		}),
	)
	if err := painless.Setup(painless.App("library", Book{})); err != nil {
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
