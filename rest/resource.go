package rest

import "strings"

// Option configures a viewset inline, for a resource that needs no class of
// its own, or overrides a viewset's class attributes when given to
// Router.Register:
//
//	router.Register("tags", rest.Resource[catalog.Tag](rest.Allow("GET", "POST")))
type Option struct {
	apply func(o *inline)
}

// inline is the configuration options set.
type inline struct {
	allow    []string
	allowSet bool
}

// Allow serves only the given HTTP methods, like DRF's http_method_names,
// which it overrides: Allow("GET") makes a resource read-only. GET serves
// list, retrieve and HEAD, POST create, PUT update, PATCH partial_update and
// DELETE destroy, and extra actions answer only the methods allowed; other
// methods get 405.
func Allow(methods ...string) Option {
	return Option{func(o *inline) { o.allow, o.allowSet = methods, true }}
}

// Resource returns a ModelViewSet of T configured by options, for
// Router.Register: a resource without a class of its own.
//
//	router.Register("tags", rest.Resource[catalog.Tag](rest.Allow("GET")))
func Resource[T any](options ...Option) *ModelViewSet[T] {
	return &ModelViewSet[T]{options: options}
}

// applyOptions returns the HTTP methods the options allow, nil when Allow
// was not given, and the problems in them, reported under obj, such as
// Register("tags").
func applyOptions(obj string, options []Option) (map[string]bool, []problem) {
	o := &inline{}
	for _, opt := range options {
		opt.apply(o)
	}
	if !o.allowSet {
		return nil, nil
	}
	return allowedMethods(obj, "Allow", o.allow, strings.ToUpper)
}
