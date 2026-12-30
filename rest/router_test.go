package rest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	painless "github.com/Samarthegde/go-painless"
)

type productViewSet struct{ ModelViewSet[Product] }

type tagViewSet struct{ ReadOnlyModelViewSet[Tag] }

type slugViewSet struct {
	ModelViewSet[Product] `lookup_field:"slug"`
}

// apiHandler returns the handler of a router on db with products and tags
// registered. change, when given, adjusts the settings first.
func apiHandler(t *testing.T, db painless.DB, change func(*Settings)) http.Handler {
	t.Helper()
	s := Settings{}
	if change != nil {
		change(&s)
	}
	r := NewRouter(db, "/api", s)
	r.Register("products", &productViewSet{})
	r.Register("tags", &tagViewSet{})
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// do sends a request with an optional JSON body to h.
func do(h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, "http://example.com"+target, nil)
	} else {
		req = httptest.NewRequest(method, "http://example.com"+target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// expect checks a response's status and its full JSON body.
func expect(t *testing.T, rec *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	if rec.Code != status {
		t.Errorf("status %d; want %d (body %s)", rec.Code, status, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type %q; want application/json", ct)
	}
	assertJSON(t, rec.Body.Bytes(), body)
}

func TestListAndRetrieve(t *testing.T) {
	db := testDB(t)
	lamps := save(t, db, &Category{Name: "Lamps"})
	red := save(t, db, &Tag{Name: "red"})
	floor := newProduct(t, db, "Floor <Lamp> & co", lamps.ID)
	desk := newProduct(t, db, "Desk Lamp", lamps.ID, red.ID)
	h := apiHandler(t, db, nil)

	productJSON := func(p *Product, tags string) string {
		return fmt.Sprintf(`{"id":%d,"title":%q,"slug":"","body":%q,"price":25,"stock":5,"in_stock":true,`+
			`"published_at":null,"display_title":null,"created_at":"2026-01-02T03:04:05Z",`+
			`"updated_at":"2026-01-02T03:04:05.000123Z","category":%d,"tags":%s}`,
			p.ID, p.Title, p.Body, lamps.ID, tags)
	}
	deskJSON := productJSON(desk, fmt.Sprintf("[%d]", red.ID))
	floorJSON := productJSON(floor, "[]")

	rec := do(h, "GET", "/api/products/", "")
	expect(t, rec, 200, "["+deskJSON+","+floorJSON+"]") // by title, the model's Meta ordering
	if !strings.Contains(rec.Body.String(), `"title":"Floor <Lamp> & co"`) {
		t.Errorf("body %s; want <, > and & unescaped", rec.Body)
	}
	if string(rec.Body.Bytes()) != "["+deskJSON+","+floorJSON+"]" {
		t.Errorf("list body\n  %s\nwant, in DRF's key order\n  %s", rec.Body, "["+deskJSON+","+floorJSON+"]")
	}
	expect(t, do(h, "GET", fmt.Sprintf("/api/products/%d/", desk.ID), ""), 200, deskJSON)
	expect(t, do(h, "GET", fmt.Sprintf("/api/products/%d/?ignored=1", floor.ID), ""), 200, floorJSON)
}

func TestListWithoutOrderingUsesPrimaryKey(t *testing.T) {
	db := testDB(t)
	zeta := save(t, db, &Tag{Name: "zeta"})
	alpha := save(t, db, &Tag{Name: "alpha"})
	mid := save(t, db, &Tag{Name: "mid"})
	expect(t, do(apiHandler(t, db, nil), "GET", "/api/tags/", ""), 200, fmt.Sprintf(
		`[{"id":%d,"name":"zeta"},{"id":%d,"name":"alpha"},{"id":%d,"name":"mid"}]`, zeta.ID, alpha.ID, mid.ID))
}

func TestEmptyList(t *testing.T) {
	db := testDB(t)
	expect(t, do(apiHandler(t, db, nil), "GET", "/api/products/", ""), 200, `[]`)
}

func TestNotFound(t *testing.T) {
	db := testDB(t)
	lamps := save(t, db, &Category{Name: "Lamps"})
	p := newProduct(t, db, "Desk Lamp", lamps.ID)
	h := apiHandler(t, db, nil)
	tests := []struct {
		path string
		body string
	}{
		{fmt.Sprintf("/api/products/%d/", p.ID+100), `{"detail": "No Product matches the given query."}`},
		{"/api/products/abc/", `{"detail": "Not found."}`},
		{"/api/products/1;DROP/", `{"detail": "Not found."}`},
		{"/api/products/1%27%20OR%20%271%27=%271/", `{"detail": "Not found."}`},
		{"/api/products/99999999999999999999/", `{"detail": "Not found."}`},
		{"/api/products/1.5/", `{"detail": "Not found."}`},
		{"/api/nothing/", `{"detail": "Not found."}`},
		{"/api/nothing", `{"detail": "Not found."}`},
		{"/api/products/1/2/", `{"detail": "Not found."}`},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			expect(t, do(h, "GET", tt.path, ""), 404, tt.body)
		})
	}
	n, err := painless.Objects[Product](db).Count(context.Background())
	if err != nil || n != 1 {
		t.Errorf("after the requests: %d products, error %v; want the table and its row intact", n, err)
	}
}

func TestMethodNotAllowed(t *testing.T) {
	db := testDB(t)
	tag := save(t, db, &Tag{Name: "red"})
	h := apiHandler(t, db, nil)
	tests := []struct {
		method, path string
		allow        string
	}{
		{"PATCH", "/api/products/", "GET, HEAD, POST"},
		{"DELETE", "/api/products/", "GET, HEAD, POST"},
		{"POST", "/api/tags/", "GET, HEAD"},
		{"PUT", fmt.Sprintf("/api/tags/%d/", tag.ID), "GET, HEAD"},
		{"PATCH", fmt.Sprintf("/api/tags/%d/", tag.ID), "GET, HEAD"},
		{"DELETE", fmt.Sprintf("/api/tags/%d/", tag.ID), "GET, HEAD"},
		{"POST", "/api/", "GET, HEAD"},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			rec := do(h, tt.method, tt.path, `{"name":"blue"}`)
			expect(t, rec, 405, fmt.Sprintf(`{"detail": "Method \"%s\" not allowed."}`, tt.method))
			if got := rec.Header().Get("Allow"); got != tt.allow {
				t.Errorf("Allow %q; want %q", got, tt.allow)
			}
		})
	}
	n, err := painless.Objects[Tag](db).Count(context.Background())
	if err != nil || n != 1 {
		t.Errorf("after the requests: %d tags, error %v; want only the first", n, err)
	}
}

