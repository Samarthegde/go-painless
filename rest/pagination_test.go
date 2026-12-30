package rest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	painless "github.com/Samarthegde/go-painless"
)

type pagedViewSet struct {
	ModelViewSet[Product]
	PaginationClass PageNumberPagination `page_size:"10"`
}

// pagedHandler serves 45 products at /api/products/ with the default
// paginator, and at /api/paged/ with pagedViewSet's.
func pagedHandler(t *testing.T, db painless.DB, products int, paginator Paginator) http.Handler {
	t.Helper()
	lamps := save(t, db, &Category{Name: "Lamps"})
	for i := range products {
		newProduct(t, db, fmt.Sprintf("Lamp %02d", i), lamps.ID)
	}
	r := NewRouter(Settings{DB: db, Prefix: "/api", DefaultPaginationClass: paginator})
	r.Register("products", &productViewSet{})
	r.Register("paged", &pagedViewSet{})
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

type pageBody struct {
	Count    int               `json:"count"`
	Next     *string           `json:"next"`
	Previous *string           `json:"previous"`
	Results  []json.RawMessage `json:"results"`
}

// getPage fetches target, expecting 200 and the paginated envelope.
func getPage(t *testing.T, h http.Handler, target string) pageBody {
	t.Helper()
	rec := do(h, "GET", target, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", target, rec.Code, rec.Body)
	}
	var p pageBody
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("GET %s: %v in %s", target, err, rec.Body)
	}
	return p
}

func link(s *string) string {
	if s == nil {
		return "null"
	}
	return *s
}

// checkPage compares a page's count, links and number of results.
func checkPage(t *testing.T, target string, p pageBody, count int, next, previous string, results int) {
	t.Helper()
	if p.Count != count || link(p.Next) != next || link(p.Previous) != previous || len(p.Results) != results {
		t.Errorf("GET %s: count %d, next %s, previous %s, %d results; want %d, %s, %s, %d",
			target, p.Count, link(p.Next), link(p.Previous), len(p.Results), count, next, previous, results)
	}
}

const productsURL = "http://example.com/api/products/"

func TestPageNumberPagination(t *testing.T) {
	db := testDB(t)
	h := pagedHandler(t, db, 45, &PageNumberPagination{PageSize: 20, PageSizeQueryParam: "page_size", MaxPageSize: 30})

	rec := do(h, "GET", "/api/products/", "")
	if want := `{"count":45,"next":"` + productsURL + `?page=2","previous":null,"results":[`; !strings.HasPrefix(rec.Body.String(), want) {
		t.Errorf("page 1 starts %.120s; want %s, keys in DRF's order", rec.Body, want)
	}
	for _, tc := range []struct {
		target, next, previous string
		results                int
	}{
		{"/api/products/", productsURL + "?page=2", "null", 20},
		{"/api/products/?page=1", productsURL + "?page=2", "null", 20},
		{"/api/products/?page=2", productsURL + "?page=3", productsURL, 20},
		{"/api/products/?page=3", "null", productsURL + "?page=2", 5},
		{"/api/products/?page=last", "null", productsURL + "?page=2", 5},
		{"/api/products/?page_size=50", productsURL + "?page=2&page_size=50", "null", 30},
		{"/api/products/?page_size=0", productsURL + "?page=2&page_size=0", "null", 20},
		{"/api/products/?page_size=-4", productsURL + "?page=2&page_size=-4", "null", 20},
		{"/api/products/?page_size=abc", productsURL + "?page=2&page_size=abc", "null", 20},
		{"/api/products/?search=red+lamp&page=2", productsURL + "?page=3&search=red+lamp", productsURL + "?search=red+lamp", 20},
	} {
		checkPage(t, tc.target, getPage(t, h, tc.target), 45, tc.next, tc.previous, tc.results)
	}
	if first := getPage(t, h, "/api/products/"); !strings.Contains(string(first.Results[0]), `"title":"Lamp 00"`) ||
		!strings.Contains(string(getPage(t, h, "/api/products/?page=3").Results[4]), `"title":"Lamp 44"`) {
		t.Error("pages don't follow the list's order")
	}
	for _, target := range []string{"/api/products/?page=4", "/api/products/?page=abc", "/api/products/?page=0", "/api/products/?page=2.0"} {
		expect(t, do(h, "GET", target, ""), http.StatusNotFound, `{"detail": "Invalid page."}`)
	}

	// The viewset's PaginationClass wins over the default.
	paged := "http://example.com/api/paged/"
	checkPage(t, "/api/paged/", getPage(t, h, "/api/paged/"), 45, paged+"?page=2", "null", 10)
	checkPage(t, "/api/paged/?page=5", getPage(t, h, "/api/paged/?page=5"), 45, "null", paged+"?page=4", 5)
}

