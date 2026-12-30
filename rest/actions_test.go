package rest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// actionViewSet has a detail action and list actions, looked up by slug.
type actionViewSet struct {
	ModelViewSet[Product] `lookup_field:"slug"`

	_ Action `action:"Publish" detail:"true" methods:"post"`
	_ Action `action:"Featured"`
	_ Action `action:"Queue" methods:"POST"`
	_ Action `action:"Fail"`
	_ Action `action:"MarkSold" detail:"true" methods:"post, patch"`
}

// MarkSold answers at mark_sold, its name in snake_case.
func (*actionViewSet) MarkSold(r *Request) Response {
	return Response{Data: map[string]any{"action": r.Action, "method": r.Method}}
}

// Publish puts the product in stock and reports what it saw.
func (v *actionViewSet) Publish(r *Request) Response {
	p := v.GetObject(r)
	p.InStock = true
	Save(r, p)
	return Response{Data: map[string]any{"status": "published", "title": p.Title, "action": r.Action, "kwargs": r.Kwargs}}
}

// Featured lists the titles of products in stock, with 202 and a header.
func (v *actionViewSet) Featured(r *Request) Response {
	products := Must(v.GetQueryset(r).Filter("in_stock", true).All(r.Context()))
	titles := []string{}
	for _, p := range products {
		titles = append(titles, p.Title)
	}
	return Response{Status: http.StatusAccepted, Data: titles, Headers: http.Header{"X-Featured": {"yes"}}}
}

// Queue answers with no body.
func (*actionViewSet) Queue(r *Request) Response {
	return Response{Status: http.StatusAccepted}
}

// Fail raises the error the "error" query parameter names.
func (v *actionViewSet) Fail(r *Request) Response {
	switch r.QueryParams.Get("error") {
	case "validation":
		Raise(FieldError("slug", "Bad slug."))
	case "api":
		Raise(APIError{Status: http.StatusTeapot, Detail: "Short and stout."})
	case "panic":
		panic("boom")
	case "helper":
		refuse("Bad helper.")
	case "detail":
		// GetObject on a list route is a mistake in the program.
		v.GetObject(r)
	default:
		Check(errors.New("pq: syntax error at or near \"DROP\""))
	}
	return Response{Data: "unreachable"}
}

// refuse raises a validation error from a helper the action calls.
func refuse(msg string) { Raise(ValidationError(msg)) }

// checkedActionViewSet overrides GetObject, which its action uses.
type checkedActionViewSet struct {
	ModelViewSet[Product]
	_ Action `action:"Peek" detail:"true"`
}

func (v *checkedActionViewSet) GetObject(r *Request) *Product {
	p := v.ModelViewSet.GetObject(r)
	p.Title = "seen by GetObject"
	return p
}

func (v *checkedActionViewSet) Peek(r *Request) Response {
	return Response{Data: map[string]string{"title": v.GetObject(r).Title}}
}

// readOnlyActions has an action on a read-only viewset.
type readOnlyActions struct {
	ReadOnlyModelViewSet[Tag]
	_ Action `action:"Count" methods:"post"`
}

func (v *readOnlyActions) Count(r *Request) Response {
	return Response{Data: map[string]int64{"count": Must(v.GetQueryset(r).Count(r.Context()))}}
}

func actionFixture(t *testing.T) *fixture {
	t.Helper()
	fx := newFixture(t)
	log, _ := testLogger()
	r := NewRouter(Settings{DB: fx.db, Prefix: "/api", Logger: log})
	r.Register("products", &actionViewSet{})
	r.Register("checked", &checkedActionViewSet{})
	r.Register("tags", &readOnlyActions{})
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	fx.h = h
	for _, p := range []struct{ title, slug string }{{"Desk Lamp", "desk-lamp"}, {"Featured Lamp", "featured"}} {
		saved := newProduct(t, fx.db, p.title, fx.lamps)
		if _, err := fx.db.Exec(context.Background(), "UPDATE shop_product SET slug = $1, in_stock = false WHERE id = $2", p.slug, saved.ID); err != nil {
			t.Fatal(err)
		}
	}
	return fx
}

