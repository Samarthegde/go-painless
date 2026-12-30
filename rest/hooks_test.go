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

func (v *inStockViewSet) GetQueryset(c *Context) *painless.QuerySet[Product] {
	return v.ModelViewSet.GetQueryset(c).Filter("in_stock", true)
}

// listSerializerViewSet serializes lists with fewer fields.
type listSerializerViewSet struct{ ModelViewSet[Product] }

func (v *listSerializerViewSet) GetSerializer(c *Context) any {
	if c.Action == "list" {
		return &productFieldsSerializer{}
	}
	return v.ModelViewSet.GetSerializer(c)
}

// slugOnCreate sets a field, then saves with super().perform_create, and
// records whether it ran in the request's transaction. Its hooks use value
// receivers.
type slugOnCreate struct {
	ModelViewSet[Product]
	inTx chan bool
}

func (v slugOnCreate) PerformCreate(c *Context, p *Product) error {
	_, isTx := c.DB.(pgx.Tx)
	v.inTx <- isTx
	p.Slug = "made-by-hook"
	return v.ModelViewSet.PerformCreate(c, p)
}

// notYours refuses every delete.
type notYours struct{ ModelViewSet[Product] }

func (*notYours) PerformDestroy(*Context, *Product) error {
	return APIError{Status: http.StatusForbidden, Detail: "Not yours."}
}

// checkedObject changes the object super().get_object() returns.
type checkedObject struct{ ModelViewSet[Product] }

func (v *checkedObject) GetObject(c *Context) (*Product, error) {
	p, err := v.ModelViewSet.GetObject(c)
	if err != nil {
		return nil, err
	}
	p.Title += " (checked)"
	return p, nil
}

// hookSerializer has Validate<Field> hooks on pointer and value receivers
// and a Validate hook.
type hookSerializer struct{ ModelSerializer[Product] }

func (*hookSerializer) ValidateTitle(c *Context, title string) (string, error) {
	switch {
	case title == "boom":
		return "", errors.New("pq: lost connection")
	case title == strings.ToUpper(title):
		return "", ValidationError("No shouting.")
	}
	return title + " (checked)", nil
}

func (hookSerializer) ValidateStock(c *Context, stock int) (int, error) {
	if stock > 100 {
		return 0, errors.Join(FieldError("stock", "Too many."), FieldError("in_stock", "Check this too."))
	}
	return stock * 2, nil
}

func (hookSerializer) ValidateTags(c *Context, ids []int64) ([]int64, error) {
	return slices.DeleteFunc(ids, func(id int64) bool { return id%2 == 0 }), nil
}

func (hookSerializer) ValidateCategory(c *Context, category painless.ForeignKey[Category]) (painless.ForeignKey[Category], error) {
	return category, nil
}

func (hookSerializer) ValidatePublishedAt(c *Context, at *Product) (*Product, error) {
	return at, nil
}

func (*hookSerializer) Validate(c *Context, p *Product) error {
	switch {
	case p.Stock == 0:
		return ValidationError("Sold out.")
	case p.Price > 0 && p.Price < 1:
		return FieldError("price", "Too low.")
	}
	return nil
}

type hookViewSet struct{ ModelViewSet[Product] }

func (*hookViewSet) Meta() Meta { return Meta{Serializer: &validatingSerializer{}} }

// validatingSerializer is hookSerializer without its mistyped
// ValidatePublishedAt.
type validatingSerializer struct{ ModelSerializer[Product] }

func (*validatingSerializer) ValidateTitle(c *Context, title string) (string, error) {
	return (&hookSerializer{}).ValidateTitle(c, title)
}

func (validatingSerializer) ValidateStock(c *Context, stock int) (int, error) {
	return hookSerializer{}.ValidateStock(c, stock)
}

func (validatingSerializer) ValidateTags(c *Context, ids []int64) ([]int64, error) {
	return hookSerializer{}.ValidateTags(c, ids)
}

func (validatingSerializer) ValidateCategory(c *Context, category painless.ForeignKey[Category]) (painless.ForeignKey[Category], error) {
	if category.ID == 0 {
		return category, ValidationError("Pick one.")
	}
	return category, nil
}

func (*validatingSerializer) Validate(c *Context, p *Product) error {
	return (&hookSerializer{}).Validate(c, p)
}

// hookFixture registers viewset at products on a fresh database, with
// products Desk Lamp (in stock) and Floor Lamp (not).
func hookFixture(t *testing.T, viewset any) (*fixture, int64, int64) {
	t.Helper()
	fx := newFixture(t)
	r := NewRouter(Settings{DB: fx.db, Prefix: "/api"})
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
		t.Error("c.DB in PerformCreate is not the request's transaction")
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
