package rest

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	painless "github.com/Samarthegde/go-painless"
)

// productNamesSerializer flattens the product's category, as the user's
// serializers do with CharField(source="assets.asset_number", read_only=True).
type productNamesSerializer struct {
	ModelSerializer[Product] `fields:"__all__"`
	CategoryName             CharField    `source:"category.name" read_only:"true"`
	ParentName               CharField    `source:"category.parent.name" read_only:"true"`
	CategoryID               IntegerField `source:"category.id" read_only:"true"`
	ParentSince              DateField    `source:"category.parent.since" read_only:"true"`
	StockText                CharField    `source:"stock" read_only:"true"`
}

type productNamesViewSet struct {
	ModelViewSet[Product]
	SerializerClass productNamesSerializer
}

// declaredFixture has Lamps under Furniture, founded on 2020-05-06, and
// Orphans with no parent.
type declaredFixture struct {
	lamps, orphans, furniture *Category
}

func newDeclaredFixture(t *testing.T, db painless.DB) declaredFixture {
	t.Helper()
	since := painless.Date{Year: 2020, Month: time.May, Day: 6}
	furniture := save(t, db, &Category{Name: "Furniture", Since: &since})
	lamps := save(t, db, &Category{Name: "Lamps", Parent: painless.ForeignKey[Category]{ID: furniture.ID}})
	orphans := save(t, db, &Category{Name: "Orphans"})
	return declaredFixture{lamps: lamps, orphans: orphans, furniture: furniture}
}

func declaredHandler(t *testing.T, db painless.DB, register func(r *Router)) http.Handler {
	t.Helper()
	r := NewRouter(db, "/api", Settings{})
	register(r)
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// namesJSON is a product's output from productNamesSerializer: id, the
// declared fields, then the model's other fields, in DRF's order.
func namesJSON(p *Product, category int64, declared string) string {
	return fmt.Sprintf(`{"id":%d,%s,"title":%q,"slug":"","body":%q,"price":25,"stock":5,"in_stock":true,`+
		`"published_at":null,"display_title":null,"created_at":"2026-01-02T03:04:05Z",`+
		`"updated_at":"2026-01-02T03:04:05.000123Z","category":%d,"tags":[]}`, p.ID, declared, p.Title, p.Body, category)
}

func TestDeclaredFieldsReadThroughForeignKeys(t *testing.T) {
	db := testDB(t)
	fx := newDeclaredFixture(t, db)
	desk := newProduct(t, db, "Desk Lamp", fx.lamps.ID)
	stray := newProduct(t, db, "Stray", fx.orphans.ID)
	h := declaredHandler(t, db, func(r *Router) { r.Register("products", &productNamesViewSet{}) })

	deskJSON := namesJSON(desk, fx.lamps.ID, fmt.Sprintf(
		`"category_name":"Lamps","parent_name":"Furniture","category_id":%d,"parent_since":"2020-05-06","stock_text":"5"`, fx.lamps.ID))
	strayJSON := namesJSON(stray, fx.orphans.ID, fmt.Sprintf(
		`"category_name":"Orphans","parent_name":null,"category_id":%d,"parent_since":null,"stock_text":"5"`, fx.orphans.ID))
	if got := do(h, "GET", fmt.Sprintf("/api/products/%d/", desk.ID), "").Body.String(); got != deskJSON {
		t.Errorf("retrieve\n  %s\nwant\n  %s", got, deskJSON)
	}
	if got := do(h, "GET", fmt.Sprintf("/api/products/%d/", stray.ID), "").Body.String(); got != strayJSON {
		t.Errorf("retrieve with no parent\n  %s\nwant\n  %s", got, strayJSON)
	}
	if got, want := do(h, "GET", "/api/products/", "").Body.String(), "["+deskJSON+","+strayJSON+"]"; got != want {
		t.Errorf("list\n  %s\nwant\n  %s", got, want)
	}
}

func TestDeclaredFieldsAreIgnoredInInput(t *testing.T) {
	db := testDB(t)
	fx := newDeclaredFixture(t, db)
	h := declaredHandler(t, db, func(r *Router) { r.Register("products", &productNamesViewSet{}) })

	rec := do(h, "POST", "/api/products/", fmt.Sprintf(
		`{"title": "Desk Lamp", "stock": 5, "in_stock": true, "category": %d, "category_name": "Hacked", "stock_text": "9"}`, fx.lamps.ID))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST: %d %s", rec.Code, rec.Body)
	}
	for _, want := range []string{`"category_name":"Lamps"`, `"parent_name":"Furniture"`, `"stock_text":"5"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("POST response lacks %s: %s", want, rec.Body)
		}
	}
	var id int64
	if err := db.QueryRow(t.Context(), `SELECT id FROM shop_product`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	rec = do(h, "PATCH", fmt.Sprintf("/api/products/%d/", id), fmt.Sprintf(`{"category": %d, "category_name": "Hacked"}`, fx.orphans.ID))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"category_name":"Orphans","parent_name":null`) {
		t.Errorf("PATCH: %d %s; want the new category's name", rec.Code, rec.Body)
	}
	var names int
	if err := db.QueryRow(t.Context(), `SELECT count(*) FROM shop_category WHERE name = 'Hacked'`).Scan(&names); err != nil || names != 0 {
		t.Errorf("%d categories renamed, %v; want none", names, err)
	}
}