func TestDetailAction(t *testing.T) {
	fx := actionFixture(t)
	expect(t, fx.do("POST", "/api/products/desk-lamp/publish/", ""), 200,
		`{"status": "published", "title": "Desk Lamp", "action": "publish", "kwargs": {"slug": "desk-lamp"}}`)
	var inStock bool
	if err := fx.db.QueryRow(context.Background(), "SELECT in_stock FROM shop_product WHERE slug = 'desk-lamp'").Scan(&inStock); err != nil || !inStock {
		t.Errorf("in_stock %v, %v; want the action's save stored", inStock, err)
	}
	expect(t, fx.do("POST", "/api/products/nope/publish/", ""), 404, `{"detail": "No Product matches the given query."}`)
	rec := fx.do("GET", "/api/products/desk-lamp/publish/", "")
	expect(t, rec, 405, `{"detail": "Method \"GET\" not allowed."}`)
	if rec.Header().Get("Allow") != "POST" {
		t.Errorf("Allow %q; want POST", rec.Header().Get("Allow"))
	}
	if rec := fx.do("POST", "/api/products/desk-lamp/publish", ""); rec.Code != 301 || rec.Header().Get("Location") != "/api/products/desk-lamp/publish/" {
		t.Errorf("without the slash: %d to %q; want 301 to the action", rec.Code, rec.Header().Get("Location"))
	}
}

func TestListActionAndResponse(t *testing.T) {
	fx := actionFixture(t)
	fx.do("POST", "/api/products/desk-lamp/publish/", "")
	rec := fx.do("GET", "/api/products/featured/", "")
	expect(t, rec, 202, `["Desk Lamp"]`)
	if rec.Header().Get("X-Featured") != "yes" {
		t.Errorf("X-Featured %q; want the Response's header", rec.Header().Get("X-Featured"))
	}
	if head := fx.do("HEAD", "/api/products/featured/", ""); head.Code != 202 || head.Body.Len() != 0 {
		t.Errorf("HEAD: %d with %d bytes; want 202 and no body", head.Code, head.Body.Len())
	}
	rec = fx.do("POST", "/api/products/queue/", "")
	if rec.Code != 202 || rec.Body.Len() != 0 {
		t.Errorf("Response without Data: %d %q; want 202 and no body", rec.Code, rec.Body)
	}
}

func TestActionDoesNotShadowDetailActionsOfItsSlug(t *testing.T) {
	fx := actionFixture(t)
	// The list action owns /products/featured/, as in DRF's router, where
	// list routes come first; the object whose slug is featured keeps its
	// detail actions.
	expect(t, fx.do("POST", "/api/products/featured/publish/", ""), 200,
		`{"status": "published", "title": "Featured Lamp", "action": "publish", "kwargs": {"slug": "featured"}}`)
	expect(t, fx.do("GET", "/api/products/featured/", ""), 202, `["Featured Lamp"]`)
	if rec := fx.do("GET", "/api/products/desk-lamp/", ""); rec.Code != 200 {
		t.Errorf("retrieve another slug: %d; want 200", rec.Code)
	}
}

func TestActionErrors(t *testing.T) {
	fx := newFixture(t)
	log, logged := testLogger()
	r := NewRouter(Settings{DB: fx.db, Prefix: "/api", Logger: log})
	r.Register("products", &actionViewSet{})
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	fx.h = h
	expect(t, fx.do("GET", "/api/products/fail/?error=validation", ""), 400, `{"slug": ["Bad slug."]}`)
	expect(t, fx.do("GET", "/api/products/fail/?error=api", ""), 418, `{"detail": "Short and stout."}`)
	expect(t, fx.do("GET", "/api/products/fail/?error=helper", ""), 400, `{"non_field_errors": ["Bad helper."]}`)
	if logged.Len() > 0 {
		t.Errorf("client errors were logged: %s", logged)
	}
	expect(t, fx.do("GET", "/api/products/fail/?error=panic", ""), 500, `{"detail": "A server error occurred."}`)
	expect(t, fx.do("GET", "/api/products/fail/", ""), 500, `{"detail": "A server error occurred."}`)
	expect(t, fx.do("GET", "/api/products/fail/?error=detail", ""), 500, `{"detail": "A server error occurred."}`)
	for _, want := range []string{
		"request panicked", "panic=boom",
		`syntax error at or near \"DROP\"`, "action=fail", "stack=",
		"actionViewSet.GetObject needs the URL's slug; call it from a detail route",
	} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("log %s\nwant %q", logged, want)
		}
	}
}

