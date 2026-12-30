package rest

import (
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"

	painless "github.com/Samarthegde/go-painless"
)

// URLPattern is one entry of a project's URLPatterns, made by Include.
type URLPattern struct {
	prefix string
	urls   func(router *Router)
}

// Include serves an app's URLs under prefix, like Django's
// path("api/", include("catalog.urls")). urls is the app's URLs function,
// which registers its viewsets on the router it is given:
//
//	func URLs(router *rest.Router) {
//	    router.Register("products", &ProductViewSet{})
//	}
//
// prefix is a path ending in /, such as api/ or api/v1/, or "" for the
// root. Apps included under the same prefix share one router, so its API
// root lists all of them.
func Include(prefix string, urls func(router *Router)) URLPattern {
	return URLPattern{prefix: prefix, urls: urls}
}

// URLConf is a project's URL configuration, made by URLPatterns.
type URLConf struct {
	patterns []URLPattern
}

// URLPatterns is a project's urls.go, like Django's ROOT_URLCONF:
//
//	var URLs = rest.URLPatterns(
//	    rest.Include("api/", catalog.URLs),
//	    rest.Include("api/", blog.URLs),
//	)
//
// Pass it to Commands for runserver, or call its Handler to mount it in gin,
// chi or net/http.
func URLPatterns(patterns ...URLPattern) URLConf {
	return URLConf{patterns: slices.Clone(patterns)}
}

// includePattern is what an Include prefix may be: "" or path segments each
// ending in /.
var includePattern = regexp.MustCompile(`^([A-Za-z0-9_.~-]+/)*$`)

// Handler returns the http.Handler serving every included app on db with
// settings, or an error listing every configuration problem at once, like
// Django's startup checks. A path under no prefix gets a JSON 404. The
// database is db, and each app's path is its Include prefix, so
// settings.DB and settings.Prefix stay empty.
func (u URLConf) Handler(db painless.DB, settings Settings) (http.Handler, error) {
	h, problems := u.build(db, settings)
	if len(problems) > 0 {
		return nil, problemsError(problems)
	}
	return h, nil
}

// build returns the handler, or every configuration problem, each once
// however many prefixes include the app it is in.
func (u URLConf) build(db painless.DB, settings Settings) (http.Handler, []problem) {
	var problems []problem
	add := func(ps ...problem) {
		for _, p := range ps {
			if !slices.Contains(problems, p) {
				problems = append(problems, p)
			}
		}
	}
	if db == nil {
		add(problem{"Handler", "db is required, such as the pool from painless.Connect"})
	}
	if settings.DB != nil {
		add(problem{"Settings", "leave DB empty with URLPatterns; the database is Handler's db argument"})
	}
	if settings.Prefix != "" {
		add(problem{"Settings", "leave Prefix empty with URLPatterns; each app's path is its Include prefix"})
	}
	var prefixes []string
	routers := map[string]*Router{}
	for _, p := range u.patterns {
		obj := fmt.Sprintf("Include(%q)", p.prefix)
		if !includePattern.MatchString(p.prefix) {
			add(problem{obj, `the prefix must be a path ending in /, such as api/ or api/v1/, or "" for the root`})
			continue
		}
		if p.urls == nil {
			add(problem{obj, "the URLs function is nil"})
			continue
		}
		r, ok := routers[p.prefix]
		if !ok {
			s := settings
			s.DB, s.Prefix = db, "/"+p.prefix
			r = NewRouter(s)
			routers[p.prefix] = r
			prefixes = append(prefixes, p.prefix)
		}
		p.urls(r)
	}
	if len(u.patterns) == 0 {
		add(problem{"URLPatterns", "no app is included; add one, such as rest.Include(\"api/\", catalog.URLs)"})
	}
	mux := http.NewServeMux()
	for _, prefix := range prefixes {
		h, ps := routers[prefix].build()
		// A missing db is reported once, above, as Handler's argument.
		add(slices.DeleteFunc(ps, func(p problem) bool { return p == missingDB })...)
		if h == nil {
			continue
		}
		mux.Handle("/"+prefix, h)
		if prefix != "" {
			// The prefix without its slash, such as /api, is redirected
			// with 301 like Django's APPEND_SLASH; ServeMux would use 307.
			mux.HandleFunc("/"+strings.TrimSuffix(prefix, "/"), func(w http.ResponseWriter, req *http.Request) {
				target := "/" + prefix
				if req.URL.RawQuery != "" {
					target += "?" + req.URL.RawQuery
				}
				w.Header().Set("Location", target)
				w.WriteHeader(http.StatusMovedPermanently)
			})
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	if !slices.Contains(prefixes, "") {
		log := settings.Logger
		if log == nil {
			log = slog.Default()
		}
		mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, log, NotFound())
		})
	}
	return mux, nil
}