func TestAPIRoot(t *testing.T) {
	db := testDB(t)
	rec := do(apiHandler(t, db, nil), "GET", "/api/", "")
	want := `{"products":"http://example.com/api/products/","tags":"http://example.com/api/tags/"}`
	expect(t, rec, 200, want)
	if rec.Body.String() != want {
		t.Errorf("body %s; want the prefixes in registration order: %s", rec.Body, want)
	}

	rec = do(apiHandler(t, db, func(s *Settings) { s.NoTrailingSlash = true }), "GET", "/api/", "")
	expect(t, rec, 200, `{"products":"http://example.com/api/products","tags":"http://example.com/api/tags"}`)

	req := httptest.NewRequest("GET", "https://example.com/api/", nil)
	rec = httptest.NewRecorder()
	apiHandler(t, db, nil).ServeHTTP(rec, req)
	expect(t, rec, 200, `{"products":"https://example.com/api/products/","tags":"https://example.com/api/tags/"}`)

	root := NewRouter(db, "", Settings{})
	root.Register("products", &productViewSet{})
	root.Register("tags", &tagViewSet{})
	rootHandler, err := root.Handler()
	if err != nil {
		t.Fatal(err)
	}
	rec = do(rootHandler, "GET", "/", "")
	expect(t, rec, 200, `{"products":"http://example.com/products/","tags":"http://example.com/tags/"}`)
}

