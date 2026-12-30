package rest

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// echoViewSet's actions report what the Request holds.
type echoViewSet struct {
	ModelViewSet[Product]

	_ Action `action:"Echo" detail:"true" methods:"post"`
	_ Action `action:"Decode" methods:"post"`
	_ Action `action:"Rename" detail:"true" methods:"post"`
	_ Action `action:"Misuse" methods:"post"`
}

func (*echoViewSet) Echo(r *Request) Response {
	return Response{Data: map[string]any{
		"data": r.Data, "query": r.QueryParams["q"], "action": r.Action, "kwargs": r.Kwargs, "method": r.Method,
	}}
}

// echoInput is a struct of the user's own for Decode.
type echoInput struct {
	Name  string   `json:"name"`
	Price float64  `json:"price"`
	Tags  []int64  `json:"tags"`
	Note  *string  `json:"note"`
	Size  *float64 `json:"size"`
}

func (*echoViewSet) Decode(r *Request) Response {
	in := echoInput{Name: "unchanged"}
	r.Decode(&in)
	return Response{Data: in}
}

// Rename saves the product under the title the body sends, outside the
// built-in actions' unique checks.
func (v *echoViewSet) Rename(r *Request) Response {
	p := v.GetObject(r)
	var in struct {
		Title string `json:"title"`
	}
	r.Decode(&in)
	p.Title = in.Title
	Save(r, p)
	return Response{Data: map[string]string{"title": p.Title}}
}

// Misuse passes Decode a value it can't fill, a mistake in the program.
func (*echoViewSet) Misuse(r *Request) Response {
	var in echoInput
	r.Decode(in)
	return Response{}
}

// taggingCreate saves a tag on r.DB from a helper, then raises from another
// helper, so the transaction must undo the tag as well as the product.
type taggingCreate struct{ ModelViewSet[Product] }

func (v *taggingCreate) PerformCreate(r *Request, p *Product) {
	v.ModelViewSet.PerformCreate(r, p)
	saveTag(r, "made-in-hook")
	if p.Stock > 3 {
		tooMany(p.Stock)
	}
}

func saveTag(r *Request, name string) { Save(r, &Tag{Name: name}) }

func tooMany(n int) { Raise(FieldError("stock", fmt.Sprintf("%d is too many.", n))) }

// categoryActions deletes with rest.Delete from an action.
type categoryActions struct {
	ModelViewSet[Category]
	_ Action `action:"Remove" detail:"true" methods:"post"`
}

func (v *categoryActions) Remove(r *Request) Response {
	Delete(r, v.GetObject(r))
	return Response{Status: http.StatusNoContent}
}

func raiseFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	fx := newFixture(t)
	log, logged := testLogger()
	r := NewRouter(Settings{DB: fx.db, Prefix: "/api", Logger: log})
	r.Register("products", &echoViewSet{})
	r.Register("tagging", &taggingCreate{})
	r.Register("categories", &categoryActions{})
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	fx.h = h
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("log:\n%s", logged)
		}
	})
	id := newProduct(t, fx.db, "Desk Lamp", fx.lamps).ID
	return fx, fmt.Sprint(id)
}

func TestRequestFields(t *testing.T) {
	fx, id := raiseFixture(t)
	expect(t, fx.do("POST", "/api/products/"+id+"/echo/?q=red&q=blue", `{"name": "Lamp", "price": 12.50, "tags": [1, 2]}`), 200,
		`{"data": {"name": "Lamp", "price": 12.50, "tags": [1, 2]}, "query": ["red", "blue"], "action": "echo",
		  "kwargs": {"id": "`+id+`"}, "method": "POST"}`)
	expect(t, fx.do("POST", "/api/products/"+id+"/echo/", ""), 200,
		`{"data": null, "query": null, "action": "echo", "kwargs": {"id": "`+id+`"}, "method": "POST"}`)
}

func TestDecode(t *testing.T) {
	fx, _ := raiseFixture(t)
	expect(t, fx.do("POST", "/api/products/decode/", `{"name": "Lamp", "price": "x", "tags": [3]}`), 400,
		`{"detail": "JSON parse error - json: cannot unmarshal string into Go struct field echoInput.price of type float64"}`)
	expect(t, fx.do("POST", "/api/products/decode/", `{"name": "Lamp", "price": 1.5, "tags": [3], "note": null, "colour": "red"}`), 200,
		`{"name": "Lamp", "price": 1.5, "tags": [3], "note": null, "size": null}`)
	expect(t, fx.do("POST", "/api/products/decode/", ""), 200,
		`{"name": "unchanged", "price": 0, "tags": null, "note": null, "size": null}`)
	expect(t, fx.do("POST", "/api/products/misuse/", `{"name": "Lamp"}`), 500, `{"detail": "A server error occurred."}`)
}

