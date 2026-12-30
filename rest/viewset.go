package rest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/schema"
)

// Meta configures a viewset, like the class attributes of a DRF viewset.
// Return it from the viewset's Meta method.
type Meta struct {
	// Serializer turns objects into JSON and back: a type embedding
	// ModelSerializer for the viewset's model, such as &ProductSerializer{}.
	// Without one, every field of the model is serialized.
	Serializer any
	// LookupField is the field the detail URL's value is matched against,
	// like DRF's lookup_field: an integer, string or foreign key field.
	// Without one it is id.
	LookupField string
	// FilterFields are the fields FieldFilter matches exactly, like
	// django-filter's filterset_fields.
	FilterFields []string
	// SearchFields are the string fields SearchFilter searches, like DRF's
	// search_fields.
	SearchFields []string
	// OrderingFields are the fields OrderingFilter may order by, like DRF's
	// ordering_fields. Without them, any field the serializer outputs.
	OrderingFields []string
	// Actions are extra routes, like methods decorated with DRF's @action.
	Actions []Action
}

// Action is an extra route on a viewset, like a method decorated with
// DRF's @action:
//
//	rest.Action{Name: "publish", Detail: true, Methods: []string{"POST"}, Handler: v.Publish}
//
// serves POST /api/products/{id}/publish/. The handler's result is rendered
// with 200, or as a Response chooses; its errors are answered as a hook's.
// Unlike create and update, an action runs outside a transaction: wrap its
// writes in painless.Atomic.
type Action struct {
	// Name is the URL segment and the Context's Action, such as publish.
	Name string
	// Detail puts the action on the detail URL, /products/{id}/publish/,
	// where GetObject finds the object; otherwise it is on the list URL,
	// /products/publish/.
	Detail bool
	// Methods are the HTTP methods it answers; GET when empty.
	Methods []string
	// Handler serves the action.
	Handler func(c *Context) (any, error)
}

// ModelViewSet serves model T at a router prefix with DRF's list, create,
// retrieve, update, partial_update and destroy actions. Embed it in a
// struct, configure it with a Meta method, and pass a pointer to
// Router.Register:
//
//	type ProductViewSet struct {
//	    rest.ModelViewSet[catalog.Product]
//	}
//
//	func (v *ProductViewSet) Meta() rest.Meta {
//	    return rest.Meta{Serializer: &ProductSerializer{}}
//	}
//
// Methods defined on the outer struct override ModelViewSet's, as methods
// do in a DRF subclass: GetObject calls the outer GetQueryset, and
// v.ModelViewSet.GetQueryset(c) is super().get_queryset(). The hooks are
// Meta, GetQueryset, GetSerializer, GetObject, PerformCreate, PerformUpdate
// and PerformDestroy; Register reports a method with a hook's name but
// another signature, or a name that looks like a misspelled hook. One viewset
// value serves every request at once, so it must not keep per-request
// state; that lives in the Context.
type ModelViewSet[T any] struct {
	res     *resource[T] // set by Router.Register
	options []Option     // from Resource
}

// Meta returns the default configuration: every field serialized, looked
// up by id. A viewset overrides it by defining its own Meta method.
func (*ModelViewSet[T]) Meta() Meta { return Meta{} }

// GetQueryset returns the rows the viewset serves, like DRF's
// get_queryset: every row of T. Override it to narrow them, such as to the
// signed-in user's; lists and GetObject both use it.
func (*ModelViewSet[T]) GetQueryset(c *Context) *painless.QuerySet[T] {
	return painless.Objects[T](c.DB)
}

// GetSerializer returns the serializer for the request, like DRF's
// get_serializer: Meta's Serializer, or one of every field. Override it to
// serialize some actions differently, such as by c.Action.
func (v *ModelViewSet[T]) GetSerializer(c *Context) any {
	if v.res == nil {
		return &ModelSerializer[T]{}
	}
	return v.res.serializer
}