func TestDeclaredFieldsListWithoutQueryPerRow(t *testing.T) {
	db := testDB(t)
	fx := newDeclaredFixture(t, db)
	counted, counter := counting(t, db)
	h := declaredHandler(t, counted, func(r *Router) { r.Register("products", &productNamesViewSet{}) })
	add := func(from, to int) {
		for i := from; i < to; i++ {
			newProduct(t, db, fmt.Sprintf("Lamp %02d", i), fx.lamps.ID)
		}
	}
	list := func() int64 {
		return counter.queries(func() {
			rec := do(h, "GET", "/api/products/", "")
			if rec.Code != http.StatusOK || strings.Count(rec.Body.String(), `"parent_name":"Furniture"`) == 0 {
				t.Fatalf("list: %d %s", rec.Code, rec.Body)
			}
		})
	}
	add(0, 2)
	two := list()
	add(2, 20)
	if twenty := list(); twenty != two {
		t.Errorf("a list of 20 took %d queries and a list of 2 took %d; want the same", twenty, two)
	}

	// A retrieve reads each related row once, however many declared fields
	// read it: the product, its tags, its category and the category's
	// parent, as Django keeps product.category once it has loaded it.
	desk, err := painless.Objects[Product](db).Get(t.Context(), "title", "Lamp 00")
	if err != nil {
		t.Fatal(err)
	}
	retrieve := counter.queries(func() {
		if rec := do(h, "GET", fmt.Sprintf("/api/products/%d/", desk.ID), ""); rec.Code != http.StatusOK ||
			!strings.Contains(rec.Body.String(), `"parent_name":"Furniture"`) {
			t.Fatalf("retrieve: %d %s", rec.Code, rec.Body)
		}
	})
	if retrieve != 4 {
		t.Errorf("a retrieve with four declared fields over two related rows took %d queries; want 4", retrieve)
	}
}

// productPickSerializer names its fields, with a declared field among them,
// one without a source and one with its own JSON key.
type productPickSerializer struct {
	ModelSerializer[Product] `fields:"title,categoryName,id,stock"`
	Label                    CharField `source:"category.name" read_only:"true" name:"categoryName"`
	Stock                    CharField `read_only:"true"`
}

func TestDeclaredFieldsInAnExplicitFieldsList(t *testing.T) {
	db := testDB(t)
	fx := newDeclaredFixture(t, db)
	desk := newProduct(t, db, "Desk Lamp", fx.lamps.ID)
	got, err := painless.Objects[Product](db).Get(t.Context(), "id", desk.ID)
	if err != nil {
		t.Fatal(err)
	}
	body := representJSON(t, testRequest(db), mustPlan(t, &productPickSerializer{}), &got)
	if want := fmt.Sprintf(`{"title":"Desk Lamp","categoryName":"Lamps","id":%d,"stock":"5"}`, desk.ID); string(body) != want {
		t.Errorf("representation\n  %s\nwant\n  %s", body, want)
	}
}

// sampleStrSerializer prints fields of every type as CharField does.
type sampleStrSerializer struct {
	ModelSerializer[Sample] `fields:"id,int,double,real,flag,at,at_ptr,day,label,label_ptr"`
	Int                     CharField `read_only:"true"`
	Double                  CharField `read_only:"true"`
	Real                    CharField `read_only:"true"`
	Flag                    CharField `read_only:"true"`
	At                      CharField `read_only:"true"`
	AtPtr                   CharField `read_only:"true"`
	Day                     CharField `read_only:"true"`
	Label                   CharField `read_only:"true"`
	LabelPtr                CharField `read_only:"true"`
}