func TestTrailingSlash(t *testing.T) {
	db := testDB(t)
	lamps := save(t, db, &Category{Name: "Lamps"})
	p := newProduct(t, db, "Desk Lamp", lamps.ID)
	h := apiHandler(t, db, nil)
	redirects := map[string]string{
		"/api/products":                       "/api/products/",
		"/api/products?search=lamp&page=2":    "/api/products/?search=lamp&page=2",
		fmt.Sprintf("/api/products/%d", p.ID): fmt.Sprintf("/api/products/%d/", p.ID),
		"/api":                                "/api/",
	}
	for from, to := range redirects {
		rec := do(h, "GET", from, "")
		if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != to {
			t.Errorf("GET %s: %d to %q; want 301 to %q", from, rec.Code, rec.Header().Get("Location"), to)
		}
	}

	// A path that isn't clean is never echoed back: //evil.example/... would
	// send a browser to another host. ServeMux redirects it to a path on
	// this host instead.
	for _, raw := range []string{"//evil.example/../api/products", "//evil.example/%2e%2e/api/products", "/api//products"} {
		rec := do(h, "GET", raw, "")
		loc := rec.Header().Get("Location")
		if loc == "" || !strings.HasPrefix(loc, "/") || strings.HasPrefix(loc, "//") || strings.HasPrefix(loc, "/\\") {
			t.Errorf("GET %s: %d Location %q; want a redirect to a path on this host", raw, rec.Code, loc)
		}
	}

	flat := apiHandler(t, db, func(s *Settings) { s.NoTrailingSlash = true })
	if rec := do(flat, "GET", "/api/products", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Desk Lamp") {
		t.Errorf("NoTrailingSlash: GET /api/products: %d %s; want 200 with the list", rec.Code, rec.Body)
	}
	if rec := do(flat, "GET", fmt.Sprintf("/api/products/%d", p.ID), ""); rec.Code != 200 {
		t.Errorf("NoTrailingSlash: GET /api/products/%d: %d; want 200", p.ID, rec.Code)
	}
	expect(t, do(flat, "GET", "/api/products/", ""), 404, `{"detail": "Not found."}`)
}

