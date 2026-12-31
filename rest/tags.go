package rest

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/schema"
)

// DRF's class Meta and class attributes are written as a struct tag on the
// embedded ModelSerializer or ModelViewSet, with DRF's names, and lists
// separated by commas:
//
//	type ProductSerializer struct {
//	    rest.ModelSerializer[catalog.Product] `fields:"__all__" read_only_fields:"in_stock"`
//	}
//
// Handler reports unknown keys, likely misspellings of known ones, and
// names that are not fields of the model.

// The tag keys each kind of struct takes.
var (
	serializerKeys = []string{"fields", "exclude", "read_only_fields", "write_only_fields"}
	viewSetKeys    = []string{"lookup_field", "http_method_names", "filterset_fields", "search_fields", "ordering_fields", "ordering"}
	actionKeys     = []string{"action", "detail", "methods"}
)

// restPkg is this package's path, to find its types embedded in a user's.
var restPkg = reflect.TypeFor[Action]().PkgPath()

// tagPair is one key:"value" of a struct tag.
type tagPair struct {
	key, value string
}

// errMalformedTag is the error of a tag not written as key:"value" pairs.
var errMalformedTag = errors.New(`the tag is not written as key:"value" pairs separated by spaces`)

// parseTag splits a struct tag into its key:"value" pairs, as
// reflect.StructTag.Lookup reads them.
func parseTag(tag reflect.StructTag) ([]tagPair, error) {
	var pairs []tagPair
	s := strings.TrimLeft(string(tag), " ")
	for s != "" {
		i := 0
		for i < len(s) && s[i] > ' ' && s[i] != ':' && s[i] != '"' && s[i] != 0x7f {
			i++
		}
		if i == 0 || i+1 >= len(s) || s[i] != ':' || s[i+1] != '"' {
			return nil, errMalformedTag
		}
		key := s[:i]
		s = s[i+1:]
		i = 1
		for i < len(s) && s[i] != '"' {
			if s[i] == '\\' {
				i++
			}
			i++
		}
		if i >= len(s) {
			return nil, errMalformedTag
		}
		value, err := strconv.Unquote(s[:i+1])
		if err != nil {
			return nil, errMalformedTag
		}
		pairs = append(pairs, tagPair{key, value})
		s = strings.TrimLeft(s[i+1:], " ")
	}
	return pairs, nil
}

// readTag returns the values of tag by key, reporting under obj a tag that
// can't be parsed, keys not among keys, and keys given twice.
func readTag(obj string, tag reflect.StructTag, keys []string) (map[string]string, []problem) {
	pairs, err := parseTag(tag)
	if err != nil {
		return nil, []problem{{obj, err.Error()}}
	}
	var problems []problem
	values := map[string]string{}
	for _, p := range pairs {
		_, seen := values[p.key]
		switch {
		case !slices.Contains(keys, p.key):
			msg := fmt.Sprintf("unknown tag key %q; the keys are %s", p.key, strings.Join(keys, ", "))
			if near := nearest(p.key, keys); near != "" {
				msg = fmt.Sprintf("unknown tag key %q; did you mean %s?", p.key, near)
			}
			problems = append(problems, problem{obj, msg})
		case seen:
			problems = append(problems, problem{obj, fmt.Sprintf("tag key %s is given twice", p.key)})
		default:
			values[p.key] = p.value
		}
	}
	return values, problems
}

// splitList splits a tag's comma-separated list, leaving out spaces and
// empty items.
func splitList(s string) []string {
	var items []string
	for item := range strings.SplitSeq(s, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

// embeddedTag returns the tag of the field of t, a struct or a pointer to
// one, that embeds this package's type name, such as ModelSerializer, or ""
// when t embeds none.
func embeddedTag(t reflect.Type, name string) (reflect.StructTag, bool) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return "", false
	}
	f, ok := t.FieldByName(name)
	if !ok || !f.Anonymous || f.Type.PkgPath() != restPkg {
		return "", false
	}
	return f.Tag, true
}

// fieldNames checks the names in a tag's list against the fields of info,
// reporting unknown names and names listed twice. It returns the names as a
// set.
func fieldNames(obj, key string, names []string, info *painless.ModelInfo) (map[string]bool, []problem) {
	var problems []problem
	set := map[string]bool{}
	for _, n := range names {
		switch {
		case info.Field(n) == nil:
			problems = append(problems, problem{obj, fmt.Sprintf("%s has %q, which is not a field of %s. Choices are: %s",
				key, n, info.Label(), strings.Join(info.FieldNames(), ", "))})
		case set[n]:
			problems = append(problems, problem{obj, fmt.Sprintf("%s lists %q twice", key, n)})
		}
		set[n] = true
	}
	return set, problems
}