func TestLimitOffsetPagination(t *testing.T) {
	db := testDB(t)
	h := pagedHandler(t, db, 45, LimitOffsetPagination{DefaultLimit: 20, MaxLimit: 30})
	for _, tc := range []struct {
		target, next, previous string
		results                int
	}{
		{"/api/products/", productsURL + "?limit=20&offset=20", "null", 20},
		{"/api/products/?limit=10&offset=40", "null", productsURL + "?limit=10&offset=30", 5},
		{"/api/products/?limit=500", productsURL + "?limit=30&offset=30", "null", 30},
		{"/api/products/?limit=abc", productsURL + "?limit=20&offset=20", "null", 20},
		{"/api/products/?limit=0", productsURL + "?limit=20&offset=20", "null", 20},
		{"/api/products/?limit=-1", productsURL + "?limit=20&offset=20", "null", 20},
		{"/api/products/?offset=-3", productsURL + "?limit=20&offset=20", "null", 20},
		{"/api/products/?offset=abc", productsURL + "?limit=20&offset=20", "null", 20},
		{"/api/products/?offset=10&limit=10", productsURL + "?limit=10&offset=20", productsURL + "?limit=10", 10},
		{"/api/products/?offset=100", "null", productsURL + "?limit=20&offset=80", 0},
		{"/api/products/?ordering=-price&offset=20&limit=10", productsURL + "?limit=10&offset=30&ordering=-price",
			productsURL + "?limit=10&offset=10&ordering=-price", 10},
	} {
		checkPage(t, tc.target, getPage(t, h, tc.target), 45, tc.next, tc.previous, tc.results)
	}
	if p := getPage(t, h, "/api/products/?offset=-3"); !strings.Contains(string(p.Results[0]), `"title":"Lamp 00"`) {
		t.Errorf("offset=-3 starts at %s; want the first row", p.Results[0])
	}
}

func TestNoPaginationAndEmptyPages(t *testing.T) {
	db := testDB(t)
	h := pagedHandler(t, db, 45, nil)
	rec := do(h, "GET", "/api/products/", "")
	var list []json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list) != 45 {
		t.Errorf("without pagination: %d items, %v; want a plain array of 45", len(list), err)
	}
	// A paginator without a page size doesn't paginate, as in DRF.
	h = pagedHandler(t, testDB(t), 3, PageNumberPagination{})
	if body := do(h, "GET", "/api/products/", "").Body.String(); !strings.HasPrefix(body, "[") {
		t.Errorf("PageNumberPagination without PageSize: %.60s; want a plain array", body)
	}

	for _, paginator := range []Paginator{PageNumberPagination{PageSize: 20}, LimitOffsetPagination{DefaultLimit: 20}} {
		h := pagedHandler(t, testDB(t), 0, paginator)
		expect(t, do(h, "GET", "/api/products/", ""), http.StatusOK, `{"count": 0, "next": null, "previous": null, "results": []}`)
	}
}

type pointerPagination struct {
	ModelViewSet[Product]
	PaginationClass *PageNumberPagination
}

type notAPaginator struct {
	ModelViewSet[Product]
	PaginationClass Tag
}

type misspelledPagination struct {
	ModelViewSet[Product]
	PaginationClass PageNumberPagination `page_sise:"10" max_page_size:"ten"`
}

func TestPaginationClassProblems(t *testing.T) {
	got := handlerError(t, func(r *Router) {
		r.Register("pointer", &pointerPagination{})
		r.Register("not", &notAPaginator{})
		r.Register("misspelled", &misspelledPagination{})
	})
	for _, want := range []string{
		"pointerPagination.PaginationClass: is a pointer, *PageNumberPagination; declare the class itself, such as PaginationClass PageNumberPagination",
		"notAPaginator.PaginationClass: Tag is not a pagination class; use rest.PageNumberPagination or rest.LimitOffsetPagination, or implement rest.Paginator",
		`misspelledPagination.PaginationClass: PageNumberPagination has no attribute "page_sise"; did you mean page_size?`,
		`misspelledPagination.PaginationClass: max_page_size="ten" must be a whole number of 0 or more`,
	} {
		if !strings.Contains(got, "  "+want+"\n") && !strings.HasSuffix(got, "  "+want) {
			t.Errorf("Handler's error lacks\n  %s\ngot:\n%s", want, got)
		}
	}
}
