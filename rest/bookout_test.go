package rest_test

// This test is not in example_serializer_test.go because pkg.go.dev shows an
// example's whole file, with its types, only when the file has no tests.

import (
	"context"
	"fmt"
	"strings"
	"testing"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/rest"
)

// TestSerializerExample runs the Serializer example's BookViewSet and BookOut,
// which go test otherwise only compiles, over a real library_book table.
func TestSerializerExample(t *testing.T) {
	shop := painless.App(rest.TestApp, rest.TestModels()...)
	t.Cleanup(func() {
		if err := painless.Setup(shop); err != nil {
			t.Errorf("restoring the test models: %v", err)
		}
	})
	if err := painless.Setup(shop, painless.App("library", Book{})); err != nil {
		t.Fatal(err)
	}
	db := rest.MigratedDB(t, rest.AppMigrations(t, "library", Book{}))
	router := rest.NewRouter(db, "/api", rest.Settings{})
	router.Register("books", &BookViewSet{})
	h, err := router.Handler()
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	book := &Book{Title: "Emma", Price: 7.5}
	if err := painless.Save(ctx, db, book); err != nil {
		t.Fatal(err)
	}
	const books = "/api/books/"
	detail := fmt.Sprintf("%s%d/", books, book.ID)
	emma := fmt.Sprintf(`{"id": %d, "name": "Emma", "display_price": "$7.50"}`, book.ID)

	const (
		required = `{"name": ["This field is required."]}`
		null     = `{"name": ["This field may not be null."]}`
		blank    = `{"name": ["This field may not be blank."]}`
		tooLong  = `{"name": ["Ensure this field has no more than 200 characters."]}`
		nul      = `{"name": ["Null characters are not allowed."]}`
	)
	// None of these changes a row, which the checks after them rely on.
	for _, tt := range []struct {
		name, method, target, body string
		status                     int
		want                       string
	}{
		{"POST without name", "POST", books, `{}`, 400, required},
		{"POST null", "POST", books, `{"name": null}`, 400, null},
		{"POST empty", "POST", books, `{"name": ""}`, 400, blank},
		{"POST spaces", "POST", books, `{"name": "   "}`, 400, blank},
		{"POST 201 characters", "POST", books, `{"name": "` + strings.Repeat("é", 201) + `"}`, 400, tooLong},
		{"POST null character", "POST", books, `{"name": "a\u0000b"}`, 400, nul},
		{"PUT without name", "PUT", detail, `{}`, 400, required},
		{"PUT null", "PUT", detail, `{"name": null}`, 400, null},
		{"PATCH null", "PATCH", detail, `{"name": null}`, 400, null},
		{"PATCH spaces", "PATCH", detail, `{"name": " \t"}`, 400, blank},
		{"PATCH without name", "PATCH", detail, `{}`, 200, emma},
		{"restock", "POST", detail + "restock/", "", 202, fmt.Sprintf(`{"id": %d, "status": "restock queued"}`, book.ID)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rest.Expect(t, rest.Do(h, tt.method, tt.target, tt.body), tt.status, tt.want)
		})
	}
	stored, err := painless.Objects[Book](db).All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 1 || stored[0].Title != "Emma" || stored[0].Price != 7.5 {
		t.Errorf("stored books %+v; want only Emma at 7.5, unchanged", stored)
	}

	// Valid names are stored, trimmed; max_length counts characters, not bytes.
	longest := strings.Repeat("é", 200)
	for _, tt := range []struct{ name, sent, title string }{
		{"POST trims", "  Dune  ", "Dune"},
		{"POST 200 characters", longest, longest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := rest.Do(h, "POST", books, `{"name": "`+tt.sent+`"}`)
			b, err := painless.Objects[Book](db).Get(ctx, "title", tt.title)
			if err != nil {
				t.Fatalf("no book stored as %q: %v (response %d %s)", tt.title, err, rec.Code, rec.Body)
			}
			rest.Expect(t, rec, 201, fmt.Sprintf(`{"id": %d, "name": %q, "display_price": "$0.00"}`, b.ID, tt.title))
		})
	}
}