func TestUnreadableBody(t *testing.T) {
	fx, id := raiseFixture(t)
	product := "/api/products/" + id + "/"
	// Actions that read the body refuse it, before an extra action runs.
	expect(t, fx.do("POST", "/api/products/"+id+"/echo/", `{"name":`), 400,
		`{"detail": "JSON parse error - unexpected end of JSON input"}`)
	expect(t, fx.do("POST", "/api/products/", `{"title":`), 400,
		`{"detail": "JSON parse error - unexpected end of JSON input"}`)
	expect(t, fx.do("PATCH", product, `{"title":`), 400,
		`{"detail": "JSON parse error - unexpected end of JSON input"}`)
	// As in DRF, update looks the object up before it reads the body, and
	// list, retrieve and destroy never read it.
	expect(t, fx.do("PATCH", "/api/products/999/", `{"title":`), 404, `{"detail": "No Product matches the given query."}`)
	if rec := fx.do("GET", "/api/products/", `{"title":`); rec.Code != 200 {
		t.Errorf("list with a malformed body: %d %s; want 200", rec.Code, rec.Body)
	}
	if rec := fx.do("GET", product, `{"title":`); rec.Code != 200 {
		t.Errorf("retrieve with a malformed body: %d %s; want 200", rec.Code, rec.Body)
	}
	if rec := fx.do("DELETE", product, `{"title":`); rec.Code != 204 {
		t.Errorf("destroy with a malformed body: %d %s; want 204", rec.Code, rec.Body)
	}
}

func TestRaiseInsideTheTransaction(t *testing.T) {
	fx, _ := raiseFixture(t)
	tagsBefore := count(t, fx.db, "shop_tag")
	expect(t, fx.do("POST", "/api/tagging/", `{"title": "Stool", "stock": 5, "in_stock": true, "category": $lamps, "tags": [$red]}`),
		400, `{"stock": ["5 is too many."]}`)
	if n := count(t, fx.db, "shop_product"); n != 1 {
		t.Errorf("%d products; want only the fixture's, the raise rolling back the save", n)
	}
	if n := count(t, fx.db, "shop_tag"); n != tagsBefore {
		t.Errorf("%d tags; want %d, the tag saved on r.DB rolled back", n, tagsBefore)
	}
	if n := count(t, fx.db, "shop_product_tags"); n != 0 {
		t.Errorf("%d tag links; want none", n)
	}
	if rec := fx.do("POST", "/api/tagging/", `{"title": "Stool", "stock": 1, "in_stock": true, "category": $lamps}`); rec.Code != 201 {
		t.Errorf("POST: %d %s; want 201", rec.Code, rec.Body)
	}
	if n := count(t, fx.db, "shop_tag"); n != tagsBefore+1 {
		t.Errorf("%d tags; want the hook's tag committed with the product", n)
	}
}

func TestSaveAndDeleteFromActions(t *testing.T) {
	fx, id := raiseFixture(t)
	newProduct(t, fx.db, "Floor Lamp", fx.lamps)
	// A unique violation Postgres catches is the 400 of the unique checks,
	// and a protected row is 409, in actions as in the built-in writes.
	expect(t, fx.do("POST", "/api/products/"+id+"/rename/", `{"title": "Floor Lamp"}`), 400,
		`{"title": ["product with this title already exists."]}`)
	expect(t, fx.do("POST", "/api/products/"+id+"/rename/", `{"title": "Lamp"}`), 200, `{"title": "Lamp"}`)
	expect(t, fx.do("POST", "/api/categories/$lamps/remove/", ""), 409,
		`{"detail": "Cannot delete: other objects still refer to it."}`)
	if rec := fx.do("POST", "/api/categories/$chairs/remove/", ""); rec.Code != 204 {
		t.Errorf("remove chairs: %d %s; want 204", rec.Code, rec.Body)
	}
	if n := count(t, fx.db, "shop_category"); n != 1 {
		t.Errorf("%d categories; want only lamps left", n)
	}
}

func TestMustAndCheck(t *testing.T) {
	if got := Must(5, nil); got != 5 {
		t.Errorf("Must(5, nil) = %d; want 5", got)
	}
	if err := catch(func() { Check(nil) }); err != nil {
		t.Errorf("Check(nil) raised %v; want nothing", err)
	}
	boom := errors.New("boom")
	if err := catch(func() { Must(5, boom) }); err != boom {
		t.Errorf("Must(5, err) raised %v; want err", err)
	}
	if err := catch(func() { Check(boom) }); err != boom {
		t.Errorf("Check(err) raised %v; want err", err)
	}
	err := catch(func() { Raise(nil) })
	if err == nil || !strings.Contains(err.Error(), "rest.Raise was called with a nil error") {
		t.Errorf("Raise(nil) raised %v; want an error saying so", err)
	}
	if _, _, client := clientResponse(err); client {
		t.Error("Raise(nil) is a client error; want a server error")
	}
}

func TestCatchLetsOtherPanicsThrough(t *testing.T) {
	defer func() {
		if p := recover(); p != "plain" {
			t.Errorf("recovered %v; want the plain panic", p)
		}
	}()
	err := catch(func() { panic("plain") })
	t.Errorf("catch returned %v; want the panic to go on", err)
}

func TestRaisedOutsideARequest(t *testing.T) {
	var p any
	func() {
		defer func() { p = recover() }()
		Raise(NotFound())
	}()
	err, ok := p.(error)
	if !ok || err.Error() != "painless: raised outside a request: painless: 404 Not found." {
		t.Errorf("panic value %v; want an error naming the raise", p)
	}
}
