package rest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	painless "github.com/Samarthegde/go-painless"
)

type filteredViewSet struct {
	ModelViewSet[Product] `filterset_fields:"in_stock,category,stock,title,price,published_at" search_fields:"title,body" ordering_fields:"price,title,stock" ordering:"-stock"`
	FilterBackends        struct {
		DjangoFilterBackend
		SearchFilter
		OrderingFilter
	}
}

// metaOrderedViewSet has OrderingFilter but no ordering tag.
type metaOrderedViewSet struct {
	ModelViewSet[Product] `ordering_fields:"price"`
	FilterBackends        struct{ OrderingFilter }
}

type tagOrderingViewSet struct {
	ModelViewSet[Tag] `ordering_fields:"name"`
	FilterBackends    struct{ OrderingFilter }
}

// writeOnlyStockSerializer hides stock, so OrderingFilter's default fields
// leave it out.
type writeOnlyStockSerializer struct {
	ModelSerializer[Product] `fields:"id,title,stock,price" write_only_fields:"stock"`
}

type defaultOrderingFieldsViewSet struct {
	ModelViewSet[Product]
	SerializerClass writeOnlyStockSerializer
	FilterBackends  struct{ OrderingFilter }
}

// customOrderingViewSet serializes by hand, so OrderingFilter can't know
// which fields clients see: only its ordering tag orders the list.
type customOrderingViewSet struct {
	ModelViewSet[Product] `ordering:"-price"`
	SerializerClass       productOut
	FilterBackends        struct{ OrderingFilter }
}

// noSearchFieldsViewSet runs SearchFilter without search_fields.
type noSearchFieldsViewSet struct {
	ModelViewSet[Product]
	FilterBackends struct{ SearchFilter }
}

// searchOnlyViewSet runs only SearchFilter, with its parameter renamed, and
// orders by its tag without OrderingFilter.
type searchOnlyViewSet struct {
	ModelViewSet[Product] `filterset_fields:"in_stock" search_fields:"title" ordering:"-price"`
	FilterBackends        struct {
		SearchFilter `search_param:"q"`
	}
}

// userOrderedViewSet orders by title itself, which the ordering tag
// doesn't change.
type userOrderedViewSet struct {
	ModelViewSet[Product] `ordering:"-price"`
}

func (*userOrderedViewSet) GetQueryset(r *Request) QuerySet[Product] {
	return painless.Objects[Product](r.DB).OrderBy("title")
}

// defaultBackendsViewSet has no FilterBackends field, so the settings'
// apply.
type defaultBackendsViewSet struct {
	ModelViewSet[Product] `filterset_fields:"in_stock"`
}

// filterFixture has six products in categories a and b:
//
//	title         body              price  stock  in_stock  category
//	Red Shoe      a bright shoe     50     3      true      a
//	Blue Shoe     red laces         30     0      false     a
//	Red Hat       warm              20     5      true      b
//	Shoe Rack     holds a red shoe  80     1      true      b
//	Sale: 50% Off sale              5      9      true      b
//	500 Sign                        7      2      false     a
type filterFixture struct {
	db     painless.DB
	h      http.Handler
	a, b   int64
	byName map[string]int64
}

func newFilterFixture(t *testing.T, settings Settings) *filterFixture {
	t.Helper()
	db := testDB(t)
	fx := &filterFixture{db: db, byName: map[string]int64{}}
	fx.a = save(t, db, &Category{Name: "a"}).ID
	fx.b = save(t, db, &Category{Name: "b"}).ID
	for _, p := range []struct {
		title, body string
		price       float64
		stock       int
		inStock     bool
		category    int64
	}{
		{"Red Shoe", "a bright shoe", 50, 3, true, fx.a},
		{"Blue Shoe", "red laces", 30, 0, false, fx.a},
		{"Red Hat", "warm", 20, 5, true, fx.b},
		{"Shoe Rack", "holds a red shoe", 80, 1, true, fx.b},
		{"Sale: 50% Off", "sale", 5, 9, true, fx.b},
		{"500 Sign", "", 7, 2, false, fx.a},
	} {
		saved := save(t, db, &Product{Title: p.title, Body: p.body, Price: p.price, Stock: p.stock, InStock: p.inStock,
			Category: painless.ForeignKey[Category]{ID: p.category}})
		fx.byName[p.title] = saved.ID
	}
	for _, tag := range []string{"zinc", "amber", "moss"} {
		save(t, db, &Tag{Name: tag})
	}
	r := NewRouter(db, "/api", settings)
	r.Register("filtered", &filteredViewSet{})
	r.Register("meta-ordered", &metaOrderedViewSet{})
	r.Register("tags", &tagOrderingViewSet{})
	r.Register("default-ordering-fields", &defaultOrderingFieldsViewSet{})
	r.Register("search-only", &searchOnlyViewSet{})
	r.Register("user-ordered", &userOrderedViewSet{})
	r.Register("default-backends", &defaultBackendsViewSet{})
	r.Register("custom-ordering", &customOrderingViewSet{})
	r.Register("no-search-fields", &noSearchFieldsViewSet{})
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	fx.h = h
	return fx
}

