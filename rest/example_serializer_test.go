package rest_test

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"unicode/utf8"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/rest"
)

// Book is a model whose API uses names of its own.
type Book struct {
	painless.Model
	Title string  `painless:"max_length=200"`
	Price float64 `painless:"default=0"`
}

// BookOut is a hand-written serializer: its JSON has name and
// display_price rather than Book's fields.
type BookOut struct{}

type bookJSON struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	DisplayPrice string `json:"display_price"`
}

// ToRepresentation is DRF's to_representation.
func (BookOut) ToRepresentation(r *rest.Request, b *Book) any {
	return bookJSON{ID: b.ID, Name: b.Title, DisplayPrice: fmt.Sprintf("$%.2f", b.Price)}
}

// maxTitle is Book.Title's max_length.
const maxTitle = 200

// ToInternal is DRF's to_internal_value: it reads the body with Decode and
// raises DRF's errors. A partial update (PATCH) may leave name out, so the
// field is a pointer and is required only otherwise. Decode leaves the pointer
// nil for a null name too, so r.Data tells null from missing. It trims the
// name and refuses one that is blank, longer than maxTitle or holding a NUL,
// which Book's tags and Postgres would refuse.
func (BookOut) ToInternal(r *rest.Request, b *Book) {
	var in struct {
		Name *string `json:"name"`
	}
	r.Decode(&in)
	if in.Name == nil {
		data, _ := r.Data.(map[string]any)
		if _, sent := data["name"]; sent {
			rest.Raise(rest.FieldError("name", "This field may not be null."))
		}
		if r.Action != "partial_update" {
			rest.Raise(rest.FieldError("name", "This field is required."))
		}
		return // a PATCH without name keeps the title
	}
	name := strings.TrimSpace(*in.Name)
	if name == "" {
		rest.Raise(rest.FieldError("name", "This field may not be blank."))
	}
	if utf8.RuneCountInString(name) > maxTitle {
		rest.Raise(rest.FieldError("name", fmt.Sprintf("Ensure this field has no more than %d characters.", maxTitle)))
	}
	if strings.ContainsRune(name, 0) {
		rest.Raise(rest.FieldError("name", "Null characters are not allowed."))
	}
	b.Title = name
}

// BookViewSet serves books with BookOut, and a Restock action at
// POST /api/books/{id}/restock/, like an @action(detail=True,
// methods=["post"]).
type BookViewSet struct {
	rest.ModelViewSet[Book]
	SerializerClass BookOut

	_ rest.Action `action:"Restock" detail:"true" methods:"post"`
}

// Restock answers 202 with a Response, as a DRF action returns
// Response(data, status=202).
func (v *BookViewSet) Restock(r *rest.Request) rest.Response {
	b := v.GetObject(r)
	return rest.Response{Status: http.StatusAccepted, Data: map[string]any{"id": b.ID, "status": "restock queued"}}
}

// A viewset names a hand-written serializer in its SerializerClass field.
func ExampleSerializer() {
	if err := painless.Setup(painless.App("library", Book{})); err != nil {
		log.Fatal(err)
	}
	db, err := painless.Connect(context.Background(), os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	router := rest.NewRouter(db, "/api", rest.Settings{})
	router.Register("books", &BookViewSet{})
	handler, err := router.Handler()
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(http.ListenAndServe(":8000", handler))
}
