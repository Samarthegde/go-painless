package rest

import (
	"fmt"
	"strings"
	"testing"
)

// Viewsets and serializers with mistakes in their hooks.

type misspelledViewSet struct{ ModelViewSet[Product] }

func (*misspelledViewSet) PerfromCreate(r *Request, p *Product) {}

func (*misspelledViewSet) Getqueryset(r *Request) QuerySet[Product] { return nil }

// PriceWithTax and Publish are the viewset's own methods, not hooks.
func (*misspelledViewSet) PriceWithTax(p *Product) float64 { return p.Price * 1.2 }

func (*misspelledViewSet) Publish(r *Request) Response { return Response{} }

type wrongSignatureViewSet struct{ ModelViewSet[Product] }

func (*wrongSignatureViewSet) PerformCreate(r *Request) error { return nil }

func (wrongSignatureViewSet) GetObject(r *Request) (*Product, error) { return nil, nil }

type typoSerializerViewSet struct {
	ModelViewSet[Product]
	SerializerClass typoSerializer
}

type typoSerializer struct{ ModelSerializer[Product] }

func (typoSerializer) ValidateTitel(r *Request, title string) string { return title }

func (typoSerializer) ValidateStock(r *Request, stock int64) int64 { return stock }

func (typoSerializer) ValidateID(r *Request, id int64) int64 { return id }

func (typoSerializer) ValidateColour(r *Request, colour string) string { return colour }

func (typoSerializer) Valdiate(r *Request, p *Product) {}

// FormatPrice is the serializer's own method.
func (typoSerializer) FormatPrice(p *Product) string { return "" }

type mistypedHookViewSet struct {
	ModelViewSet[Product]
	SerializerClass hookSerializer
}

func handlerError(t *testing.T, register func(r *Router)) string {
	t.Helper()
	r := NewRouter(Settings{DB: offlineDB(t), Prefix: "/api"})
	register(r)
	_, err := r.Handler()
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestHookProblems(t *testing.T) {
	got := handlerError(t, func(r *Router) {
		r.Register("misspelled", &misspelledViewSet{})
		r.Register("signature", &wrongSignatureViewSet{})
		r.Register("typos", &typoSerializerViewSet{})
		r.Register("mistyped", &mistypedHookViewSet{})
	})
	want := `painless: the API is misconfigured:
  misspelledViewSet.Getqueryset: looks like a misspelling of GetQueryset
  misspelledViewSet.PerfromCreate: looks like a misspelling of PerformCreate
  wrongSignatureViewSet.GetObject: has signature func(*rest.Request) (*rest.Product, error); want func(*rest.Request) *rest.Product
  wrongSignatureViewSet.PerformCreate: has signature func(*rest.Request) error; want func(*rest.Request, *rest.Product)
  typoSerializer.Valdiate: looks like a misspelling of Validate
  typoSerializer.ValidateColour: Product has no field Colour
  typoSerializer.ValidateID: Product.ID is not a field this serializer writes, so ValidateID is never called
  typoSerializer.ValidateStock: has signature func(*rest.Request, int64) int64; want func(*rest.Request, int) int
  typoSerializer.ValidateTitel: Product has no field Titel; did you mean ValidateTitle?
  hookSerializer.ValidatePublishedAt: has signature func(*rest.Request, *rest.Product) *rest.Product; want func(*rest.Request, *time.Time) *time.Time`
	if got != want {
		t.Errorf("error\n%s\nwant\n%s", got, want)
	}
}

func TestProblemsAcrossViewSetsAreAllReported(t *testing.T) {
	got := handlerError(t, func(r *Router) {
		r.Register("misspelled", &misspelledViewSet{})
		r.Register("signature", &wrongSignatureViewSet{})
	})
	if n := strings.Count(got, "\n  "); n != 4 {
		t.Errorf("%d problems reported; want 4, two from each viewset:\n%s", n, got)
	}
}

func TestValidHooksPassTheChecks(t *testing.T) {
	got := handlerError(t, func(r *Router) {
		r.Register("products", &hookViewSet{})
		r.Register("in-stock", &inStockViewSet{})
		r.Register("list", &listSerializerViewSet{})
		r.Register("slug", &slugOnCreate{})
		r.Register("not-yours", &notYours{})
		r.Register("checked", &checkedObject{})
		r.Register("tags", &tagViewSet{})
	})
	if got != "" {
		t.Errorf("Handler: %s; want no error", got)
	}
}

func TestEditDistance(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"performcreate", "perfromcreate", 1}, {"getobject", "getobjects", 1}, {"meta", "mtea", 1}, {"meta", "mate", 2},
		{"validate", "valdiate", 1}, {"abc", "abc", 0}, {"", "abc", 3}, {"kitten", "sitting", 3},
	}
	for _, tt := range tests {
		if got := editDistance(tt.a, tt.b); got != tt.want {
			t.Errorf("editDistance(%q, %q) = %d; want %d", tt.a, tt.b, got, tt.want)
		}
	}
	for _, name := range []string{"PriceWithTax", "Publish", "Featured", "Mets", "GetQuerysetForUser"} {
		if near := nearest(name, []string{"Meta", "GetQueryset", "GetObject", "PerformCreate", "Validate"}); near != "" {
			t.Errorf("nearest(%q) = %q; want none", name, near)
		}
	}
}