func TestLookupField(t *testing.T) {
	db := testDB(t)
	lamps := save(t, db, &Category{Name: "Lamps"})
	p := newProduct(t, db, "Desk Lamp", lamps.ID)
	if _, err := db.Exec(context.Background(), `UPDATE shop_product SET slug = 'desk-lamp' WHERE id = $1`, p.ID); err != nil {
		t.Fatal(err)
	}
	r := NewRouter(db, "/api", Settings{})
	r.Register("products", &slugViewSet{})
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	if rec := do(h, "GET", "/api/products/desk-lamp/", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"slug":"desk-lamp"`) {
		t.Errorf("GET by slug: %d %s; want 200 with the product", rec.Code, rec.Body)
	}
	expect(t, do(h, "GET", "/api/products/floor-lamp/", ""), 404, `{"detail": "No Product matches the given query."}`)
	expect(t, do(h, "GET", fmt.Sprintf("/api/products/%d/", p.ID), ""), 404, `{"detail": "No Product matches the given query."}`)
}

func TestHead(t *testing.T) {
	db := testDB(t)
	lamps := save(t, db, &Category{Name: "Lamps"})
	p := newProduct(t, db, "Desk Lamp", lamps.ID)
	h := apiHandler(t, db, nil)
	for _, path := range []string{"/api/", "/api/products/", fmt.Sprintf("/api/products/%d/", p.ID)} {
		get := do(h, "GET", path, "")
		head := do(h, "HEAD", path, "")
		if head.Code != 200 || head.Body.Len() != 0 {
			t.Errorf("HEAD %s: %d with %d bytes; want 200 with no body", path, head.Code, head.Body.Len())
		}
		if head.Header().Get("Content-Length") != fmt.Sprint(get.Body.Len()) {
			t.Errorf("HEAD %s: Content-Length %q; want the GET body's %d", path, head.Header().Get("Content-Length"), get.Body.Len())
		}
	}
}

func TestConcurrentRequests(t *testing.T) {
	db := testDB(t)
	lamps := save(t, db, &Category{Name: "Lamps"})
	red := save(t, db, &Tag{Name: "red"})
	p := newProduct(t, db, "Desk Lamp", lamps.ID, red.ID)
	h := apiHandler(t, db, nil)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			path := "/api/products/"
			if i%2 == 1 {
				path = fmt.Sprintf("/api/products/%d/", p.ID)
			}
			if rec := do(h, "GET", path, ""); rec.Code != 200 {
				t.Errorf("GET %s: %d %s", path, rec.Code, rec.Body)
			}
		})
	}
	wg.Wait()
}

// Viewsets with configuration mistakes.

type notAViewSet struct{}

type lookupTypo struct {
	ModelViewSet[Product] `lookup_field:"sulg"`
}

type lookupFloat struct {
	ModelViewSet[Product] `lookup_field:"price"`
}

type wrongModelSerializer struct {
	ModelViewSet[Product]
	SerializerClass ModelSerializer[Tag]
}

type notASerializer struct {
	ModelViewSet[Product]
	SerializerClass string
}

type badSerializerViewSet struct {
	ModelViewSet[Product]
	SerializerClass badFieldsOnlySerializer
}

type badFieldsOnlySerializer struct {
	ModelSerializer[Product] `fields:"title,titel"`
}

// offlineDB returns a pool that never connects, for tests that only build
// handlers.
func offlineDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), "postgres://nobody@127.0.0.1:1/none")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestHandlerReportsEveryProblem(t *testing.T) {
	shared := &productViewSet{}
	r := NewRouter(nil, "api", Settings{})
	r.Register("products", &productViewSet{})
	r.Register("products", &productViewSet{})
	r.Register("/tags/", &tagViewSet{})
	r.Register("values", productViewSet{})
	r.Register("things", &notAViewSet{})
	r.Register("nothing", nil)
	r.Register("typo", &lookupTypo{})
	r.Register("float", &lookupFloat{})
	r.Register("wrong", &wrongModelSerializer{})
	r.Register("string", &notASerializer{})
	r.Register("fields", &badSerializerViewSet{})
	r.Register("shared", shared)
	r.Register("shared-again", shared)
	_, err := r.Handler()
	if err == nil {
		t.Fatal("Handler returned no error")
	}
	want := `painless: the API is misconfigured:
  Register("products"): the prefix is already registered
  Register("/tags/"): the prefix must be letters, digits, _ and -, such as products or shop/products, without slashes at either end
  Register("values"): pass a pointer to the viewset, such as &productViewSet{}
  Register("things"): notAViewSet is not a viewset; embed rest.ModelViewSet[T] or rest.ReadOnlyModelViewSet[T] in it
  Register("nothing"): the viewset is nil
  lookupTypo: lookup_field "sulg" is not a field of shop.Product
  lookupFloat: lookup_field "price" is a double field; use an integer, string or foreign key field
  wrongModelSerializer.SerializerClass: ModelSerializer[Tag] serializes shop.Tag, not shop.Product
  notASerializer.SerializerClass: string is not a serializer; embed rest.ModelSerializer[Product] in it, or implement rest.Serializer[Product]
  badFieldsOnlySerializer: fields has "titel", which is not a field of shop.Product. Choices are: body, category, created_at, display_title, id, in_stock, price, published_at, slug, stock, tags, title, updated_at
  productViewSet: this viewset value is already registered; give each prefix its own value, such as &productViewSet{}
  NewRouter: db is required, such as the pool from painless.Connect
  NewRouter: the prefix "api" must be a path such as /api, of letters, digits, _, ., ~ and -`
	if err.Error() != want {
		t.Errorf("error\n%s\nwant\n%s", err, want)
	}
}

func TestHandlerWithoutProblems(t *testing.T) {
	r := NewRouter(offlineDB(t), "/api/v1/", Settings{})
	r.Register("products", &slugViewSet{})
	r.Register("shop/tags", &tagViewSet{})
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	expect(t, do(h, "GET", "/api/v1/", ""), 200,
		`{"products":"http://example.com/api/v1/products/","shop/tags":"http://example.com/api/v1/shop/tags/"}`)
}

// nestedActionViewSet's detail action c makes /api/a/{lookup}/c/, which
// matches the same paths as a/b's detail URL /api/a/b/{lookup}/.
type nestedActionViewSet struct {
	ModelViewSet[Product]
	_ Action `action:"C" detail:"true"`
}

func (*nestedActionViewSet) C(r *Request) Response { return Response{} }

func TestNestedPrefixConflictIsAProblem(t *testing.T) {
	got := handlerError(t, func(r *Router) {
		r.Register("a", &nestedActionViewSet{})
		r.Register("a/b", &productViewSet{})
	})
	want := `  Register("a/b"): its URL /api/a/b/{lookup}/{$} matches the same paths as /api/a/{lookup}/c/{$}; use prefixes that don't nest, such as a and a-b`
	if !strings.Contains(got, want) {
		t.Errorf("Handler's error:\n%s\nwant it to contain:\n%s", got, want)
	}
}