// viewOptions are a viewset's class attributes, from the tag on its
// embedded ModelViewSet.
type viewOptions struct {
	lookupField string
	// methods are the HTTP methods http_method_names allows, upper case;
	// nil allows every one.
	methods         map[string]bool
	filtersetFields []string
	searchFields    []string
	orderingFields  []string // nil for the default, or for __all__
	orderingAll     bool     // ordering_fields is __all__: every model field
	ordering        []string // field names, each with an optional - for descending order
}

// viewSetOptions reads the options in the tag of the viewset type t,
// reporting their problems under the viewset's name.
func viewSetOptions(name string, t reflect.Type, info *painless.ModelInfo) (viewOptions, []problem) {
	tag, ok := embeddedTag(t, "ReadOnlyModelViewSet")
	if !ok {
		tag, _ = embeddedTag(t, "ModelViewSet")
	}
	values, problems := readTag(name, tag, viewSetKeys)
	report := func(format string, args ...any) {
		problems = append(problems, problem{name, fmt.Sprintf(format, args...)})
	}
	opts := viewOptions{lookupField: "id"}
	if v, ok := values["lookup_field"]; ok {
		opts.lookupField = strings.TrimSpace(v)
	}
	if v, ok := values["http_method_names"]; ok {
		var ps []problem
		opts.methods, ps = allowedMethods(name, "http_method_names", splitList(v), strings.ToLower)
		problems = append(problems, ps...)
	}

	opts.filtersetFields = splitList(values["filterset_fields"])
	_, ps := fieldNames(name, "filterset_fields", opts.filtersetFields, info)
	problems = append(problems, ps...)
	opts.searchFields = splitList(values["search_fields"])
	_, ps = fieldNames(name, "search_fields", opts.searchFields, info)
	problems = append(problems, ps...)
	opts.orderingAll = strings.TrimSpace(values["ordering_fields"]) == allFieldsName
	if v, ok := values["ordering_fields"]; ok && !opts.orderingAll {
		opts.orderingFields = splitList(v)
		_, ps = fieldNames(name, "ordering_fields", opts.orderingFields, info)
		problems = append(problems, ps...)
	}
	opts.ordering = splitList(values["ordering"])
	unsigned := make([]string, len(opts.ordering))
	for i, n := range opts.ordering {
		unsigned[i] = strings.TrimPrefix(n, "-")
	}
	_, ps = fieldNames(name, "ordering", unsigned, info)
	problems = append(problems, ps...)

	for _, n := range opts.searchFields {
		if f := info.Field(n); f != nil && f.Type != schema.TypeVarchar && f.Type != schema.TypeText {
			report("search_fields has %q, a %s field; search only string fields", n, f.Type)
		}
	}
	noManyToMany := []struct {
		key, verb string
		names     []string
	}{
		{"filterset_fields", "filtered on", opts.filtersetFields},
		{"ordering_fields", "ordered by", opts.orderingFields},
		{"ordering", "ordered by", unsigned},
	}
	for _, l := range noManyToMany {
		for _, n := range l.names {
			if f := info.Field(n); f != nil && f.Type == schema.TypeManyToMany {
				report("%s has %q, a many-to-many field, which can't be %s", l.key, n, l.verb)
			}
		}
	}
	return opts, problems
}

// allowedMethods reads a list of HTTP methods, such as http_method_names
// or Allow's, written in the case spell gives. It returns them upper case,
// reporting each one that is not GET, POST, PUT, PATCH or DELETE.
func allowedMethods(obj, list string, names []string, spell func(string) string) (map[string]bool, []problem) {
	known := []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}
	spelled := make([]string, len(known))
	for i, m := range known {
		spelled[i] = spell(m)
	}
	var problems []problem
	methods := map[string]bool{}
	for _, n := range names {
		upper := strings.ToUpper(n)
		if !slices.Contains(known, upper) {
			problems = append(problems, problem{obj, fmt.Sprintf("%s has %q, which is not one of %s",
				list, n, strings.Join(spelled, ", "))})
			continue
		}
		methods[upper] = true
	}
	return methods, problems
}

// actionSignature is the type of an extra action's method.
var actionSignature = reflect.TypeFor[func(*Request) Response]()

// extraAction is an extra route a viewset declares with an Action field.
type extraAction struct {
	name    string // the URL segment and the Request's Action, such as mark_sold
	detail  bool
	methods []string // upper case
	handler func(r *Request) Response
}

// actionTags returns the tags of the Action fields of the struct type t
// and of the structs it embeds, in order. reflect.VisibleFields can't find
// them, since it leaves out blank fields.
func actionTags(t reflect.Type) []reflect.StructTag {
	var tags []reflect.StructTag
	for i := range t.NumField() {
		f := t.Field(i)
		switch {
		case f.Type == reflect.TypeFor[Action]():
			tags = append(tags, f.Tag)
		case f.Anonymous && f.Type.Kind() == reflect.Struct:
			tags = append(tags, actionTags(f.Type)...)
		}
	}
	return tags
}