// returnsWrongSerializer gives a serializer of another model, a serializer
// that isn't a pointer, and a value that isn't a serializer.
type returnsWrongSerializer struct{ ModelViewSet[Product] }

func (v *returnsWrongSerializer) GetSerializer(r *Request) any {
	switch r.Action {
	case "list":
		return &ModelSerializer[Tag]{}
	case "retrieve":
		return validatingSerializer{}
	}
	return "not a serializer"
}

func TestGetSerializerMistakesAreServerErrors(t *testing.T) {
	db := testDB(t)
	log, logged := testLogger()
	r := NewRouter(Settings{DB: db, Prefix: "/api", Logger: log})
	r.Register("products", &returnsWrongSerializer{})
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	expect(t, do(h, "GET", "/api/products/", ""), 500, `{"detail": "A server error occurred."}`)
	expect(t, do(h, "POST", "/api/products/", `{"title": "x"}`), 500, `{"detail": "A server error occurred."}`)
	p := newProduct(t, db, "Lamp", save(t, db, &Category{Name: "Lamps"}).ID)
	expect(t, do(h, "GET", fmt.Sprintf("/api/products/%d/", p.ID), ""), 500, `{"detail": "A server error occurred."}`)
	for _, want := range []string{"which serializes shop.Tag, not shop.Product", "returned string, which is not a serializer",
		"pass a pointer to the serializer, such as &validatingSerializer{}"} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("log %q; want %q", logged, want)
		}
	}
}

// manyProblemsViewSet has a mistake of each kind, in one viewset.
type manyProblemsViewSet struct {
	ModelViewSet[Product] `lookup_field:"sulg"`
	SerializerClass       fielsSerializer

	_ Action `action:"Nope"`
}

func (*manyProblemsViewSet) PerfromCreate(*Request, *Product) {}

func TestEveryProblemOfOneViewSetIsReported(t *testing.T) {
	got := handlerError(t, func(r *Router) { r.Register("products", &manyProblemsViewSet{}) })
	want := `painless: the API is misconfigured:
  manyProblemsViewSet.PerfromCreate: looks like a misspelling of PerformCreate
  fielsSerializer: unknown tag key "fiels"; did you mean fields?
  fielsSerializer: unknown tag key "colour"; the keys are fields, exclude, read_only_fields, write_only_fields
  fielsSerializer: tag key exclude is given twice
  manyProblemsViewSet: lookup_field "sulg" is not a field of shop.Product
  manyProblemsViewSet: action Nope: manyProblemsViewSet has no method Nope`
	if got != want {
		t.Errorf("error\n%s\nwant\n%s", got, want)
	}
}
