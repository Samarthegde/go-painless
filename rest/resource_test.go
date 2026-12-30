package rest

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// searchTitleViewSet's Meta searches title; Register's options override it.
type searchTitleViewSet struct{ ModelViewSet[Product] }

func (*searchTitleViewSet) Meta() Meta {
	return Meta{SearchFields: []string{"title"}, FilterFields: []string{"in_stock"}}
}

func TestResourceWithOptions(t *testing.T) {
	fx := newFixture(t)
	r := NewRouter(Settings{DB: fx.db, Prefix: "/api"})
	r.Register("tags", Resource[Tag](Allow("GET"), Search("name"), Sort("name")))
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

func TestOptionsOverrideMeta(t *testing.T) {
	r := NewRouter(Settings{DB: offlineDB(t), Prefix: "/api"})
	r.Register("products", &searchTitleViewSet{}, Search("body"))
	r.Register("tags", Resource[Tag](Search("name")), Search("id"), Filter("name"))
	r.Register("plain", &searchTitleViewSet{})
	if _, err := r.Handler(); err != nil {
		t.Fatal(err)
	}
	metaOf := func(i int) Meta {
		switch ep := r.routes[i].ep.(type) {
		case *resource[Product]:
			return ep.meta
		case *resource[Tag]:
			return ep.meta
		}
		t.Fatalf("route %d has %T", i, r.routes[i].ep)
		return Meta{}
	}
	tests := []struct {
		route          int
		search, filter []string
	}{
		{0, []string{"body"}, []string{"in_stock"}},
		{1, []string{"id"}, []string{"name"}},
		{2, []string{"title"}, []string{"in_stock"}},
	}
	for _, tt := range tests {
		m := metaOf(tt.route)
		if !slices.Equal(m.SearchFields, tt.search) || !slices.Equal(m.FilterFields, tt.filter) {
			t.Errorf("%s: SearchFields %v, FilterFields %v; want %v and %v",
				r.routes[tt.route].prefix, m.SearchFields, m.FilterFields, tt.search, tt.filter)
		}
	}
}

type unknownListFields struct{ ModelViewSet[Product] }

func (*unknownListFields) Meta() Meta {
	return Meta{FilterFields: []string{"colour"}, SearchFields: []string{"title", "title"}, OrderingFields: []string{"-price"}}
}

func TestOptionProblems(t *testing.T) {
	got := handlerError(t, func(r *Router) {
		r.Register("tags", Resource[Tag](Filter("nope"), Allow("GET", "FETCH")))
		r.Register("products", &unknownListFields{}, Sort("secret"))
	})
	want := `painless: the API is misconfigured:
  Register("tags"): Allow has "FETCH", which is not one of GET, POST, PUT, PATCH, DELETE
  Register("tags"): Filter has "nope", which is not a field of shop.Tag. Choices are: id, name
  unknownListFields.Meta: FilterFields has "colour", which is not a field of shop.Product. Choices are: body, category, created_at, display_title, id, in_stock, price, published_at, slug, stock, tags, title, updated_at
  unknownListFields.Meta: SearchFields lists "title" twice
  Register("products"): Sort has "secret", which is not a field of shop.Product. Choices are: body, category, created_at, display_title, id, in_stock, price, published_at, slug, stock, tags, title, updated_at`
	if got != want {
		t.Errorf("error\n%s\nwant\n%s", got, want)
	}
}
