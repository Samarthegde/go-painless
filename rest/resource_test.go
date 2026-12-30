package rest

import (
	"fmt"
	"strings"
	"testing"
)

func TestResourceWithAllow(t *testing.T) {
	fx := newFixture(t)
	r := NewRouter(Settings{DB: fx.db, Prefix: "/api"})
	r.Register("tags", Resource[Tag](Allow("GET")))
	r.Register("categories", Resource[Category](Allow("get", "POST", "PATCH")))
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	fx.h = h
	expect(t, fx.do("GET", "/api/tags/", ""), 200, fx.fill(`[{"id": $red, "name": "red"}, {"id": $blue, "name": "blue"}]`))
	expect(t, fx.do("GET", "/api/tags/$blue/", ""), 200, fx.fill(`{"id": $blue, "name": "blue"}`))
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		path := "/api/tags/$red/"
		if method == "POST" {
			path = "/api/tags/"
		}
		rec := fx.do(method, path, `{"name": "green"}`)
		expect(t, rec, 405, fmt.Sprintf(`{"detail": "Method \"%s\" not allowed."}`, method))
		if rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s: Allow %q; want GET, HEAD", method, rec.Header().Get("Allow"))
		}
	}

	if rec := fx.do("POST", "/api/categories/", `{"name": "Desks"}`); rec.Code != 201 {
		t.Errorf("POST category: %d %s; want 201", rec.Code, rec.Body)
	}
	if rec := fx.do("PATCH", "/api/categories/$chairs/", `{"name": "Seats"}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Seats") {
		t.Errorf("PATCH category: %d %s; want 200", rec.Code, rec.Body)
	}
	rec := fx.do("DELETE", "/api/categories/$chairs/", "")
	expect(t, rec, 405, `{"detail": "Method \"DELETE\" not allowed."}`)
	if rec.Header().Get("Allow") != "GET, HEAD, PATCH" {
		t.Errorf("Allow %q; want GET, HEAD, PATCH", rec.Header().Get("Allow"))
	}
	if rec := fx.do("PUT", "/api/categories/$chairs/", `{"name": "Seats"}`); rec.Code != 405 {
		t.Errorf("PUT without Allow(PUT): %d; want 405", rec.Code)
	}
}

// limitedViewSet serves only get, post and delete, its extra actions
// included.
type limitedViewSet struct {
	ModelViewSet[Product] `http_method_names:"get,post,delete"`

	_ Action `action:"Touch" detail:"true" methods:"get,patch"`
}

func (*limitedViewSet) Touch(r *Request) Response { return Response{Data: r.Method} }

func TestAllowOverridesHTTPMethodNames(t *testing.T) {
	fx := newFixture(t)
	r := NewRouter(Settings{DB: fx.db, Prefix: "/api"})
	r.Register("products", &limitedViewSet{}, Allow("GET"))
	r.Register("limited", &limitedViewSet{})
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	fx.h = h
	first := newProduct(t, fx.db, "Desk Lamp", fx.lamps).ID
	second := newProduct(t, fx.db, "Floor Lamp", fx.lamps).ID
	create := `{"title": "Stool", "stock": 1, "in_stock": true, "category": $lamps}`

	// Allow("GET") wins over the tag's get, post and delete.
	if rec := fx.do("GET", "/api/products/", ""); rec.Code != 200 {
		t.Errorf("GET products: %d %s; want 200", rec.Code, rec.Body)
	}
	expect(t, fx.do("POST", "/api/products/", create), 405, `{"detail": "Method \"POST\" not allowed."}`)
	expect(t, fx.do("DELETE", fmt.Sprintf("/api/products/%d/", first), ""), 405, `{"detail": "Method \"DELETE\" not allowed."}`)
	expect(t, fx.do("GET", fmt.Sprintf("/api/products/%d/touch/", first), ""), 200, `"GET"`)

	// Without it, the tag's methods apply, to extra actions too.
	if rec := fx.do("POST", "/api/limited/", create); rec.Code != 201 {
		t.Errorf("POST limited: %d %s; want 201", rec.Code, rec.Body)
	}
	if rec := fx.do("DELETE", fmt.Sprintf("/api/limited/%d/", second), ""); rec.Code != 204 {
		t.Errorf("DELETE limited: %d %s; want 204", rec.Code, rec.Body)
	}
	rec := fx.do("PATCH", fmt.Sprintf("/api/limited/%d/", first), `{"stock": 2}`)
	expect(t, rec, 405, `{"detail": "Method \"PATCH\" not allowed."}`)
	if rec.Header().Get("Allow") != "GET, HEAD, DELETE" {
		t.Errorf("Allow %q; want GET, HEAD, DELETE", rec.Header().Get("Allow"))
	}
	expect(t, fx.do("PATCH", fmt.Sprintf("/api/limited/%d/touch/", first), ""), 405, `{"detail": "Method \"PATCH\" not allowed."}`)
}

type unknownListFields struct {
	ModelViewSet[Product] `filterset_fields:"colour,tags" search_fields:"title,title,price,colour" ordering_fields:"-price,tags" ordering:"-tags,secret" http_method_names:"get,fetch"`
}

func TestOptionProblems(t *testing.T) {
	got := handlerError(t, func(r *Router) {
		r.Register("tags", Resource[Tag](Allow("GET", "FETCH")))
		r.Register("products", &unknownListFields{}, Allow("get", "options"))
	})
	choices := "Choices are: body, category, created_at, display_title, id, in_stock, price, published_at, slug, stock, tags, title, updated_at"
	want := `painless: the API is misconfigured:
  Register("tags"): Allow has "FETCH", which is not one of GET, POST, PUT, PATCH, DELETE
  unknownListFields: http_method_names has "fetch", which is not one of get, post, put, patch, delete
  unknownListFields: filterset_fields has "colour", which is not a field of shop.Product. ` + choices + `
  unknownListFields: search_fields lists "title" twice
  unknownListFields: search_fields has "colour", which is not a field of shop.Product. ` + choices + `
  unknownListFields: ordering_fields has "-price", which is not a field of shop.Product. ` + choices + `
  unknownListFields: ordering has "secret", which is not a field of shop.Product. ` + choices + `
  unknownListFields: search_fields has "price", a double field; search only string fields
  unknownListFields: filterset_fields has "tags", a many-to-many field, which can't be filtered on
  unknownListFields: ordering_fields has "tags", a many-to-many field, which can't be ordered by
  unknownListFields: ordering has "tags", a many-to-many field, which can't be ordered by
  Register("products"): Allow has "options", which is not one of GET, POST, PUT, PATCH, DELETE`
	if got != want {
		t.Errorf("error\n%s\nwant\n%s", got, want)
	}
}
