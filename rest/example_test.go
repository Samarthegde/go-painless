package rest_test

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/rest"
)

// An extra action returns a Response, as a DRF view returns Response(data,
// status=202).
func ExampleResponse() {
	resp := rest.Response{Status: http.StatusAccepted, Data: map[string]string{"status": "queued"}}
	fmt.Println(resp.Status, resp.Data)
	// Output: 202 map[status:queued]
}

// libraryURLs is an app's urls.go: it registers the app's viewsets.
func libraryURLs(router *rest.Router) {
	router.Register("books", &BookViewSet{})
}

// catalogURLs is a second app's: a read-only listing of the same books.
func catalogURLs(router *rest.Router) {
	router.Register("catalog", rest.Resource[Book](rest.Allow("GET")))
}

// A project's urls.go includes each app's URLs under a prefix, and the API
// root at /api/ lists both.
func ExampleURLPatterns() {
	urls := rest.URLPatterns(
		rest.Include("api/", libraryURLs),
		rest.Include("api/", catalogURLs),
	)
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
