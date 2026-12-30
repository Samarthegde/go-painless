package rest

import (
	"net/http"

	painless "github.com/Samarthegde/go-painless"
)

// Context carries one request's data to hooks and actions, like the request,
// self.action and self.kwargs of a DRF view. A viewset value serves every
// request at once, so per-request data belongs here, never on the viewset.
type Context struct {
	// Request is the HTTP request. Middleware passes values to hooks, such
	// as the signed-in user, through Request.Context().
	Request *http.Request
	// DB runs the request's queries. During a write it is the request's
	// transaction, so queries on it are committed or rolled back with the
	// write.
	DB painless.DB
	// Action is the viewset action being served: list, create, retrieve,
	// update, partial_update, destroy, or an extra action's name.
	Action string
	// Lookup is the lookup value from the URL, such as "5" in
	// /api/products/5/, or "" on routes without one.
	Lookup string

	// manyToMany holds a write's validated many-to-many ids, which
	// PerformCreate and PerformUpdate link once the object is saved.
	manyToMany []fieldValue
}
