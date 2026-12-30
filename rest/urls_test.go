package rest

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// catalogURLs and blogURLs are two apps' urls.go.
func catalogURLs(router *Router) {
	router.Register("products", &productViewSet{})
}

func blogURLs(router *Router) {
	router.Register("posts", &tagViewSet{})
}

func TestIncludeServesEachAppUnderItsPrefix(t *testing.T) {
	db := testDB(t)
	lamps := save(t, db, &Category{Name: "Lamps"})
	desk := newProduct(t, db, "Desk Lamp", lamps.ID)
	red := save(t, db, &Tag{Name: "red"})
	urls := URLPatterns(
		Include("api/", catalogURLs),
		Include("api/", blogURLs),
		Include("v2/", catalogURLs),
	)
	h, err := urls.Handler(db, Settings{})
	if err != nil {
		t.Fatal(err)
	}

	expect(t, do(h, "GET", "/api/", ""), http.StatusOK,
		`{"products": "http://example.com/api/products/", "posts": "http://example.com/api/posts/"}`)
	expect(t, do(h, "GET", "/v2/", ""), http.StatusOK, `{"products": "http://example.com/v2/products/"}`)

	for _, path := range []string{"/api/products/", "/v2/products/"} {
		rec := do(h, "GET", path, "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), fmt.Sprintf(`"id":%d,"title":"Desk Lamp"`, desk.ID)) {
			t.Errorf("GET %s: status %d, body %s; want 200 with the product", path, rec.Code, rec.Body)
		}
	}
	expect(t, do(h, "GET", "/api/posts/", ""), http.StatusOK, fmt.Sprintf(`[{"id": %d, "name": "red"}]`, red.ID))

	for _, path := range []string{"/v2/posts/", "/other/", "/"} {
		expect(t, do(h, "GET", path, ""), http.StatusNotFound, `{"detail": "Not found."}`)
	}
	if rec := do(h, "GET", "/api/products", ""); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/api/products/" {
		t.Errorf("GET /api/products: status %d, Location %q; want 301 to /api/products/", rec.Code, rec.Header().Get("Location"))
	}
	if rec := do(h, "GET", "/v2?x=1", ""); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/v2/?x=1" {
		t.Errorf("GET /v2?x=1: status %d, Location %q; want 301 to /v2/?x=1", rec.Code, rec.Header().Get("Location"))
	}
}

func TestIncludeAtTheRootAndWithoutTrailingSlash(t *testing.T) {
	db := testDB(t)
	h, err := URLPatterns(Include("", catalogURLs)).Handler(db, Settings{})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, do(h, "GET", "/", ""), http.StatusOK, `{"products": "http://example.com/products/"}`)
	expect(t, do(h, "GET", "/products/", ""), http.StatusOK, `[]`)
	expect(t, do(h, "GET", "/other/", ""), http.StatusNotFound, `{"detail": "Not found."}`)

	h, err = URLPatterns(Include("api/v1/", catalogURLs)).Handler(db, Settings{NoTrailingSlash: true})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, do(h, "GET", "/api/v1/", ""), http.StatusOK, `{"products": "http://example.com/api/v1/products"}`)
	expect(t, do(h, "GET", "/api/v1/products", ""), http.StatusOK, `[]`)
}

func TestURLPatternsReportsEveryProblem(t *testing.T) {
	misconfigured := func(router *Router) { router.Register("misspelled", &misspelledViewSet{}) }
	_, err := URLPatterns(
		Include("api", catalogURLs),
		Include("/v2/", catalogURLs),
		Include("v3/", nil),
		Include("api/", misconfigured),
		Include("v4/", misconfigured),
		Include("v4/", func(router *Router) { router.Register("bad prefix/", &productViewSet{}) }),
	).Handler(offlineDB(t), Settings{DB: offlineDB(t), Prefix: "/api"})
	if err == nil {
		t.Fatal("Handler returned no error")
	}
	want := `painless: the API is misconfigured:
  Settings: leave DB empty with URLPatterns; the database is Handler's db argument
  Settings: leave Prefix empty with URLPatterns; each app's path is its Include prefix
  Include("api"): the prefix must be a path ending in /, such as api/ or api/v1/, or "" for the root
  Include("/v2/"): the prefix must be a path ending in /, such as api/ or api/v1/, or "" for the root
  Include("v3/"): the URLs function is nil
  misspelledViewSet.Getqueryset: looks like a misspelling of GetQueryset
  misspelledViewSet.PerfromCreate: looks like a misspelling of PerformCreate
  Register("bad prefix/"): the prefix must be letters, digits, _ and -, such as products or shop/products, without slashes at either end`
	if err.Error() != want {
		t.Errorf("error:\n%s\nwant:\n%s", err, want)
	}

	if _, err := URLPatterns().Handler(offlineDB(t), Settings{}); err == nil ||
		!strings.Contains(err.Error(), `URLPatterns: no app is included; add one, such as rest.Include("api/", catalog.URLs)`) {
		t.Errorf("no patterns: error %v", err)
	}
	if _, err := URLPatterns(Include("api/", catalogURLs)).Handler(nil, Settings{}); err == nil ||
		!strings.Contains(err.Error(), "Handler: db is required, such as the pool from painless.Connect") || strings.Contains(err.Error(), "Settings: DB") {
		t.Errorf("no database: error %v", err)
	}
}