// GetObject returns the object a detail URL names, like DRF's get_object:
// the row of GetQueryset whose LookupField equals the URL's lookup value. It
// returns a 404 error when there is none: {"detail": "Not found."} when
// the value can't be one of the field's values, such as "abc" for an id,
// and {"detail": "No Product matches the given query."} otherwise.
func (v *ModelViewSet[T]) GetObject(c *Context) (*T, error) {
	r := v.res
	if r == nil {
		return nil, fmt.Errorf("painless: the %s viewset is not registered with a Router", reflect.TypeFor[T]().Name())
	}
	value, ok := lookupValue(r.lookup, c.Lookup)
	if !ok {
		return nil, NotFound()
	}
	obj, err := r.hooks.GetQueryset(c).Get(c.Request.Context(), r.lookup.Name, value)
	if errors.Is(err, painless.ErrDoesNotExist) {
		return nil, APIError{Status: 404, Detail: fmt.Sprintf("No %s matches the given query.", r.info.Name)}
	}
	if err != nil {
		return nil, err
	}
	return &obj, nil
}

// PerformCreate saves a new object, like DRF's perform_create: obj holds
// the validated input over the model's defaults. It saves obj and links the
// many-to-many ids sent, in the request's transaction. Override it to set
// fields first, then call v.ModelViewSet.PerformCreate(c, obj).
func (*ModelViewSet[T]) PerformCreate(c *Context, obj *T) error {
	return saveWithLinks(c, obj)
}

// PerformUpdate saves an updated object, like DRF's perform_update: obj is
// GetObject's object with the validated input applied. It saves every field
// and links the many-to-many ids sent.
func (*ModelViewSet[T]) PerformUpdate(c *Context, obj *T) error {
	return saveWithLinks(c, obj)
}

// PerformDestroy deletes the object, like DRF's perform_destroy. Rows that
// a protect foreign key still points to make it fail, answered with 409.
func (*ModelViewSet[T]) PerformDestroy(c *Context, obj *T) error {
	return painless.Delete(c.Request.Context(), c.DB, obj)
}

// manyToManySetter is implemented by painless.ManyToMany[T].
type manyToManySetter interface {
	Set(ctx context.Context, db painless.DB, ids ...int64) error
}

// saveWithLinks saves obj and sets the many-to-many links the request sent.
func saveWithLinks[T any](c *Context, obj *T) error {
	ctx := c.Request.Context()
	if err := painless.Save(ctx, c.DB, obj); err != nil {
		return err
	}
	v := reflect.ValueOf(obj).Elem()
	for _, fv := range c.manyToMany {
		m2m := v.FieldByIndex(fv.field.Index).Addr().Interface().(manyToManySetter)
		if err := m2m.Set(ctx, c.DB, fv.value.([]int64)...); err != nil {
			return err
		}
	}
	return nil
}

// ReadOnlyModelViewSet serves model T with only the list and retrieve
// actions, like DRF's ReadOnlyModelViewSet; other methods get 405. Embed it
// as ModelViewSet is embedded.
type ReadOnlyModelViewSet[T any] struct {
	ModelViewSet[T]
}

// readOnly marks ReadOnlyModelViewSet and the types that embed it.
func (*ReadOnlyModelViewSet[T]) readOnly() {}

type readOnlyViewSet interface{ readOnly() }

// viewHooks are the viewset methods the actions call. Called on the outer
// viewset, they run its overrides.
type viewHooks[T any] interface {
	Meta() Meta
	GetQueryset(c *Context) *painless.QuerySet[T]
	GetSerializer(c *Context) any
	GetObject(c *Context) (*T, error)
	PerformCreate(c *Context, obj *T) error
	PerformUpdate(c *Context, obj *T) error
	PerformDestroy(c *Context, obj *T) error
}