func TestActionUsesOverriddenGetObject(t *testing.T) {
	fx := actionFixture(t)
	var id int64
	if err := fx.db.QueryRow(context.Background(), "SELECT id FROM shop_product WHERE slug = 'desk-lamp'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	expect(t, fx.do("GET", fmt.Sprintf("/api/checked/%d/peek/", id), ""), 200, `{"title": "seen by GetObject"}`)
	if rec := fx.do("GET", fmt.Sprintf("/api/checked/%d/", id), ""); !strings.Contains(rec.Body.String(), `"title":"seen by GetObject"`) {
		t.Errorf("retrieve: %s; want the overridden GetObject's object", rec.Body)
	}
}

func TestActionOnReadOnlyViewSet(t *testing.T) {
	fx := actionFixture(t)
	expect(t, fx.do("POST", "/api/tags/count/", ""), 200, `{"count": 2}`)
	expect(t, fx.do("POST", "/api/tags/", `{"name": "green"}`), 405, `{"detail": "Method \"POST\" not allowed."}`)
}

type badActions struct {
	ModelViewSet[Product]

	_ Action `action:"Publish"`
	_ Action `action:"Publish" detail:"true"`
	_ Action `action:"List"`
	_ Action `action:"Pubish"`
	_ Action `action:"Wrong"`
	_ Action `action:"Fetch" methods:"get,FETCH"`
	_ Action `action:"Peek" detail:"maybe"`
	_ Action `detail:"true"`
	_ Action `action:"Other" detial:"true"`
}

func (*badActions) Publish(*Request) Response { return Response{} }

func (*badActions) List(*Request) Response { return Response{} }

func (*badActions) Wrong(*Request) any { return nil }

func (*badActions) Fetch(*Request) Response { return Response{} }

func (*badActions) Peek(*Request) Response { return Response{} }

func (*badActions) Other(*Request) Response { return Response{} }

func TestActionProblems(t *testing.T) {
	got := handlerError(t, func(r *Router) { r.Register("products", &badActions{}) })
	want := `painless: the API is misconfigured:
  badActions: action Publish: another action has the name publish
  badActions: action List: the name list is ModelViewSet's own list action
  badActions: action Pubish: badActions has no method Pubish; did you mean Publish?
  badActions: action Wrong: Wrong has signature func(*rest.Request) interface {}; want func(*rest.Request) rest.Response
  badActions: action Fetch: methods has "FETCH", which is not one of get, post, put, patch, delete
  badActions: action Peek: detail is "maybe"; use true or false
  badActions: a rest.Action field has no action tag naming its method, such as action:"Publish"
  badActions: unknown tag key "detial"; did you mean detail?`
	if got != want {
		t.Errorf("error\n%s\nwant\n%s", got, want)
	}
}

func TestActionNameIsSnakeCase(t *testing.T) {
	fx := actionFixture(t)
	expect(t, fx.do("POST", "/api/products/desk-lamp/mark_sold/", ""), 200, `{"action": "mark_sold", "method": "POST"}`)
	expect(t, fx.do("PATCH", "/api/products/desk-lamp/mark_sold/", ""), 200, `{"action": "mark_sold", "method": "PATCH"}`)
	rec := fx.do("GET", "/api/products/desk-lamp/mark_sold/", "")
	expect(t, rec, 405, `{"detail": "Method \"GET\" not allowed."}`)
	if rec.Header().Get("Allow") != "POST, PATCH" {
		t.Errorf("Allow %q; want POST, PATCH", rec.Header().Get("Allow"))
	}
}