// viewSetActions reads the Action fields of the viewset outer, named name,
// and finds the method each names.
func viewSetActions(name string, outer any) ([]extraAction, []problem) {
	t := reflect.TypeOf(outer)
	methodNames := make([]string, t.NumMethod())
	for i := range methodNames {
		methodNames[i] = t.Method(i).Name
	}
	var actions []extraAction
	var problems []problem
	seen := map[string]bool{}
	for _, tag := range actionTags(t.Elem()) {
		values, ps := readTag(name, tag, actionKeys)
		problems = append(problems, ps...)
		if values == nil {
			continue
		}
		method := strings.TrimSpace(values["action"])
		if method == "" {
			problems = append(problems, problem{name, `a rest.Action field has no action tag naming its method, such as action:"Publish"`})
			continue
		}
		obj := fmt.Sprintf("%s: action %s", name, method)
		report := func(format string, args ...any) {
			problems = append(problems, problem{obj, fmt.Sprintf(format, args...)})
		}
		a := extraAction{name: schema.SnakeCase(method), methods: []string{http.MethodGet}}
		switch d := values["detail"]; d {
		case "", "false":
		case "true":
			a.detail = true
		default:
			report("detail is %q; use true or false", d)
		}
		if list := splitList(values["methods"]); len(list) > 0 {
			methods, ps := allowedMethods(obj, "methods", list, strings.ToLower)
			problems = append(problems, ps...)
			a.methods = nil
			for _, m := range list {
				if upper := strings.ToUpper(m); methods[upper] && !slices.Contains(a.methods, upper) {
					a.methods = append(a.methods, upper)
				}
			}
		}
		switch {
		case slices.Contains(builtInActions, a.name):
			report("the name %s is ModelViewSet's own %s action", a.name, a.name)
		case seen[a.name]:
			report("another action has the name %s", a.name)
		}
		seen[a.name] = true
		m, ok := t.MethodByName(method)
		switch {
		case !ok:
			msg := fmt.Sprintf("%s has no method %s", name, method)
			if near := nearest(method, methodNames); near != "" {
				msg += "; did you mean " + near + "?"
			}
			report("%s", msg)
		case funcType(m) != actionSignature:
			report("%s has signature %s; want %s", method, funcType(m), actionSignature)
		default:
			a.handler = reflect.ValueOf(outer).Method(m.Index).Interface().(func(*Request) Response)
		}
		actions = append(actions, a)
	}
	return actions, problems
}

// classAttributes reads the tag of f, a viewset field that holds a class,
// such as PaginationClass. It returns a value of f's type with the
// attributes the tag names set, page_size:"50" setting PageSize, and
// reports under obj any attribute the type lacks or value that doesn't
// suit it.
func classAttributes(obj string, f reflect.StructField) (reflect.Value, []problem) {
	v := reflect.New(f.Type).Elem()
	pairs, err := parseTag(f.Tag)
	if err != nil {
		return v, []problem{{obj, err.Error()}}
	}
	attrs := map[string]int{} // attribute name → field index
	var names []string
	if f.Type.Kind() == reflect.Struct {
		for i := range f.Type.NumField() {
			sf := f.Type.Field(i)
			if !sf.IsExported() || sf.Anonymous {
				continue
			}
			name := schema.SnakeCase(sf.Name)
			attrs[name] = i
			names = append(names, name)
		}
	}
	var problems []problem
	report := func(format string, args ...any) {
		problems = append(problems, problem{obj, fmt.Sprintf(format, args...)})
	}
	seen := map[string]bool{}
	for _, p := range pairs {
		i, ok := attrs[p.key]
		switch {
		case !ok:
			msg := fmt.Sprintf("%s has no attribute %q; the attributes are %s", typeName(f.Type), p.key, strings.Join(names, ", "))
			if near := nearest(p.key, names); near != "" {
				msg = fmt.Sprintf("%s has no attribute %q; did you mean %s?", typeName(f.Type), p.key, near)
			}
			report("%s", msg)
			continue
		case seen[p.key]:
			report("tag key %s is given twice", p.key)
			continue
		}
		seen[p.key] = true
		fv := v.Field(i)
		switch fv.Kind() {
		case reflect.String:
			fv.SetString(p.value)
		case reflect.Int, reflect.Int64, reflect.Int32:
			n, err := strconv.ParseInt(p.value, 10, fv.Type().Bits())
			if err != nil || n < 0 {
				report("%s=%q must be a whole number of 0 or more", p.key, p.value)
				continue
			}
			fv.SetInt(n)
		case reflect.Bool:
			b, err := strconv.ParseBool(p.value)
			if err != nil {
				report("%s=%q must be true or false", p.key, p.value)
				continue
			}
			fv.SetBool(b)
		default:
			report("attribute %s has type %s, which tags can't set", p.key, fv.Type())
		}
	}
	return v, problems
}
