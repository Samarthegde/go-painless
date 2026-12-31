package rest

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"regexp"
	"runtime/debug"
	"strings"

	painless "github.com/Samarthegde/go-painless"
)

// Settings is a project's REST_FRAMEWORK settings, for URLPatterns.Handler,
// Commands and NewRouter.
type Settings struct {
	// NoTrailingSlash serves /api/products rather than /api/products/,
	// like DRF's DefaultRouter(trailing_slash=False). With the slash, a path
	// missing it is redirected to the one with it.
	NoTrailingSlash bool
	// DefaultPaginationClass paginates every list, like DRF's
	// DEFAULT_PAGINATION_CLASS with PAGE_SIZE, such as
	// &rest.PageNumberPagination{PageSize: 20}. A viewset's PaginationClass
	// field replaces it. Without one, lists are not paginated.
	DefaultPaginationClass Paginator
	// DefaultFilterBackends filter every viewset's lists, in order, like
	// DRF's DEFAULT_FILTER_BACKENDS, such as
	// []rest.FilterBackend{rest.DjangoFilterBackend{}, rest.SearchFilter{}}.
	// A viewset's FilterBackends field replaces them. Without them, lists
	// are not filtered.
	DefaultFilterBackends []FilterBackend
	// Logger records server errors, whose details never reach the client.
	// Without one, slog.Default() is used.
	Logger *slog.Logger
}

// Router serves registered viewsets at DRF DefaultRouter's URLs, with an API
// root listing them:
//
//	router := rest.NewRouter(db, "/api", rest.Settings{})
//	router.Register("products", &ProductViewSet{})
//	handler, err := router.Handler()
//
// gives GET /api/ (the API root), GET and POST /api/products/ (list and
// create), and GET, PUT, PATCH and DELETE /api/products/{id}/ (retrieve,
// update, partial_update and destroy). Each write runs in one transaction.
type Router struct {
	db       painless.DB
	prefix   string
	settings Settings
	routes   []route
	problems []problem
}

type route struct {
	prefix string
	ep     endpoint
}

// NewRouter returns a Router that runs its queries on db, such as the pool
// from painless.Connect, and serves its viewsets under prefix, such as
// /api, or at the root for "". A project's URLPatterns makes one per
// Include prefix.
func NewRouter(db painless.DB, prefix string, settings Settings) *Router {
	return &Router{db: db, prefix: prefix, settings: settings}
}

// prefixPattern is what a registered prefix may be, such as products or
// shop/products.
var prefixPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+(/[A-Za-z0-9_-]+)*$`)

// apiPrefixPattern is what NewRouter's prefix may be, such as /api or
// /api/v1.
var apiPrefixPattern = regexp.MustCompile(`^(/[A-Za-z0-9_.~-]+)*/?$`)

var viewSetType = reflect.TypeFor[viewSet]()

// Register serves viewset, a pointer to a type embedding ModelViewSet or
// ReadOnlyModelViewSet, or a Resource, at prefix, such as products.
// Options, such as Allow, override the viewset's class attributes. Mistakes
// in the viewset or its configuration are reported, all together, by
// Handler.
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
	ep, problems := vs.bind(viewset, prefix, options, r.settings)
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
	h, problems := r.build()
	if len(problems) > 0 {
		return nil, problemsError(problems)
	}
	return h, nil
}

// missingDB is the problem of a Router without a database.
var missingDB = problem{"NewRouter", "db is required, such as the pool from painless.Connect"}

// conflictingPattern finds the other pattern in the panic of a ServeMux
// refusing a route.
var conflictingPattern = regexp.MustCompile(`conflicts with pattern "([^"]+)"`)

