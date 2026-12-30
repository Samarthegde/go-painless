package rest

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	painless "github.com/Samarthegde/go-painless"
)

// Option configures a viewset inline, for a resource that needs no class of
// its own. Options passed to Resource or Router.Register override the
// viewset's Meta:
//
//	router.Register("tags", rest.Resource[catalog.Tag](rest.Allow("GET", "POST"), rest.Search("name")))
type Option struct {
	apply func(o *inline)
}

// inline is the configuration options set.
type inline struct {
	allow                         []string
	filter, search, sort          []string
	allowSet                      bool
	filterSet, searchSet, sortSet bool
}

// Allow serves only the given HTTP methods, such as Allow("GET") for a
// read-only resource. GET serves list and retrieve (and HEAD), POST create,
// PUT update, PATCH partial_update and DELETE destroy; other methods get
// 405. Extra actions are not affected.
func Allow(methods ...string) Option {
	return Option{func(o *inline) { o.allow, o.allowSet = methods, true }}
}

// Filter sets the fields FieldFilter matches exactly, like Meta.FilterFields.
func Filter(fields ...string) Option {
	return Option{func(o *inline) { o.filter, o.filterSet = fields, true }}
}

// Search sets the fields SearchFilter searches, like Meta.SearchFields.
func Search(fields ...string) Option {
	return Option{func(o *inline) { o.search, o.searchSet = fields, true }}
}

// Sort sets the fields OrderingFilter may order by, like
// Meta.OrderingFields.
func Sort(fields ...string) Option {
	return Option{func(o *inline) { o.sort, o.sortSet = fields, true }}
}

// Resource returns a ModelViewSet of T configured by options, for
// Router.Register: a resource without a class of its own.
//
//	router.Register("tags", rest.Resource[catalog.Tag](rest.Allow("GET")))
func Resource[T any](options ...Option) *ModelViewSet[T] {
	return &ModelViewSet[T]{options: options}
}

// methodActions maps each method Allow takes to the actions it serves.
var methodActions = map[string][]string{
	http.MethodGet:    {"list", "retrieve"},
	http.MethodPost:   {"create"},
	http.MethodPut:    {"update"},
	http.MethodPatch:  {"partial_update"},
	http.MethodDelete: {"destroy"},
}

// applyOptions applies options over meta. It returns the actions Allow
// permits (nil when Allow was not given) and the problems in the options,
// reported under obj, such as Register("tags").
func applyOptions(obj string, meta *Meta, options []Option) (map[string]bool, []problem) {
	o := &inline{}
	for _, opt := range options {
		opt.apply(o)
	}
	var problems []problem
	if o.filterSet {
		meta.FilterFields = o.filter
	}
	if o.searchSet {
		meta.SearchFields = o.search
	}
	if o.sortSet {
		meta.OrderingFields = o.sort
	}
	if !o.allowSet {
		return nil, nil
	}
	allowed := map[string]bool{}
	for _, m := range o.allow {
		actions, ok := methodActions[strings.ToUpper(m)]
		if !ok {
			problems = append(problems, problem{obj, fmt.Sprintf(
				"Allow has %q, which is not one of GET, POST, PUT, PATCH, DELETE", m)})
			continue
		}
		for _, a := range actions {
			allowed[a] = true
		}
	}
	return allowed, problems
}

// optionNames maps each Meta list to the option that sets it, for messages
// about a list an option set.
var optionNames = map[string]string{"FilterFields": "Filter", "SearchFields": "Search", "OrderingFields": "Sort"}

// checkFieldLists reports unknown field names in the field lists of meta.
// A list an option set is reported under optionObj with the option's name,
// as in Register("tags"): Filter has "nope"; others under metaObj.
func checkFieldLists(metaObj, optionObj string, meta Meta, options []Option, info *painless.ModelInfo) []problem {
	o := &inline{}
	for _, opt := range options {
		opt.apply(o)
	}
	fromOption := map[string]bool{"FilterFields": o.filterSet, "SearchFields": o.searchSet, "OrderingFields": o.sortSet}
	lists := []struct {
		name   string
		fields []string
	}{
		{"FilterFields", meta.FilterFields},
		{"SearchFields", meta.SearchFields},
		{"OrderingFields", meta.OrderingFields},
	}
	var problems []problem
	for _, l := range lists {
		obj, list := metaObj, l.name
		if fromOption[l.name] {
			obj, list = optionObj, optionNames[l.name]
		}
		var seen []string
		for _, n := range l.fields {
			switch {
			case info.Field(n) == nil:
				problems = append(problems, problem{obj, fmt.Sprintf("%s has %q, which is not a field of %s. Choices are: %s",
					list, n, info.Label(), strings.Join(info.FieldNames(), ", "))})
			case slices.Contains(seen, n):
				problems = append(problems, problem{obj, fmt.Sprintf("%s lists %q twice", list, n)})
			}
			seen = append(seen, n)
		}
	}
	return problems
}
