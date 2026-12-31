package rest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	painless "github.com/Samarthegde/go-painless"
)

// inStockViewSet narrows the rows with super().get_queryset().
type inStockViewSet struct{ ModelViewSet[Product] }

func (v *inStockViewSet) GetQueryset(r *Request) QuerySet[Product] {
	return v.ModelViewSet.GetQueryset(r).Filter("in_stock", true)
}

// listSerializerViewSet serializes lists with fewer fields.
type listSerializerViewSet struct{ ModelViewSet[Product] }

func (v *listSerializerViewSet) GetSerializer(r *Request) any {
	if r.Action == "list" {
		return &productFieldsSerializer{}
	}
	return v.ModelViewSet.GetSerializer(r)
}

// slugOnCreate sets a field, then saves with super().perform_create, and
// records whether it ran in the request's transaction. Its hooks use value
// receivers.
type slugOnCreate struct {
	ModelViewSet[Product]
	inTx chan bool
}

func (v slugOnCreate) PerformCreate(r *Request, p *Product) {
	_, isTx := r.DB.(pgx.Tx)
	v.inTx <- isTx
	p.Slug = "made-by-hook"
	v.ModelViewSet.PerformCreate(r, p)
}

// notYours refuses every delete.
type notYours struct{ ModelViewSet[Product] }

func (*notYours) PerformDestroy(*Request, *Product) {
	Raise(APIError{Status: http.StatusForbidden, Detail: "Not yours."})
}

// checkedObject changes the object super().get_object() returns.
type checkedObject struct{ ModelViewSet[Product] }

func (v *checkedObject) GetObject(r *Request) *Product {
	p := v.ModelViewSet.GetObject(r)
	p.Title += " (checked)"
	return p
}

// hookSerializer has Validate<Field> hooks on pointer and value receivers
// and a Validate hook.
type hookSerializer struct{ ModelSerializer[Product] }

func (*hookSerializer) ValidateTitle(r *Request, title string) string {
	switch {
	case title == "boom":
		Check(errors.New("pq: lost connection"))
	case title == strings.ToUpper(title):
		Raise(ValidationError("No shouting."))
	}
	return title + " (checked)"
}

func (hookSerializer) ValidateStock(r *Request, stock int) int {
	if stock > 100 {
		Raise(errors.Join(FieldError("stock", "Too many."), FieldError("in_stock", "Check this too.")))
	}
	return stock * 2
}

func (hookSerializer) ValidateTags(r *Request, ids []int64) []int64 {
	return slices.DeleteFunc(ids, func(id int64) bool { return id%2 == 0 })
}

func (hookSerializer) ValidateCategory(r *Request, category painless.ForeignKey[Category]) painless.ForeignKey[Category] {
	return category
}

func (hookSerializer) ValidatePublishedAt(r *Request, at *Product) *Product {
	return at
}

func (*hookSerializer) Validate(r *Request, p *Product) {
	switch {
	case p.Stock == 0:
		Raise(ValidationError("Sold out."))
	case p.Price > 0 && p.Price < 1:
		Raise(FieldError("price", "Too low."))
	}
}

type hookViewSet struct {
	ModelViewSet[Product]
	SerializerClass validatingSerializer
}

// validatingSerializer is hookSerializer without its mistyped
// ValidatePublishedAt.
type validatingSerializer struct{ ModelSerializer[Product] }

func (*validatingSerializer) ValidateTitle(r *Request, title string) string {
	return (&hookSerializer{}).ValidateTitle(r, title)
}

func (validatingSerializer) ValidateStock(r *Request, stock int) int {
	return hookSerializer{}.ValidateStock(r, stock)
}

func (validatingSerializer) ValidateTags(r *Request, ids []int64) []int64 {
	return hookSerializer{}.ValidateTags(r, ids)
}

func (validatingSerializer) ValidateCategory(r *Request, category painless.ForeignKey[Category]) painless.ForeignKey[Category] {
	if category.ID == 0 {
		Raise(ValidationError("Pick one."))
	}
	return category
}

func (*validatingSerializer) Validate(r *Request, p *Product) {
	(&hookSerializer{}).Validate(r, p)
}

