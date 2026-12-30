package rest

import (
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"regexp"
	"runtime/debug"
	"strings"

	painless "github.com/Samarthegde/go-painless"
)

// Settings configures a Router, like DRF's REST_FRAMEWORK settings.
type Settings struct {
	// DB runs the API's queries, such as the pool from painless.Connect.
	DB painless.DB
	// Prefix is the path the API is served under, such as /api. Empty
	// serves it at the root.
	Prefix string
	// NoTrailingSlash serves /api/products rather than /api/products/,
	// like DRF's DefaultRouter(trailing_slash=False). With the slash, a path
	// missing it is redirected to the one with it.
	NoTrailingSlash bool
	// Logger records server errors, whose details never reach the client.
	// Without one, slog.Default() is used.
	Logger *slog.Logger
}

// Router serves registered viewsets at DRF DefaultRouter's URLs, with an API
// root listing them:
//
//	router := rest.NewRouter(rest.Settings{DB: db, Prefix: "/api"})
//	router.Register("products", &ProductViewSet{})
//	handler, err := router.Handler()
//
// gives GET /api/ (the API root), GET and POST /api/products/ (list and
// create), and GET, PUT, PATCH and DELETE /api/products/{id}/ (retrieve,
// update, partial_update and destroy). Each write runs in one transaction.
type Router struct {
	settings Settings
	routes   []route
	problems []problem
}

type route struct {
	prefix string
	ep     endpoint
}

// NewRouter returns a Router with settings.
func NewRouter(settings Settings) *Router {
	return &Router{settings: settings}
}

