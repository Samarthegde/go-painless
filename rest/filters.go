package rest

import (
	"fmt"
	"math/big"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/schema"
)

// FilterBackend is a filter backend, like DRF's BaseFilterBackend:
// DjangoFilterBackend, SearchFilter, OrderingFilter, or one of your own.
// Set them for every viewset in Settings.DefaultFilterBackends, or for one
// in its FilterBackends field, a struct of embedded backends in the order
// they run, standing in for DRF's filter_backends list:
//
//	FilterBackends struct{ rest.DjangoFilterBackend; rest.SearchFilter }
//
// Backends filter lists, and the object of a detail URL, as DRF's
// filter_queryset does. One value serves every request, so it keeps no
// per-request state.
type FilterBackend interface {
	// FilterQueryset returns what the backend does to the request's rows,
	// reading the viewset's filter tags from view, which it must not
	// change. It raises a ValidationError for a value it can't use.
	FilterQueryset(r *Request, view *View) Filtering
}

// Filtering is what a FilterBackend does: keep the rows matching Where (the
// zero Condition keeps every row) and, when OrderBy is not nil, order them
// by it, replacing the order before.
type Filtering struct {
	Where   painless.Condition
	OrderBy []string
}

// View is what filter backends read from a viewset, as DRF's backends read
// the view: its model and its filter tags.
type View struct {
	// Model is the viewset's model.
	Model *painless.ModelInfo
	// FiltersetFields, SearchFields and Ordering are the filterset_fields,
	// search_fields and ordering tags.
	FiltersetFields, SearchFields, Ordering []string
	// OrderingFields are the fields a client may order by: the
	// ordering_fields tag, every model field for __all__, or else, as in
	// DRF, the model fields the serializer outputs.
	OrderingFields []string
}

// queryParam returns a query parameter as DRF's request.query_params.get
// does: the last value given, or "".
func queryParam(r *Request, name string) string {
	values := r.QueryParams[name]
	if len(values) == 0 {
		return ""
	}
	return values[len(values)-1]
}

// DjangoFilterBackend is django-filter's DjangoFilterBackend with
// filterset_fields: ?in_stock=true&category=2 keeps the rows whose fields
// equal the values, a foreign key by the related id. Unknown parameters and
// empty values are ignored. Values are read as django-filter's form fields
// read them: a boolean takes true, false, 1 or 0 in any case and ignores
// anything else; a bad number gives 400 {"stock": ["Enter a number."]}; and
// a foreign key id with no row gives django-filter's "Select a valid
// choice" message.
type DjangoFilterBackend struct{}

// django-filter's form field messages.
const (
	msgEnterNumber   = "Enter a number."
	msgInvalidChoice = "Select a valid choice. That choice is not one of the available choices."
	msgEnterDate     = "Enter a valid date."
	msgEnterDateTime = "Enter a valid date/time."
)

// FilterQueryset keeps the rows matching each filterset field sent.
func (DjangoFilterBackend) FilterQueryset(r *Request, view *View) Filtering {
	var conds []painless.Condition
	errs := map[string][]string{}
	for _, name := range view.FiltersetFields {
		f := view.Model.Field(name)
		raw, sent := r.QueryParams[name]
		if f == nil || !sent {
			continue
		}
		cond, msg := filterCondition(r, f, raw[len(raw)-1])
		switch {
		case msg != "":
			errs[name] = []string{msg}
		case cond != nil:
			conds = append(conds, *cond)
		}
	}
	if len(errs) > 0 {
		Raise(&ValidationErrors{Fields: errs})
	}
	return Filtering{Where: painless.And(conds...)}
}