// hookFixture registers viewset at products on a fresh database, with
// products Desk Lamp (in stock) and Floor Lamp (not).
func hookFixture(t *testing.T, viewset any) (*fixture, int64, int64) {
	t.Helper()
	fx := newFixture(t)
	r := NewRouter(fx.db, "/api", Settings{})
	r.Register("products", viewset)
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	inStock := newProduct(t, fx.db, "Desk Lamp", fx.lamps)
	outOfStock := newProduct(t, fx.db, "Floor Lamp", fx.lamps)
	if _, err := fx.db.Exec(context.Background(), "UPDATE shop_product SET in_stock = false WHERE id = $1", outOfStock.ID); err != nil {
		t.Fatal(err)
	}
	fx.h = h
	return fx, inStock.ID, outOfStock.ID
}

func TestGetQuerysetOverride(t *testing.T) {
	fx, inStock, outOfStock := hookFixture(t, &inStockViewSet{})
	rec := fx.do("GET", "/api/products/", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Desk Lamp") || strings.Contains(rec.Body.String(), "Floor Lamp") {
		t.Errorf("list: %d %s; want only the product in stock", rec.Code, rec.Body)
	}
	if rec := fx.do("GET", fmt.Sprintf("/api/products/%d/", inStock), ""); rec.Code != 200 {
		t.Errorf("retrieve in stock: %d %s; want 200", rec.Code, rec.Body)
	}
	for _, method := range []string{"GET", "PATCH", "DELETE"} {
		expect(t, fx.do(method, fmt.Sprintf("/api/products/%d/", outOfStock), `{"stock": 3}`), 404,
			`{"detail": "No Product matches the given query."}`)
	}
	if n := count(t, fx.db, "shop_product"); n != 2 {
		t.Errorf("%d products; want both still there", n)
	}
}

func TestGetSerializerOverride(t *testing.T) {
	fx, inStock, _ := hookFixture(t, &listSerializerViewSet{})
	expect(t, fx.do("GET", "/api/products/", ""), 200, fx.fill(
		`[{"title": "Desk Lamp", "price": 25, "category": $lamps}, {"title": "Floor Lamp", "price": 25, "category": $lamps}]`))
	if rec := fx.do("GET", fmt.Sprintf("/api/products/%d/", inStock), ""); !strings.Contains(rec.Body.String(), `"stock":5`) {
		t.Errorf("retrieve: %s; want every field, from the default serializer", rec.Body)
	}
}

