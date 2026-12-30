package rest

import (
	"strings"
	"testing"

	painless "github.com/Samarthegde/go-painless"
)

// Viewsets and serializers with mistakes in their hooks.

type misspelledViewSet struct{ ModelViewSet[Product] }

func (*misspelledViewSet) PerfromCreate(c *Context, p *Product) error { return nil }

func (*misspelledViewSet) Getqueryset(c *Context) *painless.QuerySet[Product] { return nil }

// PriceWithTax and Publish are the viewset's own methods, not hooks.
func (*misspelledViewSet) PriceWithTax(p *Product) float64 { return p.Price * 1.2 }

func (*misspelledViewSet) Publish(c *Context) (any, error) { return nil, nil }

type wrongSignatureViewSet struct{ ModelViewSet[Product] }

func (*wrongSignatureViewSet) PerformCreate(c *Context) error { return nil }

func (wrongSignatureViewSet) GetObject(c *Context) (Product, error) { return Product{}, nil }

type typoSerializerViewSet struct{ ModelViewSet[Product] }

func (*typoSerializerViewSet) Meta() Meta { return Meta{Serializer: &typoSerializer{}} }

type typoSerializer struct{ ModelSerializer[Product] }

func (typoSerializer) ValidateTitel(c *Context, title string) (string, error) { return title, nil }

func (typoSerializer) ValidateStock(c *Context, stock int64) (int64, error) { return stock, nil }

func (typoSerializer) ValidateID(c *Context, id int64) (int64, error) { return id, nil }

func (typoSerializer) ValidateColour(c *Context, colour string) (string, error) { return colour, nil }

func (typoSerializer) Valdiate(c *Context, p *Product) error { return nil }

// FormatPrice is the serializer's own method.
func (typoSerializer) FormatPrice(p *Product) string { return "" }

type valueSerializerViewSet struct{ ModelViewSet[Product] }

func (*valueSerializerViewSet) Meta() Meta { return Meta{Serializer: hookSerializer{}} }

type mistypedHookViewSet struct{ ModelViewSet[Product] }

func (*mistypedHookViewSet) Meta() Meta { return Meta{Serializer: &hookSerializer{}} }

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
		r.Register("value", &valueSerializerViewSet{})
		r.Register("mistyped", &mistypedHookViewSet{})
	})
	want := `painless: the API is misconfigured:
  misspelledViewSet.Getqueryset: looks like a misspelling of GetQueryset
  misspelledViewSet.PerfromCreate: looks like a misspelling of PerformCreate
  wrongSignatureViewSet.GetObject: has signature func(*rest.Context) (rest.Product, error); want func(*rest.Context) (*rest.Product, error)
  wrongSignatureViewSet.PerformCreate: has signature func(*rest.Context) error; want func(*rest.Context, *rest.Product) error
  typoSerializer.Valdiate: looks like a misspelling of Validate
  typoSerializer.ValidateColour: Product has no field Colour
  typoSerializer.ValidateID: Product.ID is not a field this serializer writes, so ValidateID is never called
  typoSerializer.ValidateStock: has signature func(*rest.Context, int64) (int64, error); want func(*rest.Context, int) (int, error)
  typoSerializer.ValidateTitel: Product has no field Titel; did you mean ValidateTitle?
  hookSerializer: pass a pointer to the serializer, such as &hookSerializer{}
  hookSerializer.ValidatePublishedAt: has signature func(*rest.Context, *rest.Product) (*rest.Product, error); want func(*rest.Context, *time.Time) (*time.Time, error)`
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

// returnsWrongSerializer gives a serializer of another model for one action.
type returnsWrongSerializer struct{ ModelViewSet[Product] }

func (v *returnsWrongSerializer) GetSerializer(c *Context) any {
	if c.Action == "list" {
		return &ModelSerializer[Tag]{}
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
	for _, want := range []string{"which serializes shop.Tag, not shop.Product", "returned string, which is not a serializer"} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("log %q; want %q", logged, want)
		}
	}
}