// prefixPattern is what a registered prefix may be, such as products or
// shop/products.
var prefixPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+(/[A-Za-z0-9_-]+)*$`)

// apiPrefixPattern is what Settings.Prefix may be, such as /api or /api/v1.
var apiPrefixPattern = regexp.MustCompile(`^(/[A-Za-z0-9_.~-]+)*/?$`)

var viewSetType = reflect.TypeFor[viewSet]()

// Register serves viewset, a pointer to a type embedding ModelViewSet or
// ReadOnlyModelViewSet, or a Resource, at prefix, such as products.
// Options override the viewset's Meta. Mistakes in the viewset or its
// configuration are reported, all together, by Handler.
func (r *Router) Register(prefix string, viewset any, options ...Option) {
	obj := fmt.Sprintf("Register(%q)", prefix)
	report := func(format string, args ...any) {
		r.problems = append(r.problems, problem{obj, fmt.Sprintf(format, args...)})
	}
	if !prefixPattern.MatchString(prefix) {
		report("the prefix must be letters, digits, _ and -, such as products or shop/products, without slashes at either end")
		return
	}
	for _, rt := range r.routes {
		if rt.prefix == prefix {
			report("the prefix is already registered")
			return
		}
	}
	vs, ok := viewset.(viewSet)
	if !ok {
		t := reflect.TypeOf(viewset)
		switch {
		case t == nil:
			report("the viewset is nil")
		case t.Kind() != reflect.Pointer && reflect.PointerTo(t).Implements(viewSetType):
			report("pass a pointer to the viewset, such as &%s{}", typeName(t))
		default:
			report("%s is not a viewset; embed rest.ModelViewSet[T] or rest.ReadOnlyModelViewSet[T] in it", typeName(t))
		}
		return
	}
	ep, problems := vs.bind(viewset, prefix, options)
	if len(problems) > 0 {
		r.problems = append(r.problems, problems...)
		return
	}
	r.routes = append(r.routes, route{prefix: prefix, ep: ep})
}

// Handler returns the http.Handler serving the registered viewsets, or an
// error listing every configuration problem found by Register and here,
// like Django's startup checks.
func (r *Router) Handler() (http.Handler, error) {
	problems := append([]problem(nil), r.problems...)
	s := r.settings
	if s.DB == nil {
		problems = append(problems, problem{"Settings", "DB is required, such as the pool from painless.Connect"})
	}
	if !apiPrefixPattern.MatchString(s.Prefix) {
		problems = append(problems, problem{"Settings", fmt.Sprintf(
			"Prefix %q must be a path such as /api, of letters, digits, _, ., ~ and -", s.Prefix)})
	}
	if len(problems) > 0 {
		return nil, problemsError(problems)
	}
	log := s.Logger
	if log == nil {
		log = slog.Default()
	}
	h := &handler{
		settings: s,
		log:      log,
		base:     strings.TrimSuffix(s.Prefix, "/"),
		routes:   append([]route(nil), r.routes...),
		mux:      http.NewServeMux(),
	}
	if !s.NoTrailingSlash {
		h.slash = "/"
	}
	h.mux.HandleFunc(h.base+"/{$}", h.serveRoot)
	for _, rt := range h.routes {
		h.mux.HandleFunc(h.path(rt.prefix, h.slash), func(w http.ResponseWriter, req *http.Request) {
			h.serveList(w, req, rt.ep)
		})
		h.mux.HandleFunc(h.path(rt.prefix+"/{lookup}", h.slash), func(w http.ResponseWriter, req *http.Request) {
			h.serveDetail(w, req, rt.ep)
		})
		for _, a := range rt.ep.extraActions() {
			route := rt.prefix + "/" + a.Name
			if a.Detail {
				route = rt.prefix + "/{lookup}/" + a.Name
			}
			h.mux.HandleFunc(h.path(route, h.slash), func(w http.ResponseWriter, req *http.Request) {
				h.serveAction(w, req, a)
			})
		}
	}
	h.fallback = h.base + "/"
	h.mux.HandleFunc(h.fallback, func(w http.ResponseWriter, req *http.Request) {
		writeError(w, h.log, NotFound())
	})
	return h, nil
}

// handler serves a Router's routes.
type handler struct {
	settings Settings
	log      *slog.Logger
	base     string // Settings.Prefix without a trailing slash, such as /api
	slash    string // "/", or "" with NoTrailingSlash
	routes   []route
	mux      *http.ServeMux
	fallback string // the pattern of paths no route matches
}

// path returns the ServeMux pattern of a route under the API prefix.
func (h *handler) path(route, slash string) string {
	p := h.base + "/" + route + slash
	if slash == "/" {
		p += "{$}"
	}
	return p
}

// method is one HTTP method a URL answers, and the action it runs.
type method struct {
	name   string // GET, POST, ...
	action string
	run    func(c *Context) (any, error)
	status int
}

func (h *handler) serveList(w http.ResponseWriter, req *http.Request, ep endpoint) {
	h.dispatch(w, req, ep, "", []method{
		{"GET", "list", ep.list, http.StatusOK},
		{"POST", "create", ep.create, http.StatusCreated},
	})
}

func (h *handler) serveDetail(w http.ResponseWriter, req *http.Request, ep endpoint) {
	lookup := req.PathValue("lookup")
	if strings.Contains(lookup, ".") {
		// DRF's lookup values match [^/.]+, so this URL matches no route.
		writeError(w, h.log, NotFound())
		return
	}
	h.dispatch(w, req, ep, lookup, []method{
		{"GET", "retrieve", ep.retrieve, http.StatusOK},
		{"PUT", "update", ep.update, http.StatusOK},
		{"PATCH", "partial_update", ep.partialUpdate, http.StatusOK},
		{"DELETE", "destroy", ep.destroy, http.StatusNoContent},
	})
}

// serveAction serves an extra action. Its handler's result is rendered
// like DRF's Response: a Response chooses the status and headers, and
// anything else is sent with 200.
func (h *handler) serveAction(w http.ResponseWriter, req *http.Request, a Action) {
	lookup := ""
	if a.Detail {
		lookup = req.PathValue("lookup")
		if strings.Contains(lookup, ".") {
			writeError(w, h.log, NotFound())
			return
		}
	}
	methods := make([]method, len(a.Methods))
	for i, m := range a.Methods {
		methods[i] = method{name: m, action: a.Name, run: a.Handler, status: http.StatusOK}
	}
	h.dispatch(w, req, nil, lookup, methods)
}

// dispatch runs the action for the request's method, answering HEAD as GET
// without a body, and other methods with 405. ep, when not nil, says which
// built-in actions the viewset serves.
func (h *handler) dispatch(w http.ResponseWriter, req *http.Request, ep endpoint, lookup string, methods []method) {
	name := req.Method
	if name == http.MethodHead {
		name, w = http.MethodGet, headWriter{w}
	}
	var allowed []string
	for _, m := range methods {
		if ep != nil && !ep.allows(m.action) {
			continue
		}
		allowed = append(allowed, m.name)
		if m.name == http.MethodGet {
			allowed = append(allowed, http.MethodHead)
		}
		if m.name != name {
			continue
		}
		c := &Context{Request: req, DB: h.settings.DB, Action: m.action, Lookup: lookup}
		h.run(w, c, m)
		return
	}
	h.methodNotAllowed(w, req, allowed)
}

// run runs an action and writes its response: its data with the action's
// status, or a Response's status, headers and data; no body for 204 or nil
// data; or the response for its error. A panic is
// logged and answered with a 500, after Atomic rolled back any write.
func (h *handler) run(w http.ResponseWriter, c *Context, m method) {
	defer func() {
		p := recover()
		if p == nil {
			return
		}
		if p == http.ErrAbortHandler {
			panic(p)
		}
		h.log.Error("painless: request panicked", "action", c.Action, "panic", p, "stack", string(debug.Stack()))
		writeJSON(w, h.log, http.StatusInternalServerError, detailBody{Detail: serverErrorDetail})
	}()
	data, err := m.run(c)
	if err != nil {
		writeError(w, h.log, clientError(err))
		return
	}
	status := m.status
	if r, ok := asResponse(data); ok {
		for name, values := range r.Headers {
			w.Header()[name] = values
		}
		data = r.Data
		if r.Status != 0 {
			status = r.Status
		}
	}
	if status == http.StatusNoContent || data == nil {
		w.WriteHeader(status)
		return
	}
	writeJSON(w, h.log, status, data)
}

// asResponse returns the Response an action returned, as a value or a
// pointer.
func asResponse(data any) (Response, bool) {
	switch r := data.(type) {
	case Response:
		return r, true
	case *Response:
		if r != nil {
			return *r, true
		}
	}
	return Response{}, false
}

// methodNotAllowed answers like DRF: 405 {"detail": "Method \"PATCH\" not
// allowed."}, with the methods the URL does allow in the Allow header.
func (h *handler) methodNotAllowed(w http.ResponseWriter, req *http.Request, allowed []string) {
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	writeError(w, h.log, APIError{
		Status: http.StatusMethodNotAllowed,
		Detail: fmt.Sprintf("Method %q not allowed.", req.Method),
	})
}

// serveRoot answers GET on the API root with the URL of every prefix, like
// DRF's APIRootView.
func (h *handler) serveRoot(w http.ResponseWriter, req *http.Request) {
	switch req.Method {
	case http.MethodHead:
		w = headWriter{w}
	case http.MethodGet:
	default:
		h.methodNotAllowed(w, req, []string{http.MethodGet, http.MethodHead})
		return
	}
	scheme := "http"
	if req.TLS != nil {
		scheme = "https"
	}
	out := make(object, len(h.routes))
	for i, rt := range h.routes {
		out[i] = member{rt.prefix, scheme + "://" + req.Host + h.base + "/" + rt.prefix + h.slash}
	}
	writeJSON(w, h.log, http.StatusOK, out)
}

// ServeHTTP serves the request. A path missing its trailing slash is
// redirected (301) to the one with it, query kept, like Django's
// APPEND_SLASH, when that path has a route; a path with no route gets a
// JSON 404.
func (h *handler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if h.slash == "/" && !strings.HasSuffix(req.URL.Path, "/") {
		withSlash := req.Clone(req.Context())
		withSlash.URL.Path += "/"
		if withSlash.URL.RawPath != "" {
			withSlash.URL.RawPath += "/"
		}
		if _, pattern := h.mux.Handler(withSlash); pattern != "" && pattern != h.fallback {
			target := withSlash.URL.EscapedPath()
			if req.URL.RawQuery != "" {
				target += "?" + req.URL.RawQuery
			}
			w.Header().Set("Location", target)
			w.WriteHeader(http.StatusMovedPermanently)
			return
		}
	}
	h.mux.ServeHTTP(w, req)
}

// headWriter answers a HEAD request: it keeps the headers of the GET
// response and drops its body.
type headWriter struct {
	http.ResponseWriter
}

func (headWriter) Write(p []byte) (int, error) { return len(p), nil }