// viewSet is implemented by a pointer to ModelViewSet[T] and to every type
// that embeds it.
type viewSet interface {
	bind(outer any, prefix string, options []Option) (endpoint, []problem)
}

// endpoint is what the router needs from a registered viewset, whatever its
// model.
type endpoint interface {
	// allows reports whether the viewset serves a built-in action.
	allows(action string) bool
	// extraActions returns the viewset's extra actions.
	extraActions() []Action
	list(c *Context) (any, error)
	retrieve(c *Context) (any, error)
	create(c *Context) (any, error)
	update(c *Context) (any, error)
	partialUpdate(c *Context) (any, error)
	destroy(c *Context) (any, error)
}

// resource is a registered viewset of model T: its hooks and its
// configuration, worked out once by Register.
type resource[T any] struct {
	name       string // the viewset's type name, for messages
	hooks      viewHooks[T]
	info       *painless.ModelInfo
	meta       Meta // Meta with the options applied
	serializer any  // Meta's Serializer, or one of every field
	lookup     *painless.Field
	readOnly   bool
	allowed    map[string]bool // the built-in actions Allow permits; nil for every one
}

// bind ties the embedded ModelViewSet to outer, the user's viewset, and
// works out its configuration: Meta, then the viewset's options from
// Resource, then options, the ones given to Register at prefix.
func (v *ModelViewSet[T]) bind(outer any, prefix string, options []Option) (endpoint, []problem) {
	name := typeName(reflect.TypeOf(outer))
	if v.res != nil {
		return nil, []problem{{name, fmt.Sprintf(
			"this viewset value is already registered; give each prefix its own value, such as &%s{}", name)}}
	}
	if problems := checkMethods(name, reflect.TypeOf(outer), viewSetHooks[T](), nil); len(problems) > 0 {
		return nil, problems
	}
	hooks, ok := outer.(viewHooks[T])
	if !ok {
		return nil, []problem{{name, "one of its hook methods doesn't have ModelViewSet's signature"}}
	}
	info, err := painless.Info[T]()
	if err != nil {
		return nil, []problem{{name, err.Error()}}
	}
	_, readOnly := outer.(readOnlyViewSet)
	r := &resource[T]{name: name, hooks: hooks, info: info, readOnly: readOnly, meta: hooks.Meta()}
	metaObj, optionObj := name+".Meta", fmt.Sprintf("Register(%q)", prefix)
	if v.options != nil {
		metaObj = optionObj // a Resource has no Meta of its own
	}
	allOptions := append(slices.Clone(v.options), options...)
	allowed, problems := applyOptions(optionObj, &r.meta, allOptions)
	r.allowed = allowed
	report := func(format string, args ...any) {
		problems = append(problems, problem{metaObj, fmt.Sprintf(format, args...)})
	}

	r.serializer = r.meta.Serializer
	if r.serializer == nil {
		r.serializer = &ModelSerializer[T]{}
	}
	switch s := r.serializer.(type) {
	case modelSerializer:
		plan, ps := planFor(s)
		problems = append(problems, ps...)
		if plan != nil && plan.info != info {
			report("Serializer %s serializes %s, not %s", plan.name, plan.info.Label(), info.Label())
		}
	case Serializer[T]:
	default:
		report("Serializer %T is not a serializer; embed rest.ModelSerializer[%s] in it, or implement rest.Serializer[%s]",
			s, info.Name, info.Name)
	}

	lookup := r.meta.LookupField
	if lookup == "" {
		lookup = "id"
	}
	switch f := info.Field(lookup); {
	case f == nil:
		report("LookupField %q is not a field of %s", lookup, info.Label())
	case lookupKind(f) == "":
		report("LookupField %q is a %s field; use an integer, string or foreign key field", lookup, f.Type)
	default:
		r.lookup = f
	}
	problems = append(problems, checkFieldLists(metaObj, optionObj, r.meta, allOptions, info)...)
	var actionProblems []problem
	r.meta.Actions, actionProblems = checkActions(metaObj, r.meta.Actions)
	problems = append(problems, actionProblems...)
	if len(problems) > 0 {
		return nil, problems
	}
	v.res = r
	return r, nil
}