// decimalPattern is what Python's Decimal reads as a finite number, which
// django-filter's NumberFilter takes.
var decimalPattern = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$`)

// filterCondition reads the value raw for field f as django-filter's form
// field for its type does. It returns the condition, nil for a value that
// means no filter, or the message of a value it refuses.
func filterCondition(r *Request, f *painless.Field, raw string) (*painless.Condition, string) {
	q := func(v any) (*painless.Condition, string) {
		c := painless.Q(f.Name, v)
		return &c, ""
	}
	if f.Type == schema.TypeBoolean {
		// django-filter's BooleanWidget: no strip, and other values mean
		// no filter.
		switch strings.ToLower(raw) {
		case "true", "1":
			return q(true)
		case "false", "0":
			return q(false)
		}
		return nil, ""
	}
	if f.Type == schema.TypeForeignKey {
		// ModelChoiceField looks the value up as the related primary key.
		if raw == "" {
			return nil, ""
		}
		n, ok := pythonInt(raw)
		if !ok || !n.IsInt64() {
			return nil, msgInvalidChoice
		}
		existing := Must(existingIDs(r, f.Related, []int64{n.Int64()}))
		if !existing[n.Int64()] {
			return nil, msgInvalidChoice
		}
		return q(n.Int64())
	}
	s := strings.TrimSpace(raw) // Django's form fields strip their input
	if s == "" {
		return nil, ""
	}
	switch f.Type {
	case schema.TypeVarchar, schema.TypeText:
		if strings.ContainsRune(s, 0) {
			return nil, msgNullCharacters
		}
		return q(s)
	case schema.TypeAuto, schema.TypeBigInt, schema.TypeInteger, schema.TypeSmallInt:
		if !decimalPattern.MatchString(s) {
			return nil, msgEnterNumber
		}
		x, _, err := big.ParseFloat(s, 10, 256, big.ToZero)
		if err != nil {
			return nil, msgEnterNumber
		}
		// Django's integer fields read the Decimal with int(), which
		// truncates; a value no column can hold matches no row.
		n, _ := x.Int(nil)
		if !n.IsInt64() {
			c := painless.Q(f.Name+"__in", []int64{})
			return &c, ""
		}
		return q(n.Int64())
	case schema.TypeDouble, schema.TypeReal:
		if !decimalPattern.MatchString(s) {
			return nil, msgEnterNumber
		}
		x, _, err := big.ParseFloat(s, 10, 64, big.ToNearestEven)
		if err != nil {
			return nil, msgEnterNumber
		}
		v, _ := x.Float64()
		return q(v)
	case schema.TypeDate:
		// The first of Django's DATE_INPUT_FORMATS: %Y-%m-%d, %m/%d/%Y and
		// %m/%d/%y.
		if d, ok := parseDate(s); ok {
			return q(d)
		}
		for _, layout := range []string{"1/2/2006", "1/2/06"} {
			if t, err := time.Parse(layout, s); err == nil {
				return q(painless.DateOf(t))
			}
		}
		return nil, msgEnterDate
	case schema.TypeTimestamp:
		if t, ok := parseDateTime(s); ok {
			return q(t)
		}
		return nil, msgEnterDateTime
	default:
		return nil, fmt.Sprintf("can't filter a %s field", f.Type)
	}
}

// SearchFilter is DRF's SearchFilter: ?search=red shoe keeps the rows where
// every term is in at least one of the search_fields, case-insensitive,
// with % and _ matching themselves. Terms are split as DRF splits them: on
// spaces and commas, with a quoted phrase kept whole. Its tag is
// search_param, search by default.
type SearchFilter struct {
	// SearchParam is the query parameter, search by default.
	SearchParam string
}

// FilterQueryset keeps the rows matching every search term.
func (s SearchFilter) FilterQueryset(r *Request, view *View) Filtering {
	param := s.SearchParam
	if param == "" {
		param = "search"
	}
	search := queryParam(r, param)
	// DRF validates the term with a CharField before it looks at
	// search_fields, so a NUL is refused even where nothing is searched.
	if strings.ContainsRune(search, 0) {
		Raise(ValidationError(msgNullCharacters))
	}
	terms := searchTerms(search)
	if len(view.SearchFields) == 0 || len(terms) == 0 {
		return Filtering{}
	}
	conds := make([]painless.Condition, len(terms))
	for i, term := range terms {
		fields := make([]painless.Condition, len(view.SearchFields))
		for j, name := range view.SearchFields {
			fields[j] = painless.Q(name+"__icontains", term)
		}
		conds[i] = painless.Or(fields...)
	}
	return Filtering{Where: painless.And(conds...)}
}

// smartSplitPattern is Django's smart_split_re: runs of non-space text,
// with quoted strings, which may hold spaces and backslash escapes, kept
// whole.
var smartSplitPattern = regexp.MustCompile(`[^\s'"]*(?:(?:"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*')[^\s'"]*)+|\S+`)

// searchTerms splits a search as DRF's search_smart_split does: Django's
// smart_split, then each bit split on commas unless it is quoted, when its
// quotes are taken off.
func searchTerms(search string) []string {
	var terms []string
	for _, term := range smartSplitPattern.FindAllString(search, -1) {
		term = strings.Trim(term, ",")
		if term != "" && (term[0] == '"' || term[0] == '\'') && term[0] == term[len(term)-1] {
			// Django's unescape_string_literal.
			quote := term[:1]
			inner := term[1 : len(term)-1]
			if len(term) == 1 {
				inner = ""
			}
			terms = append(terms, strings.ReplaceAll(strings.ReplaceAll(inner, `\`+quote, quote), `\\`, `\`))
			continue
		}
		for sub := range strings.SplitSeq(term, ",") {
			if sub != "" {
				terms = append(terms, strings.TrimSpace(sub))
			}
		}
	}
	return terms
}

// OrderingFilter is DRF's OrderingFilter: ?ordering=-price,title orders by
// those fields, - meaning descending. Fields not in the viewset's
// ordering_fields are dropped; with none left, the viewset's ordering tag
// applies, then the model's Meta ordering, then the primary key. Its tag is
// ordering_param, ordering by default.
type OrderingFilter struct {
	// OrderingParam is the query parameter, ordering by default.
	OrderingParam string
}

// FilterQueryset returns the ordering the request asks for.
func (o OrderingFilter) FilterQueryset(r *Request, view *View) Filtering {
	param := o.OrderingParam
	if param == "" {
		param = "ordering"
	}
	if raw := queryParam(r, param); raw != "" {
		var ordering []string
		for term := range strings.SplitSeq(raw, ",") {
			term = strings.TrimSpace(term)
			if slices.Contains(view.OrderingFields, strings.TrimPrefix(term, "-")) {
				ordering = append(ordering, term)
			}
		}
		if len(ordering) > 0 {
			return Filtering{OrderBy: ordering}
		}
	}
	return Filtering{OrderBy: view.Ordering}
}

// filterBackends returns the backends in the FilterBackends field of the
// viewset outer, named name, each with its tag's attributes set, or
// fallback when it has none.
func filterBackends(name string, outer any, fallback []FilterBackend) ([]FilterBackend, []problem) {
	f, ok := reflect.TypeOf(outer).Elem().FieldByName("FilterBackends")
	if !ok {
		return fallback, nil
	}
	obj := name + ".FilterBackends"
	if f.Type.Kind() != reflect.Struct {
		return nil, []problem{{obj, "must be a struct of embedded filter backends, such as struct{ rest.DjangoFilterBackend; rest.SearchFilter }"}}
	}
	backends := []FilterBackend{}
	var problems []problem
	for i := range f.Type.NumField() {
		member := f.Type.Field(i)
		memberObj := obj + "." + member.Name
		if member.Type.Kind() == reflect.Pointer {
			problems = append(problems, problem{memberObj, fmt.Sprintf("is a pointer, *%s; embed the backend itself", typeName(member.Type))})
			continue
		}
		v, ps := classAttributes(memberObj, member)
		problems = append(problems, ps...)
		b, ok := v.Interface().(FilterBackend)
		if !ok {
			problems = append(problems, problem{memberObj, fmt.Sprintf(
				"%s is not a filter backend; use rest.DjangoFilterBackend, rest.SearchFilter or rest.OrderingFilter, or implement rest.FilterBackend",
				typeName(member.Type))})
			continue
		}
		backends = append(backends, b)
	}
	return backends, problems
}

// newView returns the View of a viewset of info with options opts, whose
// SerializerClass is serializer.
func newView(info *painless.ModelInfo, opts viewOptions, serializer any) *View {
	v := &View{
		Model:           info,
		FiltersetFields: opts.filtersetFields,
		SearchFields:    opts.searchFields,
		Ordering:        opts.ordering,
	}
	switch plan := serializerPlanOf(serializer); {
	case opts.orderingFields != nil:
		v.OrderingFields = opts.orderingFields
	case plan == nil && !opts.orderingAll:
		// A hand-written Serializer's output isn't known, so no field is
		// one a client may choose: only the ordering tag orders its lists,
		// and columns it never shows can't be probed by sorting.
		v.OrderingFields = []string{}
	case opts.orderingAll:
		// __all__: every field of the model.
		v.OrderingFields = []string{}
		for _, f := range info.Fields {
			if f.HasColumn() {
				v.OrderingFields = append(v.OrderingFields, f.Name)
			}
		}
	default:
		// DRF's default: the fields the serializer outputs, by their source.
		v.OrderingFields = []string{}
		for _, o := range plan.output {
			var f *painless.Field
			switch {
			case o.declared == nil:
				f = plan.fields[o.field].Field
			case len(o.declared.path) == 1:
				f = o.declared.path[0]
			default:
				continue // the ORM orders by the model's own fields only
			}
			if f.HasColumn() && !slices.Contains(v.OrderingFields, f.Name) {
				v.OrderingFields = append(v.OrderingFields, f.Name)
			}
		}
	}
	return v
}

// serializerPlanOf returns the plan of a ModelSerializer, or nil for a
// hand-written Serializer.
func serializerPlanOf(serializer any) *serializerPlan {
	ms, ok := serializer.(modelSerializer)
	if !ok {
		return nil
	}
	plan, problems := planFor(ms)
	if len(problems) > 0 {
		return nil
	}
	return plan
}