func TestPerformCreateOverride(t *testing.T) {
	inTx := make(chan bool, 1)
	fx, _, _ := hookFixture(t, &slugOnCreate{inTx: inTx})
	rec := fx.do("POST", "/api/products/", `{"title": "Stool", "stock": 1, "in_stock": true, "category": $lamps}`)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"slug":"made-by-hook"`) {
		t.Errorf("POST: %d %s; want 201 with the slug the hook set", rec.Code, rec.Body)
	}
	var slug string
	if err := fx.db.QueryRow(context.Background(), "SELECT slug FROM shop_product WHERE title = 'Stool'").Scan(&slug); err != nil || slug != "made-by-hook" {
		t.Errorf("stored slug %q, %v; want made-by-hook", slug, err)
	}
	if !<-inTx {
		t.Error("r.DB in PerformCreate is not the request's transaction")
	}
}

func TestPerformDestroyOverride(t *testing.T) {
	fx, inStock, _ := hookFixture(t, &notYours{})
	expect(t, fx.do("DELETE", fmt.Sprintf("/api/products/%d/", inStock), ""), 403, `{"detail": "Not yours."}`)
	if n := count(t, fx.db, "shop_product"); n != 2 {
		t.Errorf("%d products; want the row still there", n)
	}
}

func TestGetObjectOverride(t *testing.T) {
	fx, inStock, _ := hookFixture(t, &checkedObject{})
	path := fmt.Sprintf("/api/products/%d/", inStock)
	if rec := fx.do("GET", path, ""); !strings.Contains(rec.Body.String(), `"title":"Desk Lamp (checked)"`) {
		t.Errorf("retrieve: %s; want the title GetObject changed", rec.Body)
	}
	if rec := fx.do("PATCH", path, `{"stock": 2}`); !strings.Contains(rec.Body.String(), `"title":"Desk Lamp (checked)"`) {
		t.Errorf("PATCH: %s; want the object from the overridden GetObject", rec.Body)
	}
}

func TestSerializerValidateHooks(t *testing.T) {
	fx, inStock, _ := hookFixture(t, &hookViewSet{})
	valid := `"stock": 3, "in_stock": true, "category": $lamps`
	tests := []struct {
		name   string
		body   string
		status int
		want   string
	}{
		{"field hook error", `{"title": "LAMP", ` + valid + `}`, 400, `{"title": ["No shouting."]}`},
		{"field hook naming fields", `{"title": "Lamp", "stock": 500, "in_stock": true, "category": $lamps}`, 400,
			`{"stock": ["Too many."], "in_stock": ["Check this too."]}`},
		{"field hook with other field errors", `{"title": "LAMP", "stock": 3, "in_stock": "maybe", "category": $lamps}`, 400,
			`{"title": ["No shouting."], "in_stock": ["Must be a valid boolean."]}`},
		{"validate not run with field errors", `{"title": "LAMP", "stock": 0, "in_stock": true, "category": $lamps}`, 400,
			`{"title": ["No shouting."]}`},
		{"validate", `{"title": "Lamp", "stock": 0, "in_stock": true, "category": $lamps}`, 400,
			`{"non_field_errors": ["Sold out."]}`},
		{"validate naming a field", `{"title": "Lamp", "price": 0.5, ` + valid + `}`, 400, `{"price": ["Too low."]}`},
		{"plain error from a hook", `{"title": "boom", ` + valid + `}`, 500, `{"detail": "A server error occurred."}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expect(t, fx.do("POST", "/api/products/", tt.body), tt.status, fx.fill(tt.want))
		})
	}
	if n := count(t, fx.db, "shop_product"); n != 2 {
		t.Errorf("%d products; want none created by the failing requests", n)
	}

	rec := fx.do("POST", "/api/products/", `{"title": "Lamp", "stock": 3, "in_stock": true, "category": $lamps, "tags": [$red, $blue]}`)
	if rec.Code != 201 {
		t.Fatalf("valid POST: %d %s", rec.Code, rec.Body)
	}
	var title string
	var stock int
	if err := fx.db.QueryRow(context.Background(), "SELECT title, stock FROM shop_product WHERE title LIKE 'Lamp%'").Scan(&title, &stock); err != nil {
		t.Fatal(err)
	}
	if title != "Lamp (checked)" || stock != 6 {
		t.Errorf("stored title %q, stock %d; want the values the hooks returned: Lamp (checked), 6", title, stock)
	}
	var odd []int64
	for _, id := range []int64{fx.red, fx.blue} {
		if id%2 != 0 {
			odd = append(odd, id)
		}
	}
	if links := count(t, fx.db, "shop_product_tags"); links != len(odd) {
		t.Errorf("%d tag links; want %d, the ids ValidateTags kept", links, len(odd))
	}

	// PATCH runs only the hooks of the fields sent, and Validate on the
	// whole object.
	path := fmt.Sprintf("/api/products/%d/", inStock)
	expect(t, fx.do("PATCH", path, `{"stock": 0}`), 400, `{"non_field_errors": ["Sold out."]}`)
	if rec := fx.do("PATCH", path, `{"price": 9}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"title":"Desk Lamp"`) {
		t.Errorf("PATCH price: %d %s; want 200 and the title untouched by ValidateTitle", rec.Code, rec.Body)
	}
}

// dateHookSerializer validates both date fields of Sample.
type dateHookSerializer struct {
	ModelSerializer[Sample] `fields:"id,label,notes,big,int,medium,small,double,real,flag,at,day,day_ptr,category"`
}

// ValidateDay moves the date a day on, so the test sees the hook's value
// stored.
func (dateHookSerializer) ValidateDay(r *Request, d painless.Date) painless.Date {
	return painless.DateOf(d.Time().AddDate(0, 0, 1))
}

func (*dateHookSerializer) ValidateDayPtr(r *Request, d *painless.Date) *painless.Date {
	if d != nil && d.Year < 2000 {
		Raise(ValidationError("Too old."))
	}
	return d
}

type dateHookViewSet struct {
	ModelViewSet[Sample]
	SerializerClass dateHookSerializer
}

