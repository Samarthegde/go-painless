package rest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	painless "github.com/Samarthegde/go-painless"
)

// Serializers over Product with each class Meta option.

type productFieldsSerializer struct {
	ModelSerializer[Product] `fields:"title,price,category"`
}

type productExcludeSerializer struct {
	ModelSerializer[Product] `exclude:"body, slug, display_title, tags"`
}

type productOnlySerializer struct {
	ModelSerializer[Product] `fields:"__all__" read_only_fields:"in_stock" write_only_fields:"stock,body"`
}

// testRequest returns a Request for a GET request on db.
func testRequest(db painless.DB) *Request {
	return newRequest(httptest.NewRequest("GET", "http://example.com/api/", nil), db, "retrieve", map[string]string{})
}

// mustPlan returns a serializer's plan, failing the test on problems.
func mustPlan(t *testing.T, s modelSerializer) *serializerPlan {
	t.Helper()
	p, problems := planFor(s)
	if len(problems) > 0 {
		t.Fatal(problemsError(problems))
	}
	return p
}

// representJSON renders obj with the plan.
func representJSON(t *testing.T, r *Request, p *serializerPlan, obj any) []byte {
	t.Helper()
	o, err := p.represent(r, obj)
	if err != nil {
		t.Fatal(err)
	}
	body, err := renderJSON(o)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func save[T any](t *testing.T, db painless.DB, obj *T) *T {
	t.Helper()
	if err := painless.Save(context.Background(), db, obj); err != nil {
		t.Fatal(err)
	}
	return obj
}

func ptr[T any](v T) *T { return &v }

func TestRepresentEveryType(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	lamps := save(t, db, &Category{Name: "Lamps"})
	red := save(t, db, &Tag{Name: "red"})
	blue := save(t, db, &Tag{Name: "blue"})
	s := save(t, db, &Sample{
		Label: "Fish & <Chips>", Notes: "café — naïve", Big: 1 << 40, Int: -7, Medium: 2147483647, Small: -32768,
		Double: 12.5, Real: 0.1, Flag: true, At: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Day:      painless.Date{Year: 2026, Month: time.January, Day: 2},
		NotesPtr: ptr("x"), IntPtr: ptr(0), SmallPtr: ptr(int16(3)), DoublePtr: ptr(10.0), FlagPtr: ptr(false),
		AtPtr:    ptr(time.Date(2026, 1, 2, 3, 4, 5, 123000, time.UTC)),
		DayPtr:   ptr(painless.Date{Year: 987, Month: time.March, Day: 4}),
		Category: painless.ForeignKey[Category]{ID: lamps.ID},
	})
	if err := s.Tags.Set(ctx, db, blue.ID, red.ID); err != nil {
		t.Fatal(err)
	}
	got, err := painless.Objects[Sample](db).PrefetchRelated("tags").Get(ctx, "id", s.ID)
	if err != nil {
		t.Fatal(err)
	}
	body := representJSON(t, testRequest(db), mustPlan(t, &ModelSerializer[Sample]{}), &got)
	want := fmt.Sprintf(`{"id":%d,"label":"Fish & <Chips>","notes":"café — naïve","big":1099511627776,"int":-7,`+
		`"medium":2147483647,"small":-32768,"double":12.5,"real":0.1,"flag":true,"at":"2026-01-02T03:04:05Z",`+
		`"day":"2026-01-02","label_ptr":null,"notes_ptr":"x","big_ptr":null,"int_ptr":0,"medium_ptr":null,"small_ptr":3,`+
		`"double_ptr":10,"real_ptr":null,"flag_ptr":false,"at_ptr":"2026-01-02T03:04:05.000123Z",`+
		`"day_ptr":"0987-03-04","category":%d,"parent":null,"tags":[%d,%d]}`, s.ID, lamps.ID, red.ID, blue.ID)
	if string(body) != want {
		t.Errorf("representation\n  %s\nwant (in DRF's key order)\n  %s", body, want)
	}
}

// newProduct saves a product in category with the given tags, and fixed
// created_at and updated_at times.
func newProduct(t *testing.T, db painless.DB, title string, category int64, tags ...int64) *Product {
	t.Helper()
	ctx := context.Background()
	p := save(t, db, &Product{
		Title: title, Body: "about " + title, Price: 25, Stock: 5, InStock: true,
		Category: painless.ForeignKey[Category]{ID: category},
	})
	if len(tags) > 0 {
		if err := p.Tags.Set(ctx, db, tags...); err != nil {
			t.Fatal(err)
		}
	}
	_, err := db.Exec(ctx, `UPDATE shop_product SET created_at = '2026-01-02 03:04:05+00',
		updated_at = '2026-01-02 03:04:05.000123+00' WHERE id = $1`, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRepresentMetaOptions(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	lamps := save(t, db, &Category{Name: "Lamps"})
	red := save(t, db, &Tag{Name: "red"})
	p := newProduct(t, db, "Desk Lamp", lamps.ID, red.ID)
	got, err := painless.Objects[Product](db).PrefetchRelated("tags").Get(ctx, "id", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	r := testRequest(db)
	tests := []struct {
		name string
		s    modelSerializer
		want string
	}{
		{"all fields", &ModelSerializer[Product]{}, `{"id":%[1]d,"title":"Desk Lamp","slug":"","body":"about Desk Lamp",` +
			`"price":25,"stock":5,"in_stock":true,"published_at":null,"display_title":null,` +
			`"created_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-02T03:04:05.000123Z","category":%[2]d,"tags":[%[3]d]}`},
		{"Fields", &productFieldsSerializer{}, `{"title":"Desk Lamp","price":25,"category":%[2]d}`},
		{"Exclude", &productExcludeSerializer{}, `{"id":%[1]d,"title":"Desk Lamp","price":25,"stock":5,"in_stock":true,"published_at":null,` +
			`"created_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-02T03:04:05.000123Z","category":%[2]d}`},
		{"ReadOnlyFields and WriteOnlyFields", &productOnlySerializer{}, `{"id":%[1]d,"title":"Desk Lamp","slug":"",` +
			`"price":25,"in_stock":true,"published_at":null,"display_title":null,` +
			`"created_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-02T03:04:05.000123Z","category":%[2]d,"tags":[%[3]d]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := representJSON(t, r, mustPlan(t, tt.s), &got)
			if want := fmt.Sprintf(tt.want, p.ID, lamps.ID, red.ID); string(body) != want {
				t.Errorf("representation\n  %s\nwant\n  %s", body, want)
			}
		})
	}
}

func TestReadOnlyAndWriteOnlyFlags(t *testing.T) {
	p := mustPlan(t, &productOnlySerializer{})
	var readOnly, writeOnly []string
	for _, f := range p.fields {
		if f.readOnly {
			readOnly = append(readOnly, f.Name)
		}
		if f.writeOnly {
			writeOnly = append(writeOnly, f.Name)
		}
	}
	if want := []string{"id", "in_stock", "created_at", "updated_at"}; !slices.Equal(readOnly, want) {
		t.Errorf("read-only fields %v; want %v (id and auto_now(_add) are never written)", readOnly, want)
	}
	if want := []string{"body", "stock"}; !slices.Equal(writeOnly, want) {
		t.Errorf("write-only fields %v; want %v", writeOnly, want)
	}
}

func TestListOverHTTPWithoutQueryPerRow(t *testing.T) {
	db := testDB(t)
	lamps := save(t, db, &Category{Name: "Lamps"})
	red := save(t, db, &Tag{Name: "red"})
	blue := save(t, db, &Tag{Name: "blue"})
	counted, counter := counting(t, db)
	h := apiHandler(t, counted, nil)
	add := func(from, to int) {
		for i := from; i < to; i++ {
			newProduct(t, db, fmt.Sprintf("Lamp %02d", i), lamps.ID, red.ID, blue.ID)
		}
	}
	list := func(n int) int64 {
		return counter.queries(func() {
			rec := do(h, "GET", "/api/products/", "")
			if rec.Code != http.StatusOK || strings.Count(rec.Body.String(), fmt.Sprintf(`"tags":[%d,%d]`, red.ID, blue.ID)) != n {
				t.Fatalf("list of %d: %d %.200s", n, rec.Code, rec.Body)
			}
		})
	}
	add(0, 2)
	two := list(2)
	add(2, 20)
	if twenty := list(20); twenty != two {
		t.Errorf("GET /api/products/ with 20 products took %d queries and with 2 took %d; want the same", twenty, two)
	}
}

func TestListLoadsManyToManyWithoutQueryPerRow(t *testing.T) {
	db := testDB(t)
	lamps := save(t, db, &Category{Name: "Lamps"})
	red := save(t, db, &Tag{Name: "red"})
	blue := save(t, db, &Tag{Name: "blue"})
	for i := range 20 {
		newProduct(t, db, fmt.Sprintf("Lamp %02d", i), lamps.ID, red.ID, blue.ID)
	}
	counted, counter := counting(t, db)
	r := testRequest(counted)
	plan := mustPlan(t, &ModelSerializer[Product]{})
	list := func(n int) {
		qs := painless.Objects[Product](counted).PrefetchRelated(plan.manyToManyOutput()...).Limit(n)
		products, err := qs.All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for i := range products {
			body := representJSON(t, r, plan, &products[i])
			if !strings.Contains(string(body), fmt.Sprintf(`"tags":[%d,%d]`, red.ID, blue.ID)) {
				t.Errorf("product %d: %s; want both tags", i, body)
			}
		}
	}
	two := counter.queries(func() { list(2) })
	twenty := counter.queries(func() { list(20) })
	if two != twenty || two != 2 {
		t.Errorf("listing 2 products sent %d statements and 20 sent %d; want 2 for both (rows, then tags)", two, twenty)
	}
}

func TestManyToManyLoadedWhenNotPrefetched(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	lamps := save(t, db, &Category{Name: "Lamps"})
	red := save(t, db, &Tag{Name: "red"})
	tagged := newProduct(t, db, "Desk Lamp", lamps.ID, red.ID)
	untagged := newProduct(t, db, "Floor Lamp", lamps.ID)
	counted, counter := counting(t, db)
	plan := mustPlan(t, &productFieldsTagsSerializer{})
	for _, tt := range []struct {
		id   int64
		want string
	}{
		{tagged.ID, fmt.Sprintf(`{"title":"Desk Lamp","tags":[%d]}`, red.ID)},
		{untagged.ID, `{"title":"Floor Lamp","tags":[]}`},
	} {
		p, err := painless.Objects[Product](db).Get(ctx, "id", tt.id)
		if err != nil {
			t.Fatal(err)
		}
		var body []byte
		if n := counter.queries(func() { body = representJSON(t, testRequest(counted), plan, &p) }); n != 1 {
			t.Errorf("representing sent %d statements; want 1, to read the tags", n)
		}
		assertJSON(t, body, tt.want)

		prefetched, err := painless.Objects[Product](db).PrefetchRelated("tags").Get(ctx, "id", tt.id)
		if err != nil {
			t.Fatal(err)
		}
		if n := counter.queries(func() { body = representJSON(t, testRequest(counted), plan, &prefetched) }); n != 0 {
			t.Errorf("representing prefetched tags sent %d statements; want 0", n)
		}
		if string(body) != tt.want {
			t.Errorf("prefetched: %s; want %s (an empty list is [], never null)", body, tt.want)
		}
	}
}

type productFieldsTagsSerializer struct {
	ModelSerializer[Product] `fields:"title,tags"`
}

type badFieldsSerializer struct {
	ModelSerializer[Product] `fields:"title,titel,title,__all__" exclude:"nope" read_only_fields:"price,colour" write_only_fields:"price,shade"`
}

func TestPlanProblems(t *testing.T) {
	_, problems := planFor(&badFieldsSerializer{})
	choices := "Choices are: body, category, created_at, display_title, id, in_stock, price, published_at, slug, stock, tags, title, updated_at"
	want := []string{
		"badFieldsSerializer: fields can't combine __all__ with field names",
		"badFieldsSerializer: Cannot set both 'fields' and 'exclude' options on serializer badFieldsSerializer.",
		`badFieldsSerializer: fields has "titel", which is not a field of shop.Product. ` + choices,
		`badFieldsSerializer: fields lists "title" twice`,
		`badFieldsSerializer: exclude has "nope", which is not a field of shop.Product. ` + choices,
		`badFieldsSerializer: read_only_fields has "colour", which is not a field of shop.Product. ` + choices,
		`badFieldsSerializer: write_only_fields has "shade", which is not a field of shop.Product. ` + choices,
		`badFieldsSerializer: "price" can't be in both read_only_fields and write_only_fields`,
	}
	var got []string
	for _, p := range problems {
		got = append(got, p.String())
	}
	if !slices.Equal(got, want) {
		t.Errorf("problems\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestPlanIsCachedPerType(t *testing.T) {
	a := mustPlan(t, &productFieldsSerializer{})
	b := mustPlan(t, &productFieldsSerializer{})
	if a != b {
		t.Error("two values of one serializer type got different plans; want the cached one")
	}
	if c := mustPlan(t, &productExcludeSerializer{}); c == a {
		t.Error("two serializer types share a plan")
	}
}

func TestFormatDateTime(t *testing.T) {
	east := time.FixedZone("UTC+2", 2*60*60)
	tests := []struct {
		in   time.Time
		want string
	}{
		{time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), "2026-01-02T03:04:05Z"},
		{time.Date(2026, 1, 2, 3, 4, 5, 123000, time.UTC), "2026-01-02T03:04:05.000123Z"},
		{time.Date(2026, 1, 2, 3, 4, 5, 500000000, time.UTC), "2026-01-02T03:04:05.500000Z"},
		{time.Date(2026, 1, 2, 5, 4, 5, 0, east), "2026-01-02T03:04:05Z"},
		{time.Date(2026, 1, 2, 3, 4, 5, 999, time.UTC), "2026-01-02T03:04:05Z"},
	}
	for _, tt := range tests {
		if got := formatDateTime(tt.in); got != tt.want {
			t.Errorf("formatDateTime(%v) = %s; want %s", tt.in, got, tt.want)
		}
	}
}
