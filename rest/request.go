package rest

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	painless "github.com/Samarthegde/go-painless"
)

// Request is one request to a viewset, like DRF's request together with the
// view's per-request attributes, self.action and self.kwargs. It embeds the
// *http.Request, so r.Context(), r.Header and r.URL work as usual, and
// middleware passes values to hooks, such as the signed-in user, through
// r.Context(). A viewset value serves every request at once, so per-request
// data belongs here, never on the viewset.
type Request struct {
	*http.Request
	// Data is the parsed JSON body, like DRF's request.data: a
	// map[string]any for an object, with numbers as json.Number, or nil for
	// an empty body. Decode reads it into a struct of your own. A body that
	// isn't JSON is refused with 415 or 400 where DRF reads request.data:
	// by create, by update and partial_update after GetObject, before an
	// extra action runs, and by Decode. list and retrieve never read it.
	Data any
	// QueryParams are the URL's query parameters, like DRF's
	// request.query_params.
	QueryParams url.Values
	// DB runs the request's queries. During create, update, partial_update
	// and destroy it is the request's transaction, so queries on it are
	// committed or rolled back with the write.
	DB painless.DB
	// Action is the viewset action being served: list, create, retrieve,
	// update, partial_update, destroy, or an extra action's name.
	Action string
	// Kwargs holds the URL's lookup value under the viewset's lookup field,
	// such as {"id": "5"} for /api/products/5/, like DRF's self.kwargs. It
	// is empty on list routes.
	Kwargs map[string]string

	// dataErr is why the body couldn't be read, raised when Data is needed.
	dataErr error
	// manyToMany holds a write's validated many-to-many ids, which
	// PerformCreate and PerformUpdate link once the object is saved.
	manyToMany []fieldValue
}

// newRequest returns the Request of req for action, on db, with the
// body parsed.
func newRequest(req *http.Request, db painless.DB, action string, kwargs map[string]string) *Request {
	r := &Request{Request: req, QueryParams: req.URL.Query(), DB: db, Action: action, Kwargs: kwargs}
	r.Data, r.dataErr = readData(req)
	return r
}

// data returns Data, raising the error of a body that couldn't be read.
func (r *Request) data() any {
	Check(r.dataErr)
	return r.Data
}

// Decode reads Data into v, a pointer to a struct of your own with json
// tags, as json.Unmarshal does. Keys v has no field for are ignored, as DRF
// ignores them, and an empty body leaves v unchanged. A value of the wrong
// type, such as a number for a string field, raises 400
// {"detail": "JSON parse error - ..."}.
//
//	var in struct{ Name string `json:"name"` }
//	r.Decode(&in)
func (r *Request) Decode(v any) {
	encoded, err := renderJSON(r.data())
	Check(err)
	if err := json.Unmarshal(encoded, v); err != nil {
		var invalid *json.InvalidUnmarshalError
		if errors.As(err, &invalid) {
			Raise(fmt.Errorf("painless: Request.Decode: %w", err))
		}
		Raise(parseError(err.Error()))
	}
}