// names lists the titles (or tag names) a list request returns, in order.
func (fx *filterFixture) names(t *testing.T, target string) []string {
	t.Helper()
	rec := do(fx.h, "GET", target, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", target, rec.Code, rec.Body)
	}
	var rows []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatalf("GET %s: %v in %s", target, err, rec.Body)
	}
	out := []string{}
	for _, row := range rows {
		name, ok := row["title"].(string)
		if !ok {
			name, _ = row["name"].(string)
		}
		out = append(out, name)
	}
	return out
}

func sortedNames(names []string) []string {
	slices.Sort(names)
	return names
}

var allSix = []string{"500 Sign", "Blue Shoe", "Red Hat", "Red Shoe", "Sale: 50% Off", "Shoe Rack"}

func TestDjangoFilterBackend(t *testing.T) {
	fx := newFilterFixture(t, Settings{})
	for query, want := range map[string][]string{
		"in_stock=true":                  {"Red Hat", "Red Shoe", "Sale: 50% Off", "Shoe Rack"},
		"in_stock=FALSE":                 {"500 Sign", "Blue Shoe"},
		"in_stock=0":                     {"500 Sign", "Blue Shoe"},
		"in_stock=maybe":                 allSix,
		"in_stock=yes":                   allSix,
		fmt.Sprintf("category=%d", fx.b): {"Red Hat", "Sale: 50% Off", "Shoe Rack"},
		fmt.Sprintf("category=%d&in_stock=false", fx.a): {"500 Sign", "Blue Shoe"},
		"stock=5":                       {"Red Hat"},
		"stock=5.0":                     {"Red Hat"},
		"stock=+5":                      {"Red Hat"},
		"stock=99999999999999999999999": {},
		"stock=":                        allSix,
		"price=7":                       {"500 Sign"},
		"title=Red+Hat":                 {"Red Hat"},
		"title=+Red+Hat+":               {"Red Hat"},
		"title=red+hat":                 {},
		"colour=red":                    allSix,
		"in_stock=true&in_stock=false":  {"500 Sign", "Blue Shoe"},
	} {
		if got := sortedNames(fx.names(t, "/api/filtered/?"+query)); !slices.Equal(got, want) {
			t.Errorf("?%s = %q; want %q", query, got, want)
		}
	}
	for query, want := range map[string]string{
		"stock=abc":       `{"stock": ["Enter a number."]}`,
		"stock=NaN":       `{"stock": ["Enter a number."]}`,
		"price=1e":        `{"price": ["Enter a number."]}`,
		"category=999":    `{"category": ["Select a valid choice. That choice is not one of the available choices."]}`,
		"category=abc":    `{"category": ["Select a valid choice. That choice is not one of the available choices."]}`,
		"published_at=no": `{"published_at": ["Enter a valid date/time."]}`,
		"stock=x&category=999": `{"stock": ["Enter a number."],
			"category": ["Select a valid choice. That choice is not one of the available choices."]}`,
	} {
		expect(t, do(fx.h, "GET", "/api/filtered/?"+query, ""), http.StatusBadRequest, want)
	}

	// A detail URL is filtered too, as DRF's get_object filters.
	blue := fx.byName["Blue Shoe"]
	expect(t, do(fx.h, "GET", fmt.Sprintf("/api/filtered/%d/?in_stock=true", blue), ""), http.StatusNotFound,
		`{"detail": "No Product matches the given query."}`)
	if rec := do(fx.h, "GET", fmt.Sprintf("/api/filtered/%d/?in_stock=false", blue), ""); rec.Code != http.StatusOK {
		t.Errorf("detail with a matching filter: %d %s", rec.Code, rec.Body)
	}
}