func TestCharFieldPrintsAsPythonStr(t *testing.T) {
	db := testDB(t)
	lamps := save(t, db, &Category{Name: "Lamps"})
	s := save(t, db, &Sample{
		Label: "x", Notes: "x", Int: -7, Double: 25, Real: 0.1, Flag: true,
		At:       time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		AtPtr:    ptr(time.Date(2026, 1, 2, 3, 4, 5, 123000, time.FixedZone("", 3600))),
		Day:      painless.Date{Year: 2026, Month: time.January, Day: 2},
		Category: painless.ForeignKey[Category]{ID: lamps.ID},
	})
	got, err := painless.Objects[Sample](db).Get(t.Context(), "id", s.ID)
	if err != nil {
		t.Fatal(err)
	}
	body := representJSON(t, testRequest(db), mustPlan(t, &sampleStrSerializer{}), &got)
	want := fmt.Sprintf(`{"id":%d,"int":"-7","double":"25.0","real":"0.1","flag":"True","at":"2026-01-02 03:04:05+00:00",`+
		`"at_ptr":"2026-01-02 02:04:05.000123+00:00","day":"2026-01-02","label":"x","label_ptr":null}`, s.ID)
	if string(body) != want {
		t.Errorf("representation\n  %s\nwant\n  %s", body, want)
	}
}

type declaredMistakes struct {
	ModelSerializer[Product] `fields:"__all__"`
	Misspelled               CharField    `source:"category.nmae" read_only:"true"`
	Through                  CharField    `source:"title.length" read_only:"true"`
	WrongClass               IntegerField `source:"category.name" read_only:"true"`
	Writable                 CharField    `source:"category.name"`
	Pointer                  *CharField   `source:"category.name" read_only:"true"`
	Typo                     CharField    `sourse:"category.name" read_only:"true"`
	Twin                     CharField    `source:"title" read_only:"true" name:"through"`
	Tags                     CharField    `read_only:"true"`
}

type declaredLeftOut struct {
	ModelSerializer[Product] `fields:"id,title"`
	CategoryName             CharField `source:"category.name" read_only:"true"`
}

type declaredExcluded struct {
	ModelSerializer[Product] `exclude:"category_name"`
	CategoryName             CharField `source:"category.name" read_only:"true"`
}

type mistakesViewSet struct {
	ModelViewSet[Product]
	SerializerClass declaredMistakes
}

type leftOutViewSet struct {
	ModelViewSet[Product]
	SerializerClass declaredLeftOut
}

type excludedViewSet struct {
	ModelViewSet[Product]
	SerializerClass declaredExcluded
}

func TestDeclaredFieldProblems(t *testing.T) {
	got := handlerError(t, func(r *Router) {
		r.Register("mistakes", &mistakesViewSet{})
		r.Register("left-out", &leftOutViewSet{})
		r.Register("excluded", &excludedViewSet{})
	})
	for _, want := range []string{
		`declaredMistakes.Misspelled: source "category.nmae": shop.Category has no field "nmae". Choices are: id, name, parent, since`,
		`declaredMistakes.Through: source "title.length": title is a varchar field, not a foreign key, so it can't be followed to length`,
		`declaredMistakes.WrongClass: rest.IntegerField can't show category.name, a varchar field; use rest.CharField`,
		`declaredMistakes.Writable: declared fields are read-only in this version: add read_only:"true"`,
		`declaredMistakes.Pointer: declare the field as a value, such as rest.CharField, not a pointer`,
		`declaredMistakes.Typo: unknown tag key "sourse"; did you mean source?`,
		`declaredMistakes.Twin: its JSON key "through" is also Through's`,
		`declaredMistakes.Tags: rest.CharField can't show tags, a many_to_many field`,
		`declaredLeftOut: The field 'category_name' was declared on serializer declaredLeftOut, but has not been included in the 'fields' option.`,
		`declaredExcluded: Cannot both declare the field 'category_name' and include it in the declaredExcluded 'exclude' option. Remove the field.`,
	} {
		if !strings.Contains(got, "\n  "+want+"\n") && !strings.HasSuffix(got, "\n  "+want) {
			t.Errorf("Handler's error lacks\n  %s\ngot:\n%s", want, got)
		}
	}
	if valid := handlerError(t, func(r *Router) { r.Register("products", &productNamesViewSet{}) }); valid != "" {
		t.Errorf("a valid serializer was refused: %s", valid)
	}
}