// build returns the handler serving the registered viewsets, or every
// configuration problem found by Register and here.
func (r *Router) build() (*handler, []problem) {
	problems := append([]problem(nil), r.problems...)
	s := r.settings
	if r.db == nil {
		problems = append(problems, missingDB)
	}
	if !apiPrefixPattern.MatchString(r.prefix) {
		problems = append(problems, problem{"NewRouter", fmt.Sprintf(
			"the prefix %q must be a path such as /api, of letters, digits, _, ., ~ and -", r.prefix)})
	}
	if len(problems) > 0 {
		return nil, problems
	}
	log := s.Logger
	if log == nil {
		log = slog.Default()
	}
	h := &handler{
		db:     r.db,
		log:    log,
		base:   strings.TrimSuffix(r.prefix, "/"),
		routes: append([]route(nil), r.routes...),
		mux:    http.NewServeMux(),
	}
	if !s.NoTrailingSlash {
		h.slash = "/"
	}
	h.mux.HandleFunc(h.base+"/{$}", h.serveRoot)
	for _, rt := range h.routes {
		obj := fmt.Sprintf("Register(%q)", rt.prefix)
		problems = append(problems, h.handle(obj, h.path(rt.prefix, h.slash), func(w http.ResponseWriter, req *http.Request) {
			h.serveList(w, req, rt.ep)
		})...)
		problems = append(problems, h.handle(obj, h.path(rt.prefix+"/{lookup}", h.slash), func(w http.ResponseWriter, req *http.Request) {
			h.serveDetail(w, req, rt.ep)
		})...)
		for _, a := range rt.ep.extraActions() {
			route := rt.prefix + "/" + a.name
			if a.detail {
				route = rt.prefix + "/{lookup}/" + a.name
			}
			problems = append(problems, h.handle(obj, h.path(route, h.slash), func(w http.ResponseWriter, req *http.Request) {
				h.serveAction(w, req, rt.ep, a)
			})...)
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	h.fallback = h.base + "/"
	h.mux.HandleFunc(h.fallback, func(w http.ResponseWriter, req *http.Request) {
		writeError(w, h.log, NotFound())
	})
	return h, nil
}

// handle adds a route to the mux. A pattern the mux refuses, because
// another registered prefix's route matches the same paths, is returned as
// a problem of obj rather than a panic, so Handler reports it with the
// rest.
func (h *handler) handle(obj, pattern string, fn http.HandlerFunc) (problems []problem) {
	defer func() {
		p := recover()
		if p == nil {
			return
		}
		msg := fmt.Sprintf("its URL %s can't be served: %v", pattern, strings.SplitN(fmt.Sprint(p), "\n", 2)[0])
		if m := conflictingPattern.FindStringSubmatch(fmt.Sprint(p)); m != nil {
			msg = fmt.Sprintf("its URL %s matches the same paths as %s; use prefixes that don't nest, such as a and a-b", pattern, m[1])
		}
		problems = []problem{{obj, msg}}
	}()
	h.mux.HandleFunc(pattern, fn)
	return nil
}

// handler serves a Router's routes.
type handler struct {
	db       painless.DB
	log      *slog.Logger
	base     string // the prefix without a trailing slash, such as /api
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
	run    func(r *Request) Response
	status int  // the status when the Response has none
	extra  bool // an extra action, which a read-only viewset still serves
}

// data makes a built-in action's result a Response.
func data(action func(r *Request) any) func(r *Request) Response {
	return func(r *Request) Response { return Response{Data: action(r)} }
}

func (h *handler) serveList(w http.ResponseWriter, req *http.Request, ep endpoint) {
	h.dispatch(w, req, ep, "", []method{
		{name: "GET", action: "list", run: data(ep.list), status: http.StatusOK},
		{name: "POST", action: "create", run: data(ep.create), status: http.StatusCreated},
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
		{name: "GET", action: "retrieve", run: data(ep.retrieve), status: http.StatusOK},
		{name: "PUT", action: "update", run: data(ep.update), status: http.StatusOK},
		{name: "PATCH", action: "partial_update", run: data(ep.partialUpdate), status: http.StatusOK},
		{name: "DELETE", action: "destroy", run: data(ep.destroy), status: http.StatusNoContent},
	})
}

// serveAction serves an extra action, whose handler's Response is sent like
// DRF's: with 200 unless it sets another status.
func (h *handler) serveAction(w http.ResponseWriter, req *http.Request, ep endpoint, a extraAction) {
	lookup := ""
	if a.detail {
		lookup = req.PathValue("lookup")
		if strings.Contains(lookup, ".") {
			writeError(w, h.log, NotFound())
			return
		}
	}
	run := func(r *Request) Response {
		Check(r.dataErr) // an action may read Data, so a body that isn't JSON is refused first
		return a.handler(r)
	}
	methods := make([]method, len(a.methods))
	for i, m := range a.methods {
		methods[i] = method{name: m, action: a.name, run: run, status: http.StatusOK, extra: true}
	}
	h.dispatch(w, req, ep, lookup, methods)
}

// dispatch runs the action for the request's method, answering HEAD as GET
// without a body, and other methods with 405. The URL's lookup value, when
// not "", goes in the Request's Kwargs.
func (h *handler) dispatch(w http.ResponseWriter, req *http.Request, ep endpoint, lookup string, methods []method) {
	name := req.Method
	if name == http.MethodHead {
		name, w = http.MethodGet, headWriter{w}
	}
	var allowed []string
	for _, m := range methods {
		if !ep.allows(m.name, m.action, m.extra) {
			continue
		}
		allowed = append(allowed, m.name)
		if m.name == http.MethodGet {
			allowed = append(allowed, http.MethodHead)
		}
		if m.name != name {
			continue
		}
		kwargs := map[string]string{}
		if lookup != "" {
			kwargs[ep.lookupField()] = lookup
		}
		h.run(w, newRequest(req, h.db, m.action, kwargs), ep, m)
		return
	}
	h.methodNotAllowed(w, req, allowed)
}

// run runs an action and writes its Response: its data with its status, or
// the action's, and its headers; no body for 204 or nil data. An error
// raised while serving is answered as ep and writeError say, and any other
// panic with a 500, after Atomic rolled back any write; the stack of a
// server error is logged.
func (h *handler) run(w http.ResponseWriter, r *Request, ep endpoint, m method) {
	defer func() {
		p := recover()
		if p == nil {
			return
		}
		if p == http.ErrAbortHandler {
			panic(p)
		}
		if rp, ok := p.(raised); ok {
			err := ep.answer(rp.err)
			log := h.log
			if _, _, ok := clientResponse(err); !ok {
				log = log.With("action", r.Action, "stack", string(debug.Stack()))
			}
			writeError(w, log, err)
			return
		}
		h.log.Error("painless: request panicked", "action", r.Action, "panic", p, "stack", string(debug.Stack()))
		writeJSON(w, h.log, http.StatusInternalServerError, detailBody{Detail: serverErrorDetail})
	}()
	resp := m.run(r)
	for name, values := range resp.Headers {
		w.Header()[name] = values
	}
	status := resp.Status
	if status == 0 {
		status = m.status
	}
	if status == http.StatusNoContent || resp.Data == nil {
		w.WriteHeader(status)
		return
	}
	writeJSON(w, h.log, status, resp.Data)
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
	out := make(object, len(h.routes))
	for i, rt := range h.routes {
		out[i] = member{rt.prefix, absoluteURL(req, h.base+"/"+rt.prefix+h.slash, "", "")}
	}
	writeJSON(w, h.log, http.StatusOK, out)
}

// absoluteURL returns a path on the request's host as an absolute URL, as
// Django's build_absolute_uri does: https when TLS ended in this server,
// else http, with the Host header as the client sent it. rawPath, when not
// "", keeps the path's escaping.
func absoluteURL(req *http.Request, path, rawPath, rawQuery string) string {
	scheme := "http"
	if req.TLS != nil {
		scheme = "https"
	}
	u := url.URL{Scheme: scheme, Host: req.Host, Path: path, RawPath: rawPath, RawQuery: rawQuery}
	return u.String()
}

// ServeHTTP serves the request. A path missing its trailing slash is
// redirected (301) to the one with it, query kept, like Django's
// APPEND_SLASH, when that path has a route; a path with no route gets a
// JSON 404. Only a clean path is redirected this way: ServeMux redirects
// one such as //evil.example/../api/products to its clean form itself, so
// the Location never echoes a path a browser reads as another host's.
func (h *handler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if p := req.URL.Path; h.slash == "/" && !strings.HasSuffix(p, "/") && path.Clean(p) == p {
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