func TestSearchFilter(t *testing.T) {
	fx := newFilterFixture(t, Settings{})
	for search, want := range map[string][]string{
		"red shoe":                       {"Blue Shoe", "Red Shoe", "Shoe Rack"},
		`"red shoe"`:                     {"Red Shoe", "Shoe Rack"},
		"red,shoe":                       {"Blue Shoe", "Red Shoe", "Shoe Rack"},
		"RED   ,SHOE,":                   {"Blue Shoe", "Red Shoe", "Shoe Rack"},
		"50%":                            {"Sale: 50% Off"},
		"0_":                             {},
		"warm":                           {"Red Hat"},
		"":                               allSix,
		"   ":                            allSix,
		"'; DROP TABLE shop_product; --": {},
	} {
		if got := sortedNames(fx.names(t, "/api/filtered/?search="+url.QueryEscape(search))); !slices.Equal(got, want) {
			t.Errorf("?search=%s = %q; want %q", search, got, want)
		}
	}
	// DRF's CharField refuses a NUL in the search term, and the view sends
	// the ValidationError's list.
	expect(t, do(fx.h, "GET", "/api/filtered/?search=a%00b", ""), 400, `["Null characters are not allowed."]`)
	expect(t, do(fx.h, "GET", "/api/no-search-fields/?search=a%00b", ""), 400, `["Null characters are not allowed."]`)
	if got := sortedNames(fx.names(t, "/api/no-search-fields/?search=red")); !slices.Equal(got, allSix) {
		t.Errorf("SearchFilter without search_fields: ?search=red = %q; want every row", got)
	}

	var n int
	if err := fx.db.QueryRow(context.Background(), "SELECT count(*) FROM shop_product").Scan(&n); err != nil || n != 6 {
		t.Errorf("after the injection attempt: %d rows, %v; want the table and its 6 rows", n, err)
	}
}

func TestSearchTerms(t *testing.T) {
	for search, want := range map[string][]string{
		"red shoe":         {"red", "shoe"},
		"  red \t shoe  ":  {"red", "shoe"},
		`"red shoe" hat`:   {"red shoe", "hat"},
		`'red shoe'`:       {"red shoe"},
		"red,shoe,,hat":    {"red", "shoe", "hat"},
		`,"red, shoe",`:    {"red, shoe"},
		`"a \"b\" c"`:      {`a "b" c`},
		`say"hi there"now`: {`say"hi there"now`},
		"":                 nil,
	} {
		if got := searchTerms(search); !slices.Equal(got, want) {
			t.Errorf("searchTerms(%q) = %q; want %q", search, got, want)
		}
	}
}

func TestOrderingFilter(t *testing.T) {
	fx := newFilterFixture(t, Settings{})
	byStock := []string{"Sale: 50% Off", "Red Hat", "Red Shoe", "500 Sign", "Shoe Rack", "Blue Shoe"}
	byTitle := []string{"500 Sign", "Blue Shoe", "Red Hat", "Red Shoe", "Sale: 50% Off", "Shoe Rack"}
	for target, want := range map[string][]string{
		"/api/filtered/?ordering=-price,title": {"Shoe Rack", "Red Shoe", "Blue Shoe", "Red Hat", "500 Sign", "Sale: 50% Off"},
		"/api/filtered/?ordering=price":        {"Sale: 50% Off", "500 Sign", "Red Hat", "Blue Shoe", "Red Shoe", "Shoe Rack"},
		"/api/filtered/?ordering=+-title":      {"Shoe Rack", "Sale: 50% Off", "Red Shoe", "Red Hat", "Blue Shoe", "500 Sign"},
		"/api/filtered/?ordering=secret":       byStock, // the viewset's ordering tag
		"/api/filtered/?ordering=body,secret":  byStock, // body isn't in ordering_fields
		"/api/filtered/?ordering=--price":      byStock,
		"/api/filtered/":                       byStock,
		"/api/meta-ordered/?ordering=secret":   byTitle, // no ordering tag: the model's Meta ordering
		"/api/tags/?ordering=secret":           {"zinc", "amber", "moss"},
		"/api/tags/?ordering=-name":            {"zinc", "moss", "amber"},
		// No ordering_fields: the serializer's readable fields, not the write-only stock.
		"/api/default-ordering-fields/?ordering=-title": {"Shoe Rack", "Sale: 50% Off", "Red Shoe", "Red Hat", "Blue Shoe", "500 Sign"},
		"/api/default-ordering-fields/?ordering=stock":  byTitle,
		// A hand-written serializer: no client-chosen field, so ?ordering= gives the tag's order.
		"/api/custom-ordering/?ordering=title":         {"Shoe Rack", "Red Shoe", "Blue Shoe", "Red Hat", "500 Sign", "Sale: 50% Off"},
		"/api/custom-ordering/?ordering=-stock":        {"Shoe Rack", "Red Shoe", "Blue Shoe", "Red Hat", "500 Sign", "Sale: 50% Off"},
		"/api/default-ordering-fields/?ordering=price": {"Sale: 50% Off", "500 Sign", "Red Hat", "Blue Shoe", "Red Shoe", "Shoe Rack"},
	} {
		if got := fx.names(t, target); !slices.Equal(got, want) {
			t.Errorf("%s = %q; want %q", target, got, want)
		}
	}
}