func TestValidateHooksOnDateFields(t *testing.T) {
	fx := newFixture(t)
	r := NewRouter(fx.db, "/api", Settings{})
	r.Register("samples", &dateHookViewSet{})
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	body := func(dayPtr string) string {
		return fx.fill(`{"label": "x", "notes": "x", "big": 1, "int": 1, "medium": 1, "small": 1, "double": 1, "real": 1,
			"flag": true, "at": "2026-01-02T03:04:05Z", "day": "2026-01-31", "day_ptr": ` + dayPtr + `, "category": $lamps}`)
	}
	rec := do(h, "POST", "/api/samples/", body(`"2026-03-04"`))
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"day":"2026-02-01","day_ptr":"2026-03-04"`) {
		t.Errorf("POST with both dates: %d %s; want 201 with the day the hook returned", rec.Code, rec.Body)
	}
	if rec := do(h, "POST", "/api/samples/", body("null")); rec.Code != 201 || !strings.Contains(rec.Body.String(), `"day_ptr":null`) {
		t.Errorf("POST with a null day_ptr: %d %s; want 201", rec.Code, rec.Body)
	}
	expect(t, do(h, "POST", "/api/samples/", body(`"1999-12-31"`)), 400, `{"day_ptr": ["Too old."]}`)
}

// closedForCreate refuses every create from PerformCreate, outside the
// serializer.
type closedForCreate struct{ ModelViewSet[Product] }

func (*closedForCreate) PerformCreate(r *Request, p *Product) {
	Raise(ValidationError("Closed for stocktaking."))
}

func TestValidationErrorOutsideTheSerializer(t *testing.T) {
	fx, _, _ := hookFixture(t, &closedForCreate{})
	// DRF sends a ValidationError raised in a view as its list of messages.
	expect(t, fx.do("POST", "/api/products/", `{"title": "Lamp", "stock": 3, "in_stock": true, "category": $lamps}`), 400,
		`["Closed for stocktaking."]`)
	if n := count(t, fx.db, "shop_product"); n != 2 {
		t.Errorf("%d products; want only the fixture's two", n)
	}
}

// emptyErrorSerializer raises validation errors without a message.
type emptyErrorSerializer struct {
	ModelSerializer[Product] `fields:"id,title,stock,in_stock,category"`
}

func (emptyErrorSerializer) ValidateTitle(r *Request, title string) string {
	switch title {
	case "bad":
		Raise(ValidationError())
	case "blank":
		Raise(&ValidationErrors{}) // built by hand, with neither messages nor fields
	}
	return title
}

func (emptyErrorSerializer) Validate(r *Request, p *Product) {
	if p.Stock == 13 {
		Raise(ValidationError())
	}
}

type emptyErrorViewSet struct {
	ModelViewSet[Product]
	SerializerClass emptyErrorSerializer
}

func (v *emptyErrorViewSet) PerformCreate(r *Request, p *Product) {
	if p.Stock == 7 {
		Raise(&ValidationErrors{})
	}
	v.ModelViewSet.PerformCreate(r, p)
}

func TestValidationErrorWithoutMessage(t *testing.T) {
	fx, _, _ := hookFixture(t, &emptyErrorViewSet{})
	body := func(title string, stock int) string {
		return fmt.Sprintf(`{"title": %q, "stock": %d, "in_stock": true, "category": $lamps}`, title, stock)
	}
	// DRF's default detail, "Invalid input.", wherever it is raised.
	expect(t, fx.do("POST", "/api/products/", body("bad", 1)), 400, `{"title": ["Invalid input."]}`)
	expect(t, fx.do("POST", "/api/products/", body("blank", 1)), 400, `{"title": ["Invalid input."]}`)
	expect(t, fx.do("POST", "/api/products/", body("Lamp", 13)), 400, `{"non_field_errors": ["Invalid input."]}`)
	expect(t, fx.do("POST", "/api/products/", body("Lamp", 7)), 400, `["Invalid input."]`)
	if n := count(t, fx.db, "shop_product"); n != 2 {
		t.Errorf("%d products; want only the fixture's two", n)
	}
	if rec := fx.do("POST", "/api/products/", body("Lamp", 1)); rec.Code != 201 {
		t.Errorf("valid POST: %d %s", rec.Code, rec.Body)
	}
}