// builtInActions are the names DRF's ModelViewSet routes itself, which an
// extra action can't take.
var builtInActions = []string{"list", "create", "retrieve", "update", "partial_update", "destroy"}

// actionNamePattern is what an action's name may be: one URL segment.
var actionNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// checkActions reports mistakes in a viewset's extra actions. It returns a
// copy of them with each one's methods in upper case, GET when none are
// given.
func checkActions(obj string, given []Action) ([]Action, []problem) {
	actions := slices.Clone(given)
	var problems []problem
	report := func(a Action, format string, args ...any) {
		problems = append(problems, problem{fmt.Sprintf("%s: action %q", obj, a.Name), fmt.Sprintf(format, args...)})
	}
	seen := map[string]bool{}
	for i, a := range actions {
		switch {
		case !actionNamePattern.MatchString(a.Name):
			report(a, "the name must be letters, digits, _ and -, as one URL segment")
		case slices.Contains(builtInActions, a.Name):
			report(a, "the name is ModelViewSet's own %s action", a.Name)
		case seen[a.Name]:
			report(a, "another action has the same name")
		}
		seen[a.Name] = true
		if a.Handler == nil {
			report(a, "Handler is nil")
		}
		actions[i].Methods = slices.Clone(a.Methods)
		if len(a.Methods) == 0 {
			actions[i].Methods = []string{http.MethodGet}
		}
		for j, m := range actions[i].Methods {
			upper := strings.ToUpper(m)
			if _, ok := methodActions[upper]; !ok {
				report(a, "method %q is not one of GET, POST, PUT, PATCH, DELETE", m)
			}
			actions[i].Methods[j] = upper
		}
	}
	return actions, problems
}

// lookupKind says how a lookup value is read for field f: "int", "string",
// or "" when f can't be a LookupField.
func lookupKind(f *painless.Field) string {
	switch f.Type {
	case schema.TypeAuto, schema.TypeBigInt, schema.TypeInteger, schema.TypeSmallInt, schema.TypeForeignKey:
		return "int"
	case schema.TypeVarchar, schema.TypeText:
		return "string"
	default:
		return ""
	}
}

// lookupValue converts a URL lookup value to field f's type. It reports
// false when the value can't be one of the field's values, which DRF
// answers with a bare 404.
func lookupValue(f *painless.Field, s string) (any, bool) {
	if lookupKind(f) == "string" {
		return s, true
	}
	bits := 64
	switch f.Type {
	case schema.TypeInteger:
		bits = 32
	case schema.TypeSmallInt:
		bits = 16
	}
	n, err := strconv.ParseInt(s, 10, bits)
	if err != nil {
		return nil, false
	}
	return n, true
}

func (r *resource[T]) allows(action string) bool {
	if r.allowed != nil && !r.allowed[action] {
		return false
	}
	switch action {
	case "list", "retrieve":
		return true
	default:
		return !r.readOnly
	}
}

func (r *resource[T]) extraActions() []Action { return r.meta.Actions }