func TestOrderingTagAndBackendChoice(t *testing.T) {
	fx := newFilterFixture(t, Settings{DefaultFilterBackends: []FilterBackend{DjangoFilterBackend{}}})
	byPrice := []string{"Shoe Rack", "Red Shoe", "Blue Shoe", "Red Hat", "500 Sign", "Sale: 50% Off"}
	for target, want := range map[string][]string{
		// The ordering tag orders a list without OrderingFilter.
		"/api/search-only/": byPrice,
		// Only SearchFilter runs, reading ?q=, so in_stock is ignored.
		"/api/search-only/?in_stock=false":      byPrice,
		"/api/search-only/?q=shoe":              {"Shoe Rack", "Red Shoe", "Blue Shoe"},
		"/api/search-only/?search=shoe":         byPrice,
		"/api/user-ordered/":                    {"500 Sign", "Blue Shoe", "Red Hat", "Red Shoe", "Sale: 50% Off", "Shoe Rack"},
		"/api/default-backends/?in_stock=false": {"500 Sign", "Blue Shoe"},
		"/api/default-backends/?search=shoe":    {"500 Sign", "Blue Shoe", "Red Hat", "Red Shoe", "Sale: 50% Off", "Shoe Rack"},
	} {
		if got := fx.names(t, target); !slices.Equal(got, want) {
			t.Errorf("%s = %q; want %q", target, got, want)
		}
	}
}

func TestFiltersWithPagination(t *testing.T) {
	fx := newFilterFixture(t, Settings{DefaultPaginationClass: PageNumberPagination{PageSize: 2}})
	p := getPage(t, fx.h, "/api/filtered/?in_stock=true&search=red&ordering=price")
	base := "http://example.com/api/filtered/"
	checkPage(t, "filtered page 1", p, 3, base+"?in_stock=true&ordering=price&page=2&search=red", "null", 2)
	var titles []string
	for _, raw := range p.Results {
		var row struct{ Title string }
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		titles = append(titles, row.Title)
	}
	if !slices.Equal(titles, []string{"Red Hat", "Red Shoe"}) {
		t.Errorf("page 1 = %q; want Red Hat, Red Shoe", titles)
	}
	p = getPage(t, fx.h, "/api/filtered/?in_stock=true&search=red&ordering=price&page=2")
	checkPage(t, "filtered page 2", p, 3, "null", base+"?in_stock=true&ordering=price&search=red", 1)
}

type notABackend struct {
	ModelViewSet[Product]
	FilterBackends struct {
		SearchFilter
		Tag
	}
}

type pointerBackend struct {
	ModelViewSet[Product]
	FilterBackends struct{ *SearchFilter }
}

type listBackends struct {
	ModelViewSet[Product]
	FilterBackends []FilterBackend
}

type misspelledBackend struct {
	ModelViewSet[Product]
	FilterBackends struct {
		SearchFilter `search_parm:"q"`
	}
}

func TestFilterBackendProblems(t *testing.T) {
	got := handlerError(t, func(r *Router) {
		r.Register("not", &notABackend{})
		r.Register("pointer", &pointerBackend{})
		r.Register("list", &listBackends{})
		r.Register("misspelled", &misspelledBackend{})
	})
	for _, want := range []string{
		"notABackend.FilterBackends.Tag: Tag is not a filter backend; use rest.DjangoFilterBackend, rest.SearchFilter or rest.OrderingFilter, or implement rest.FilterBackend",
		"pointerBackend.FilterBackends.SearchFilter: is a pointer, *SearchFilter; embed the backend itself",
		"listBackends.FilterBackends: must be a struct of embedded filter backends, such as struct{ rest.DjangoFilterBackend; rest.SearchFilter }",
		`misspelledBackend.FilterBackends.SearchFilter: SearchFilter has no attribute "search_parm"; did you mean search_param?`,
	} {
		if !strings.Contains(got, "  "+want+"\n") && !strings.HasSuffix(got, "  "+want) {
			t.Errorf("Handler's error lacks\n  %s\ngot:\n%s", want, got)
		}
	}
}
