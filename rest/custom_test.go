package rest

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// productOut is a hand-written serializer: it calls title name, and adds a
// computed display_price.
type productOut struct{}

type productOutput struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	DisplayPrice string `json:"display_price"`
}

type productInput struct {
	Name     *string  `json:"name"`
	Price    *float64 `json:"price"`
	Category *int64   `json:"category"`
}

func (productOut) ToRepresentation(r *Request, p *Product) any {
	return productOutput{ID: p.ID, Name: p.Title, DisplayPrice: fmt.Sprintf("$%.2f", p.Price)}
}

func (productOut) ToInternal(r *Request, p *Product) {
	var in productInput
	r.Decode(&in)
	partial := r.Action == "partial_update"
	var errs []error
	switch {
	case in.Name != nil && *in.Name == "boom":
		Check(errors.New("pq: deadlock detected"))
	case in.Name != nil && *in.Name == "closed":
		Raise(ValidationError("Closed for stocktaking."))
	case in.Name != nil:
		p.Title = *in.Name
	case !partial:
		errs = append(errs, FieldError("name", "This field is required."))
	}
	if in.Price != nil {
		if *in.Price < 0 {
			errs = append(errs, FieldError("price", "Must not be negative."))
		}
		p.Price = *in.Price
	}
	switch {
	case in.Category != nil:
		p.Category.ID = *in.Category
	case !partial:
		errs = append(errs, FieldError("category", "This field is required."))
	}
	p.Stock, p.InStock = 1, true
	if len(errs) > 0 {
		Raise(errors.Join(errs...))
	}
}

type customViewSet struct {
	ModelViewSet[Product]
	SerializerClass productOut
}

func TestHandWrittenSerializer(t *testing.T) {
	fx := newFixture(t)
	log, _ := testLogger()
	r := NewRouter(fx.db, "/api", Settings{Logger: log})
	r.Register("products", &customViewSet{})
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	fx.h = h

	rec := fx.do("POST", "/api/products/", `{"name": "Desk Lamp", "price": 12.5, "category": $lamps}`)
	var id int64
	if err := fx.db.QueryRow(context.Background(), "SELECT id FROM shop_product WHERE title = 'Desk Lamp'").Scan(&id); err != nil {
		t.Fatalf("POST: %d %s; the product was not stored: %v", rec.Code, rec.Body, err)
	}
	want := fmt.Sprintf(`{"id": %d, "name": "Desk Lamp", "display_price": "$12.50"}`, id)
	expect(t, rec, 201, want)
	path := fmt.Sprintf("/api/products/%d/", id)
	expect(t, fx.do("GET", path, ""), 200, want)
	expect(t, fx.do("GET", "/api/products/", ""), 200, "["+want+"]")
	expect(t, fx.do("PATCH", path, `{"price": 3}`), 200, fmt.Sprintf(`{"id": %d, "name": "Desk Lamp", "display_price": "$3.00"}`, id))

	expect(t, fx.do("POST", "/api/products/", `{"price": -1}`), 400,
		`{"name": ["This field is required."], "price": ["Must not be negative."], "category": ["This field is required."]}`)
	expect(t, fx.do("POST", "/api/products/", `[]`), 400,
		`{"non_field_errors": ["Invalid data. Expected a dictionary, but got list."]}`)
	expect(t, fx.do("POST", "/api/products/", `{"name": "boom", "category": $lamps}`), 500, `{"detail": "A server error occurred."}`)
	// A message ToInternal raises is a serializer's, under non_field_errors.
	expect(t, fx.do("POST", "/api/products/", `{"name": "closed", "category": $lamps}`), 400,
		`{"non_field_errors": ["Closed for stocktaking."]}`)
	expect(t, fx.do("POST", "/api/products/", `{"name": 5, "category": $lamps}`), 400,
		`{"detail": "JSON parse error - json: cannot unmarshal number into Go struct field productInput.name of type string"}`)
	expect(t, fx.do("POST", "/api/products/", `{"name": "Desk Lamp", "category": $lamps}`), 400,
		`{"title": ["product with this title already exists."]}`)
	if n := count(t, fx.db, "shop_product"); n != 1 {
		t.Errorf("%d products; want only the first", n)
	}
}

// pointerOut is productOut with pointer receivers.
type pointerOut struct{}

func (*pointerOut) ToRepresentation(r *Request, p *Product) any {
	return productOut{}.ToRepresentation(r, p)
}

func (*pointerOut) ToInternal(r *Request, p *Product) { productOut{}.ToInternal(r, p) }

type pointerCustomViewSet struct {
	ModelViewSet[Product]
	SerializerClass pointerOut
}

func TestHandWrittenSerializerPassesTheChecks(t *testing.T) {
	if got := handlerError(t, func(r *Router) {
		r.Register("values", &customViewSet{})
		r.Register("pointers", &pointerCustomViewSet{})
	}); got != "" {
		t.Errorf("Handler: %s; want no error", got)
	}
}
