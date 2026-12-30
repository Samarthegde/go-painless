package rest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	painless "github.com/Samarthegde/go-painless"
)

// actionViewSet has a detail action and list actions, looked up by slug.
type actionViewSet struct{ ModelViewSet[Product] }

func (v *actionViewSet) Meta() Meta {
	return Meta{
		LookupField: "slug",
		Actions: []Action{
			{Name: "publish", Detail: true, Methods: []string{"post"}, Handler: v.Publish},
			{Name: "featured", Handler: v.Featured},
			{Name: "queue", Methods: []string{"POST"}, Handler: v.Queue},
			{Name: "fail", Handler: v.Fail},
		},
	}
}

// Publish puts the product in stock and reports what it saw.
func (v *actionViewSet) Publish(c *Context) (any, error) {
	p, err := v.GetObject(c)
	if err != nil {
		return nil, err
	}
	p.InStock = true
	if err := painless.Save(c.Request.Context(), c.DB, p); err != nil {
		return nil, err
	}
	return map[string]any{"status": "published", "title": p.Title, "action": c.Action, "lookup": c.Lookup}, nil
}

// Featured lists the titles of products in stock, with 202 and a header.
func (v *actionViewSet) Featured(c *Context) (any, error) {
	products, err := v.GetQueryset(c).Filter("in_stock", true).All(c.Request.Context())
	if err != nil {
		return nil, err
	}
	titles := []string{}
	for _, p := range products {
		titles = append(titles, p.Title)
	}
	return Response{Status: http.StatusAccepted, Data: titles, Headers: http.Header{"X-Featured": {"yes"}}}, nil
}

// Queue answers with no body.
func (*actionViewSet) Queue(c *Context) (any, error) {
	return &Response{Status: http.StatusAccepted}, nil
}

// Fail returns the error the "error" query parameter names.
func (*actionViewSet) Fail(c *Context) (any, error) {
	switch c.Request.URL.Query().Get("error") {
	case "validation":
		return nil, FieldError("slug", "Bad slug.")
	case "api":
		return nil, APIError{Status: http.StatusTeapot, Detail: "Short and stout."}
	case "panic":
		panic("boom")
	default:
		return nil, errors.New("pq: syntax error at or near \"DROP\"")
	}
}

// checkedActionViewSet overrides GetObject, which its action uses.
type checkedActionViewSet struct{ ModelViewSet[Product] }

func (v *checkedActionViewSet) Meta() Meta {
	return Meta{Actions: []Action{{Name: "peek", Detail: true, Handler: v.Peek}}}
}

func (v *checkedActionViewSet) GetObject(c *Context) (*Product, error) {
	p, err := v.ModelViewSet.GetObject(c)
	if err != nil {
		return nil, err
	}
	p.Title = "seen by GetObject"
	return p, nil
}

func (v *checkedActionViewSet) Peek(c *Context) (any, error) {
	p, err := v.GetObject(c)
	if err != nil {
		return nil, err
	}
	return map[string]string{"title": p.Title}, nil
}

// readOnlyActions has an action on a read-only viewset.
type readOnlyActions struct{ ReadOnlyModelViewSet[Tag] }

func (v *readOnlyActions) Meta() Meta {
	return Meta{Actions: []Action{{Name: "count", Methods: []string{"POST"}, Handler: v.Count}}}
}

func (v *readOnlyActions) Count(c *Context) (any, error) {
	n, err := v.GetQueryset(c).Count(c.Request.Context())
	return map[string]int64{"count": n}, err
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
		`{"status": "published", "title": "Desk Lamp", "action": "publish", "lookup": "desk-lamp"}`)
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
		`{"status": "published", "title": "Featured Lamp", "action": "publish", "lookup": "featured"}`)
	expect(t, fx.do("GET", "/api/products/featured/", ""), 202, `["Featured Lamp"]`)
	if rec := fx.do("GET", "/api/products/desk-lamp/", ""); rec.Code != 200 {
		t.Errorf("retrieve another slug: %d; want 200", rec.Code)
	}
}

func TestActionErrors(t *testing.T) {
	fx := actionFixture(t)
	expect(t, fx.do("GET", "/api/products/fail/?error=validation", ""), 400, `{"slug": ["Bad slug."]}`)
	expect(t, fx.do("GET", "/api/products/fail/?error=api", ""), 418, `{"detail": "Short and stout."}`)
	expect(t, fx.do("GET", "/api/products/fail/?error=panic", ""), 500, `{"detail": "A server error occurred."}`)
	expect(t, fx.do("GET", "/api/products/fail/", ""), 500, `{"detail": "A server error occurred."}`)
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

type badActions struct{ ModelViewSet[Product] }

func (v *badActions) Meta() Meta {
	ok := func(*Context) (any, error) { return nil, nil }
	return Meta{Actions: []Action{
		{Name: "publish", Handler: ok},
		{Name: "publish", Detail: true, Handler: ok},
		{Name: "list", Handler: ok},
		{Name: "a/b", Handler: ok},
		{Name: "noop"},
		{Name: "fetch", Methods: []string{"FETCH"}, Handler: ok},
	}}
}

func TestActionProblems(t *testing.T) {
	got := handlerError(t, func(r *Router) { r.Register("products", &badActions{}) })
	want := `painless: the API is misconfigured:
  badActions.Meta: action "publish": another action has the same name
  badActions.Meta: action "list": the name is ModelViewSet's own list action
  badActions.Meta: action "a/b": the name must be letters, digits, _ and -, as one URL segment
  badActions.Meta: action "noop": Handler is nil
  badActions.Meta: action "fetch": method "FETCH" is not one of GET, POST, PUT, PATCH, DELETE`
	if got != want {
		t.Errorf("error\n%s\nwant\n%s", got, want)
	}
}