// list serves GET on the list URL: every row of GetQueryset, in its order,
// or by primary key when it has none, so pages are stable.
func (r *resource[T]) list(c *Context) (any, error) {
	s, err := r.serializerFor(c)
	if err != nil {
		return nil, err
	}
	qs := r.hooks.GetQueryset(c)
	if !qs.Ordered() {
		qs = qs.OrderBy("id")
	}
	objs, err := qs.PrefetchRelated(s.prefetch()...).All(c.Request.Context())
	if err != nil {
		return nil, err
	}
	out := make([]any, len(objs))
	for i := range objs {
		if out[i], err = s.represent(c, &objs[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// retrieve serves GET on the detail URL.
func (r *resource[T]) retrieve(c *Context) (any, error) {
	obj, err := r.hooks.GetObject(c)
	if err != nil {
		return nil, err
	}
	s, err := r.serializerFor(c)
	if err != nil {
		return nil, err
	}
	return s.represent(c, obj)
}

// objectSerializer is the serializer of one request: a ModelSerializer's
// plan, or a hand-written Serializer.
type objectSerializer[T any] interface {
	// prefetch returns the many-to-many fields a list should prefetch.
	prefetch() []string
	represent(c *Context, obj *T) (any, error)
	// write validates input and applies it to obj, whose id is 0 for a new
	// object.
	write(c *Context, input map[string]any, obj *T, partial bool) error
}

// serializerFor returns the serializer GetSerializer gives for the request.
// One that can't serialize T is a mistake in the program, so a 500.
func (r *resource[T]) serializerFor(c *Context) (objectSerializer[T], error) {
	s := r.hooks.GetSerializer(c)
	switch s := s.(type) {
	case modelSerializer:
		plan, problems := planFor(s)
		if len(problems) > 0 {
			return nil, fmt.Errorf("painless: %s.GetSerializer returned a misconfigured serializer: %w", r.name, problemsError(problems))
		}
		if plan.info != r.info {
			return nil, fmt.Errorf("painless: %s.GetSerializer returned %s, which serializes %s, not %s",
				r.name, plan.name, plan.info.Label(), r.info.Label())
		}
		return &modelWriter[T]{r: r, plan: plan, value: reflect.ValueOf(s)}, nil
	case Serializer[T]:
		return customWriter[T]{s}, nil
	default:
		return nil, fmt.Errorf("painless: %s.GetSerializer returned %T, which is not a serializer", r.name, s)
	}
}

// modelWriter serializes with a ModelSerializer.
type modelWriter[T any] struct {
	r     *resource[T]
	plan  *serializerPlan
	value reflect.Value // the serializer, whose hooks are called
}

func (m *modelWriter[T]) prefetch() []string { return m.plan.manyToManyOutput() }

func (m *modelWriter[T]) represent(c *Context, obj *T) (any, error) { return m.plan.represent(c, obj) }

// customWriter serializes with a hand-written Serializer.
type customWriter[T any] struct {
	s Serializer[T]
}

func (customWriter[T]) prefetch() []string { return nil }

func (w customWriter[T]) represent(c *Context, obj *T) (any, error) {
	return w.s.ToRepresentation(c, obj)
}

// write passes the request's JSON object to ToInternal, encoded again: the
// body was decoded to check it is an object, as DRF's Serializer requires.
func (w customWriter[T]) write(c *Context, input map[string]any, obj *T, _ bool) error {
	data, err := renderJSON(input)
	if err != nil {
		return err
	}
	c.manyToMany = nil
	return w.s.ToInternal(c, data, obj)
}

// create serves POST on the list URL: it validates the body, then saves the
// object with PerformCreate, all in one transaction.
func (r *resource[T]) create(c *Context) (any, error) {
	s, err := r.serializerFor(c)
	if err != nil {
		return nil, err
	}
	input, err := requestObject(c)
	if err != nil {
		return nil, err
	}
	var out any
	err = painless.Atomic(c.Request.Context(), c.DB, func(tx painless.DB) error {
		c.DB = tx
		obj := painless.New[T]()
		if err := s.write(c, input, &obj, false); err != nil {
			return err
		}
		if err := r.hooks.PerformCreate(c, &obj); err != nil {
			return err
		}
		out, err = s.represent(c, &obj)
		return err
	})
	return out, r.uniqueError(err)
}

// update serves PUT on the detail URL, where every required field must be
// sent.
func (r *resource[T]) update(c *Context) (any, error) { return r.change(c, false) }

// partialUpdate serves PATCH on the detail URL: only the fields sent are
// validated and saved.
func (r *resource[T]) partialUpdate(c *Context) (any, error) { return r.change(c, true) }

// change validates the body against GetObject's object and saves it with
// PerformUpdate, all in one transaction.
func (r *resource[T]) change(c *Context, partial bool) (any, error) {
	var out any
	err := painless.Atomic(c.Request.Context(), c.DB, func(tx painless.DB) error {
		c.DB = tx
		obj, err := r.hooks.GetObject(c)
		if err != nil {
			return err
		}
		s, err := r.serializerFor(c)
		if err != nil {
			return err
		}
		input, err := requestObject(c)
		if err != nil {
			return err
		}
		if err := s.write(c, input, obj, partial); err != nil {
			return err
		}
		if err := r.hooks.PerformUpdate(c, obj); err != nil {
			return err
		}
		out, err = s.represent(c, obj)
		return err
	})
	return out, r.uniqueError(err)
}

// destroy serves DELETE on the detail URL.
func (r *resource[T]) destroy(c *Context) (any, error) {
	return nil, painless.Atomic(c.Request.Context(), c.DB, func(tx painless.DB) error {
		c.DB = tx
		obj, err := r.hooks.GetObject(c)
		if err != nil {
			return err
		}
		return r.hooks.PerformDestroy(c, obj)
	})
}

// requestObject reads the request body as the JSON object a serializer
// validates.
func requestObject(c *Context) (map[string]any, error) {
	data, err := readData(c.Request)
	if err != nil {
		return nil, err
	}
	return asObject(data)
}

// write validates input and applies it to obj, whose id is 0 for a new
// object, in DRF's order: each field, then its Validate<Field> hook; once
// every field is valid, the unique_together sets, then the serializer's
// Validate. Many-to-many ids go to the Context, for Perform* to link once
// obj is saved.
func (m *modelWriter[T]) write(c *Context, input map[string]any, obj *T, partial bool) error {
	v := reflect.ValueOf(obj).Elem()
	id := v.FieldByIndex(m.r.info.Field("id").Index).Int()
	values, err := m.plan.toInternal(c, input, partial, id)
	invalid, isInvalid := err.(*ValidationErrors)
	if err != nil && !isInvalid {
		return err
	}
	if invalid == nil {
		invalid = &ValidationErrors{}
	}
	if values, err = m.plan.runFieldHooks(c, m.value, values, invalid); err != nil {
		return err
	}
	if len(invalid.Fields) > 0 || len(invalid.Messages) > 0 {
		return invalid
	}
	c.manyToMany = nil
	for _, fv := range values {
		if fv.field.Type == schema.TypeManyToMany {
			c.manyToMany = append(c.manyToMany, fv)
			continue
		}
		if err := setField(v, fv); err != nil {
			return err
		}
	}
	if err := m.plan.checkUniqueTogether(c, v, id); err != nil {
		return err
	}
	return m.plan.runValidate(c, m.value, obj)
}

// uniqueViolation is Postgres's SQLSTATE for a broken unique constraint.
const uniqueViolation = "23505"

// uniqueError turns a unique violation that Postgres caught on this model's
// table, such as when two requests create the same title at once, into the
// 400 the checks before saving give.
func (r *resource[T]) uniqueError(err error) error {
	var ie *painless.IntegrityError
	if !errors.As(err, &ie) || ie.Err.Code != uniqueViolation || ie.Table != r.info.Table {
		return err
	}
	if len(ie.Fields) == 1 {
		if f := r.info.Field(ie.Fields[0]); f != nil && f.Unique {
			return FieldError(f.Name, uniqueMessage(r.info, f))
		}
	}
	for _, set := range r.info.UniqueTogether {
		if len(set) == len(ie.Fields) && !slices.ContainsFunc(set, func(n string) bool { return !slices.Contains(ie.Fields, n) }) {
			return ValidationError(uniqueTogetherMessage(set))
		}
	}
	return err
}
