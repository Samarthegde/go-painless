package rest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"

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
// v.ModelViewSet.GetQueryset(c) is super().get_queryset(). One viewset
// value serves every request at once, so it must not keep per-request
// state; that lives in the Context.
type ModelViewSet[T any] struct {
	res *resource[T] // set by Router.Register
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
	GetObject(c *Context) (*T, error)
	PerformCreate(c *Context, obj *T) error
	PerformUpdate(c *Context, obj *T) error
	PerformDestroy(c *Context, obj *T) error
}

// viewSet is implemented by a pointer to ModelViewSet[T] and to every type
// that embeds it.
type viewSet interface {
	bind(outer any) (endpoint, []problem)
}

// endpoint is what the router needs from a registered viewset, whatever its
// model.
type endpoint interface {
	// allows reports whether the viewset serves action.
	allows(action string) bool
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
	name     string // the viewset's type name, for messages
	hooks    viewHooks[T]
	info     *painless.ModelInfo
	plan     *serializerPlan
	lookup   *painless.Field
	readOnly bool
}

// bind ties the embedded ModelViewSet to outer, the user's viewset, and
// works out its configuration.
func (v *ModelViewSet[T]) bind(outer any) (endpoint, []problem) {
	name := typeName(reflect.TypeOf(outer))
	if v.res != nil {
		return nil, []problem{{name, fmt.Sprintf(
			"this viewset value is already registered; give each prefix its own value, such as &%s{}", name)}}
	}
	hooks, ok := outer.(viewHooks[T])
	if !ok {
		return nil, []problem{{name, "one of its Meta, GetQueryset, GetObject or Perform* methods doesn't have ModelViewSet's signature"}}
	}
	info, err := painless.Info[T]()
	if err != nil {
		return nil, []problem{{name, err.Error()}}
	}
	_, readOnly := outer.(readOnlyViewSet)
	r := &resource[T]{name: name, hooks: hooks, info: info, readOnly: readOnly}
	meta := hooks.Meta()
	var problems []problem
	report := func(format string, args ...any) {
		problems = append(problems, problem{name + ".Meta", fmt.Sprintf(format, args...)})
	}

	var serializerProblems []problem
	switch s := meta.Serializer.(type) {
	case nil:
		r.plan, serializerProblems = planFor(&ModelSerializer[T]{})
	case modelSerializer:
		r.plan, serializerProblems = planFor(s)
		if r.plan != nil && r.plan.info != info {
			report("Serializer %s serializes %s, not %s", r.plan.name, r.plan.info.Label(), info.Label())
		}
	default:
		report("Serializer %T is not a serializer; embed rest.ModelSerializer[%s] in it", s, info.Name)
	}
	problems = append(problems, serializerProblems...)

	lookup := meta.LookupField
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
	if len(problems) > 0 {
		return nil, problems
	}
	v.res = r
	return r, nil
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
	switch action {
	case "list", "retrieve":
		return true
	default:
		return !r.readOnly
	}
}

// list serves GET on the list URL: every row of GetQueryset, in its order,
// or by primary key when it has none, so pages are stable.
func (r *resource[T]) list(c *Context) (any, error) {
	qs := r.hooks.GetQueryset(c)
	if !qs.Ordered() {
		qs = qs.OrderBy("id")
	}
	objs, err := qs.PrefetchRelated(r.plan.manyToManyOutput()...).All(c.Request.Context())
	if err != nil {
		return nil, err
	}
	out := make([]any, len(objs))
	for i := range objs {
		if out[i], err = r.plan.represent(c, &objs[i]); err != nil {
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
	return r.plan.represent(c, obj)
}

// create serves POST on the list URL: it validates the body, then saves the
// object with PerformCreate, all in one transaction.
func (r *resource[T]) create(c *Context) (any, error) {
	input, err := requestObject(c)
	if err != nil {
		return nil, err
	}
	var out any
	err = painless.Atomic(c.Request.Context(), c.DB, func(tx painless.DB) error {
		c.DB = tx
		obj := painless.New[T]()
		if err := r.write(c, input, &obj, false); err != nil {
			return err
		}
		if err := r.hooks.PerformCreate(c, &obj); err != nil {
			return err
		}
		out, err = r.plan.represent(c, &obj)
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
		input, err := requestObject(c)
		if err != nil {
			return err
		}
		if err := r.write(c, input, obj, partial); err != nil {
			return err
		}
		if err := r.hooks.PerformUpdate(c, obj); err != nil {
			return err
		}
		out, err = r.plan.represent(c, obj)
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
// object. Many-to-many ids go to the Context, for Perform* to link once obj
// is saved. Then the unique_together sets are checked, as DRF does once
// every field is valid.
func (r *resource[T]) write(c *Context, input map[string]any, obj *T, partial bool) error {
	v := reflect.ValueOf(obj).Elem()
	id := v.FieldByIndex(r.info.Field("id").Index).Int()
	values, err := r.plan.toInternal(c, input, partial, id)
	if err != nil {
		return err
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
	return r.plan.checkUniqueTogether(c, v, id)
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
