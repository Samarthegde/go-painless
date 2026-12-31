package rest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strconv"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/schema"
)

// Action declares an extra route on a viewset, like a method decorated with
// DRF's @action. It is a blank field of the viewset, with the decorator's
// arguments as tags:
//
//	type ProductViewSet struct {
//	    rest.ModelViewSet[catalog.Product]
//	    _ rest.Action `action:"Publish" detail:"true" methods:"post"` // @action(detail=True, methods=["post"])
//	}
//
//	func (v *ProductViewSet) Publish(r *rest.Request) rest.Response
//
// serves POST /api/products/{id}/publish/. action names the method; the URL
// segment and the Request's Action are its snake_case name, such as
// mark_sold for MarkSold. detail puts the route on the detail URL, where
// GetObject finds the object; it is false by default, for the list URL,
// /api/products/publish/. methods are the HTTP methods it answers, get when
// absent. The method's Response is sent with 200 unless it sets another
// Status, and errors it raises are answered as a hook's. Unlike create and
// update, an action runs outside a transaction: wrap its writes in
// painless.Atomic.
type Action struct{}

// QuerySet is what GetQueryset returns: a go-painless QuerySet of T, such as
// painless.Objects[T](r.DB).Filter("in_stock", true).
type QuerySet[T any] = *painless.QuerySet[T]

// ModelViewSet serves model T at a router prefix with DRF's list, create,
// retrieve, update, partial_update and destroy actions. Embed it in a
// struct, and pass a pointer to Router.Register:
//
//	type ProductViewSet struct {
//	    rest.ModelViewSet[catalog.Product] `lookup_field:"slug" http_method_names:"get,post"`
//	    SerializerClass ProductSerializer // serializer_class = ProductSerializer
//	}
//
// The tag holds DRF's class attributes: lookup_field (id by default), the
// field detail URLs look up, an integer, string or foreign key field;
// http_method_names, the methods served, every one by default; and the
// filter options filterset_fields, search_fields, ordering_fields and
// ordering. SerializerClass is serializer_class: a type embedding
// ModelSerializer for the viewset's model, or one implementing Serializer.
// Without it, every field of the model is serialized. PaginationClass is
// pagination_class, with the class's attributes as tags, such as
// PaginationClass rest.PageNumberPagination `page_size:"50"`; without it,
// Settings.DefaultPaginationClass applies. Action fields declare extra
// actions.
//
// Methods defined on the outer struct override ModelViewSet's, as methods
// do in a DRF subclass: GetObject calls the outer GetQueryset, and
// v.ModelViewSet.GetQueryset(r) is super().get_queryset(). The hooks are
// GetQueryset, GetSerializer, GetObject, PerformCreate, PerformUpdate and
// PerformDestroy. Handler reports a method with a hook's name but another
// signature, a name that looks like a misspelled hook, and mistakes in the
// tags. Hooks stop a request by raising an error with Raise. One viewset
// value serves every request at once, so it must not keep per-request
// state; that lives in the Request.
type ModelViewSet[T any] struct {
	res     *resource[T] // set by Router.Register
	options []Option     // from Resource
}

// GetQueryset returns the rows the viewset serves, like DRF's
// get_queryset: every row of T. Override it to narrow them, such as to the
// signed-in user's; lists and GetObject both use it.
func (*ModelViewSet[T]) GetQueryset(r *Request) QuerySet[T] {
	return painless.Objects[T](r.DB)
}

// GetSerializer returns the serializer for the request, like DRF's
// get_serializer: the SerializerClass field's, or one of every field.
// Override it to serialize some actions differently, such as by r.Action.
func (v *ModelViewSet[T]) GetSerializer(r *Request) any {
	if v.res == nil {
		return &ModelSerializer[T]{}
	}
	return v.res.serializer
}

// GetObject returns the object a detail URL names, like DRF's get_object:
// the row of GetQueryset whose lookup field equals the URL's lookup value. It
// raises a 404 when there is none: {"detail": "Not found."} when the value
// can't be one of the field's values, such as "abc" for an id, and
// {"detail": "No Product matches the given query."} otherwise.
func (v *ModelViewSet[T]) GetObject(r *Request) *T {
	res := v.res
	if res == nil {
		Raise(fmt.Errorf("painless: the %s viewset is not registered with a Router", reflect.TypeFor[T]().Name()))
	}
	given, ok := r.Kwargs[res.lookup.Name]
	if !ok {
		Raise(fmt.Errorf("painless: %s.GetObject needs the URL's %s; call it from a detail route", res.name, res.lookup.Name))
	}
	value, ok := lookupValue(res.lookup, given)
	if !ok {
		Raise(NotFound())
	}
	obj, err := res.filterQueryset(r, res.hooks.GetQueryset(r)).Get(r.Context(), res.lookup.Name, value)
	if errors.Is(err, painless.ErrDoesNotExist) {
		Raise(APIError{Status: http.StatusNotFound, Detail: fmt.Sprintf("No %s matches the given query.", res.info.Name)})
	}
	Check(err)
	return &obj
}

// PerformCreate saves a new object, like DRF's perform_create: obj holds
// the validated input over the model's defaults. It saves obj and links the
// many-to-many ids sent, in the request's transaction. Override it to set
// fields first, then call v.ModelViewSet.PerformCreate(r, obj).
func (*ModelViewSet[T]) PerformCreate(r *Request, obj *T) {
	saveWithLinks(r, obj)
}

// PerformUpdate saves an updated object, like DRF's perform_update: obj is
// GetObject's object with the validated input applied. It saves every field
// and links the many-to-many ids sent.
func (*ModelViewSet[T]) PerformUpdate(r *Request, obj *T) {
	saveWithLinks(r, obj)
}

// PerformDestroy deletes the object, like DRF's perform_destroy. Rows that
// a protect foreign key still points to make it fail, answered with 409.
func (*ModelViewSet[T]) PerformDestroy(r *Request, obj *T) {
	Delete(r, obj)
}

// manyToManySetter is implemented by painless.ManyToMany[T].
type manyToManySetter interface {
	Set(ctx context.Context, db painless.DB, ids ...int64) error
}

// saveWithLinks saves obj and sets the many-to-many links the request sent.
func saveWithLinks[T any](r *Request, obj *T) {
	Save(r, obj)
	v := reflect.ValueOf(obj).Elem()
	for _, fv := range r.manyToMany {
		m2m := v.FieldByIndex(fv.field.Index).Addr().Interface().(manyToManySetter)
		Check(m2m.Set(r.Context(), r.DB, fv.value.([]int64)...))
	}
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
	GetQueryset(r *Request) QuerySet[T]
	GetSerializer(r *Request) any
	GetObject(r *Request) *T
	PerformCreate(r *Request, obj *T)
	PerformUpdate(r *Request, obj *T)
	PerformDestroy(r *Request, obj *T)
}

// viewSet is implemented by a pointer to ModelViewSet[T] and to every type
// that embeds it.
type viewSet interface {
	bind(outer any, prefix string, options []Option, settings Settings) (endpoint, []problem)
}

// endpoint is what the router needs from a registered viewset, whatever its
// model. Its actions raise their errors.
type endpoint interface {
	// allows reports whether the viewset serves an HTTP method for an
	// action, extra or built-in.
	allows(method, action string, extra bool) bool
	// extraActions returns the viewset's extra actions.
	extraActions() []extraAction
	// lookupField returns the name of the field detail URLs look up.
	lookupField() string
	// answer returns the error to answer for err, raised while serving the
	// viewset.
	answer(err error) error
	list(r *Request) any
	retrieve(r *Request) any
	create(r *Request) any
	update(r *Request) any
	partialUpdate(r *Request) any
	destroy(r *Request) any
}

// resource is a registered viewset of model T: its hooks and its
// configuration, worked out once by Register.
type resource[T any] struct {
	name       string // the viewset's type name, for messages
	hooks      viewHooks[T]
	info       *painless.ModelInfo
	opts       viewOptions // from the tag, with Allow applied
	actions    []extraAction
	serializer any             // SerializerClass, or one of every field
	paginator  Paginator       // PaginationClass, or Settings.DefaultPaginationClass; nil lists every row
	backends   []FilterBackend // FilterBackends, or Settings.DefaultFilterBackends
	view       *View           // what the backends read
	lookup     *painless.Field
	readOnly   bool
}

// bind ties the embedded ModelViewSet to outer, the user's viewset, and
// works out its configuration: the tag, SerializerClass, PaginationClass
// and Action fields of outer, then the options from Resource, then options,
// the ones given to Register at prefix, with the router's settings as
// defaults.
func (v *ModelViewSet[T]) bind(outer any, prefix string, options []Option, settings Settings) (endpoint, []problem) {
	t := reflect.TypeOf(outer)
	name := typeName(t)
	if v.res != nil {
		return nil, []problem{{name, fmt.Sprintf(
			"this viewset value is already registered; give each prefix its own value, such as &%s{}", name)}}
	}
	info, err := painless.Info[T]()
	if err != nil {
		return nil, []problem{{name, err.Error()}}
	}
	// Every problem is collected, so Handler reports them all at once.
	problems := checkMethods(name, t, viewSetHooks[T](), nil)
	hooks, ok := outer.(viewHooks[T])
	if !ok && len(problems) == 0 {
		problems = append(problems, problem{name, "one of its hook methods doesn't have ModelViewSet's signature"})
	}
	_, readOnly := outer.(readOnlyViewSet)
	res := &resource[T]{name: name, hooks: hooks, info: info, readOnly: readOnly}
	var ps []problem
	res.opts, ps = viewSetOptions(name, t, info)
	problems = append(problems, ps...)
	allowed, ps := applyOptions(fmt.Sprintf("Register(%q)", prefix), append(slices.Clone(v.options), options...))
	problems = append(problems, ps...)
	if allowed != nil {
		res.opts.methods = allowed
	}
	var serializerProblems []problem
	res.serializer, serializerProblems = serializerClass[T](name, outer, info)
	problems = append(problems, serializerProblems...)
	res.paginator, ps = paginationClass(name, outer, settings.DefaultPaginationClass)
	problems = append(problems, ps...)
	res.backends, ps = filterBackends(name, outer, settings.DefaultFilterBackends)
	problems = append(problems, ps...)
	if len(serializerProblems) == 0 {
		res.view = newView(info, res.opts, res.serializer)
	}
	switch f := info.Field(res.opts.lookupField); {
	case f == nil:
		problems = append(problems, problem{name, fmt.Sprintf(
			"lookup_field %q is not a field of %s", res.opts.lookupField, info.Label())})
	case lookupKind(f) == "":
		problems = append(problems, problem{name, fmt.Sprintf(
			"lookup_field %q is a %s field; use an integer, string or foreign key field", res.opts.lookupField, f.Type)})
	default:
		res.lookup = f
	}
	var actionProblems []problem
	res.actions, actionProblems = viewSetActions(name, outer)
	problems = append(problems, actionProblems...)
	if len(problems) > 0 {
		return nil, problems
	}
	v.res = res
	return res, nil
}

// serializerClass returns the serializer in the SerializerClass field of
// the viewset outer, named name, or one of every field of T when it has
// none.
func serializerClass[T any](name string, outer any, info *painless.ModelInfo) (any, []problem) {
	vs := reflect.ValueOf(outer).Elem()
	f, ok := vs.Type().FieldByName("SerializerClass")
	if !ok {
		return &ModelSerializer[T]{}, nil
	}
	obj := name + ".SerializerClass"
	if f.Type.Kind() == reflect.Pointer {
		return nil, []problem{{obj, fmt.Sprintf("is a pointer, *%s; declare the serializer type itself, such as SerializerClass %s",
			typeName(f.Type), typeName(f.Type))}}
	}
	fv, err := vs.FieldByIndexErr(f.Index)
	if err != nil {
		return nil, []problem{{obj, err.Error()}}
	}
	switch s := fv.Addr().Interface().(type) {
	case modelSerializer:
		plan, problems := planFor(s)
		if len(problems) > 0 {
			return nil, problems
		}
		if plan.info != info {
			return nil, []problem{{obj, fmt.Sprintf("%s serializes %s, not %s", plan.name, plan.info.Label(), info.Label())}}
		}
		return s, nil
	case Serializer[T]:
		return s, nil
	default:
		return nil, []problem{{obj, fmt.Sprintf("%s is not a serializer; embed rest.ModelSerializer[%s] in it, or implement rest.Serializer[%s]",
			typeName(f.Type), info.Name, info.Name)}}
	}
}

// paginationClass returns the paginator in the PaginationClass field of
// the viewset outer, named name, with its tag's attributes set, or
// fallback when it has none.
func paginationClass(name string, outer any, fallback Paginator) (Paginator, []problem) {
	f, ok := reflect.TypeOf(outer).Elem().FieldByName("PaginationClass")
	if !ok {
		return fallback, nil
	}
	obj := name + ".PaginationClass"
	if f.Type.Kind() == reflect.Pointer {
		return nil, []problem{{obj, fmt.Sprintf("is a pointer, *%s; declare the class itself, such as PaginationClass %s",
			typeName(f.Type), typeName(f.Type))}}
	}
	v, problems := classAttributes(obj, f)
	p, ok := v.Interface().(Paginator)
	if !ok {
		return nil, []problem{{obj, fmt.Sprintf("%s is not a pagination class; use rest.PageNumberPagination or rest.LimitOffsetPagination, or implement rest.Paginator",
			typeName(f.Type))}}
	}
	return p, problems
}

// builtInActions are the names DRF's ModelViewSet routes itself, which an
// extra action can't take.
var builtInActions = []string{"list", "create", "retrieve", "update", "partial_update", "destroy"}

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

func (res *resource[T]) allows(method, action string, extra bool) bool {
	if res.opts.methods != nil && !res.opts.methods[method] {
		return false
	}
	return extra || action == "list" || action == "retrieve" || !res.readOnly
}

func (res *resource[T]) extraActions() []extraAction { return res.actions }

func (res *resource[T]) lookupField() string { return res.lookup.Name }

// answer turns the errors of ORM calls that are the client's doing into the
// API's errors: a unique violation on the model's table into the 400 the
// checks before saving give, and a delete refused by a protect foreign key
// into 409.
func (res *resource[T]) answer(err error) error {
	return clientError(res.uniqueError(err))
}

// filterQueryset runs the viewset's filter backends on qs, in order, like
// DRF's filter_queryset.
func (res *resource[T]) filterQueryset(r *Request, qs QuerySet[T]) QuerySet[T] {
	for _, b := range res.backends {
		f := b.FilterQueryset(r, res.view)
		qs = qs.Where(f.Where)
		if f.OrderBy != nil {
			qs = qs.OrderBy(f.OrderBy...)
		}
	}
	return qs
}

// list serves GET on the list URL: the rows of GetQueryset, filtered by the
// backends. They come in the order of the backends, else of GetQueryset's
// own OrderBy, else of the ordering tag, else of the model's Meta, else of
// the primary key, so pages are stable. With a paginator, it serves the
// page the request asks for.
func (res *resource[T]) list(r *Request) any {
	s := res.serializerFor(r)
	qs := res.hooks.GetQueryset(r)
	if _, explicit := qs.OrderedBy(); !explicit && len(res.opts.ordering) > 0 {
		qs = qs.OrderBy(res.opts.ordering...)
	}
	qs = res.filterQueryset(r, qs)
	if !qs.Ordered() {
		qs = qs.OrderBy("id")
	}
	var page *Page
	if res.paginator != nil {
		all := qs
		page = res.paginator.PaginateQueryset(r, func() int { return int(Must(all.Count(r.Context()))) })
		if page != nil {
			qs = qs.Offset(page.Offset).Limit(page.Limit)
		}
	}
	objs := Must(qs.SelectRelated(s.selectRelated()...).PrefetchRelated(s.prefetch()...).All(r.Context()))
	out := make([]any, len(objs))
	for i := range objs {
		out[i] = s.represent(r, &objs[i])
	}
	if page != nil {
		return page.Response(out)
	}
	return out
}

// retrieve serves GET on the detail URL.
func (res *resource[T]) retrieve(r *Request) any {
	obj := res.hooks.GetObject(r)
	return res.serializerFor(r).represent(r, obj)
}

// objectSerializer is the serializer of one request: a ModelSerializer's
// plan, or a hand-written Serializer. Its methods raise their errors.
type objectSerializer[T any] interface {
	// prefetch returns the many-to-many fields a list should prefetch.
	prefetch() []string
	// selectRelated returns the foreign keys a list should load in the
	// same query.
	selectRelated() []string
	represent(r *Request, obj *T) any
	// write validates input, the request's JSON object, and applies it to
	// obj, whose id is 0 for a new object.
	write(r *Request, input map[string]any, obj *T, partial bool)
}

// serializerFor returns the serializer GetSerializer gives for the request.
// One that can't serialize T is a mistake in the program, so a 500.
func (res *resource[T]) serializerFor(r *Request) objectSerializer[T] {
	switch s := res.hooks.GetSerializer(r).(type) {
	case modelSerializer:
		plan, problems := planFor(s)
		if len(problems) > 0 {
			Raise(fmt.Errorf("painless: %s.GetSerializer returned a misconfigured serializer: %w", res.name, problemsError(problems)))
		}
		if plan.info != res.info {
			Raise(fmt.Errorf("painless: %s.GetSerializer returned %s, which serializes %s, not %s",
				res.name, plan.name, plan.info.Label(), res.info.Label()))
		}
		return &modelWriter[T]{res: res, plan: plan, value: reflect.ValueOf(s)}
	case Serializer[T]:
		return customWriter[T]{s}
	default:
		Raise(fmt.Errorf("painless: %s.GetSerializer returned %T, which is not a serializer", res.name, s))
		return nil
	}
}

// modelWriter serializes with a ModelSerializer.
type modelWriter[T any] struct {
	res   *resource[T]
	plan  *serializerPlan
	value reflect.Value // the serializer, whose hooks are called
}

func (m *modelWriter[T]) prefetch() []string { return m.plan.manyToManyOutput() }

func (m *modelWriter[T]) selectRelated() []string { return m.plan.selectRelated() }

func (m *modelWriter[T]) represent(r *Request, obj *T) any { return Must(m.plan.represent(r, obj)) }

// customWriter serializes with a hand-written Serializer.
type customWriter[T any] struct {
	s Serializer[T]
}

func (customWriter[T]) prefetch() []string { return nil }

func (customWriter[T]) selectRelated() []string { return nil }

func (w customWriter[T]) represent(r *Request, obj *T) any {
	return w.s.ToRepresentation(r, obj)
}

// write leaves reading the input to ToInternal, which reads r.Data: input
// was only checked to be an object, as DRF's Serializer requires.
func (w customWriter[T]) write(r *Request, _ map[string]any, obj *T, _ bool) {
	r.manyToMany = nil
	// Messages it raises are a serializer's, so they go under
	// non_field_errors.
	if err := catch(func() { w.s.ToInternal(r, obj) }); err != nil {
		Raise(asSerializerError(err))
	}
}

// create serves POST on the list URL: it validates the body, then saves the
// object with PerformCreate, all in one transaction.
func (res *resource[T]) create(r *Request) any {
	s := res.serializerFor(r)
	input := Must(asObject(r.data()))
	var out any
	Check(painless.Atomic(r.Context(), r.DB, func(tx painless.DB) error {
		r.DB = tx
		obj := painless.New[T]()
		s.write(r, input, &obj, false)
		res.hooks.PerformCreate(r, &obj)
		out = s.represent(r, &obj)
		return nil
	}))
	return out
}

// update serves PUT on the detail URL, where every required field must be
// sent.
func (res *resource[T]) update(r *Request) any { return res.change(r, false) }

// partialUpdate serves PATCH on the detail URL: only the fields sent are
// validated and saved.
func (res *resource[T]) partialUpdate(r *Request) any { return res.change(r, true) }

// change validates the body against GetObject's object and saves it with
// PerformUpdate, all in one transaction.
func (res *resource[T]) change(r *Request, partial bool) any {
	var out any
	Check(painless.Atomic(r.Context(), r.DB, func(tx painless.DB) error {
		r.DB = tx
		obj := res.hooks.GetObject(r)
		s := res.serializerFor(r)
		input := Must(asObject(r.data()))
		s.write(r, input, obj, partial)
		res.hooks.PerformUpdate(r, obj)
		out = s.represent(r, obj)
		return nil
	}))
	return out
}

// destroy serves DELETE on the detail URL.
func (res *resource[T]) destroy(r *Request) any {
	Check(painless.Atomic(r.Context(), r.DB, func(tx painless.DB) error {
		r.DB = tx
		res.hooks.PerformDestroy(r, res.hooks.GetObject(r))
		return nil
	}))
	return nil
}

// write validates input and applies it to obj, whose id is 0 for a new
// object, in DRF's order: each field, then its Validate<Field> hook; once
// every field is valid, the unique_together sets, then the serializer's
// Validate. Many-to-many ids go to the Request, for Perform* to link once
// obj is saved.
func (m *modelWriter[T]) write(r *Request, input map[string]any, obj *T, partial bool) {
	v := reflect.ValueOf(obj).Elem()
	id := v.FieldByIndex(m.res.info.Field("id").Index).Int()
	values, err := m.plan.toInternal(r, input, partial, id)
	invalid, isInvalid := err.(*ValidationErrors)
	if err != nil && !isInvalid {
		Raise(err)
	}
	if invalid == nil {
		invalid = &ValidationErrors{}
	}
	values = m.plan.runFieldHooks(r, m.value, values, invalid)
	if len(invalid.Fields) > 0 || len(invalid.Messages) > 0 {
		Raise(invalid)
	}
	r.manyToMany = nil
	for _, fv := range values {
		if fv.field.Type == schema.TypeManyToMany {
			r.manyToMany = append(r.manyToMany, fv)
			continue
		}
		Check(setField(v, fv))
	}
	Check(m.plan.checkUniqueTogether(r, v, id))
	m.plan.runValidate(r, m.value, obj)
}

// uniqueViolation is Postgres's SQLSTATE for a broken unique constraint.
const uniqueViolation = "23505"

// uniqueError turns a unique violation that Postgres caught on this model's
// table, such as when two requests create the same title at once, into the
// 400 the checks before saving give.
func (res *resource[T]) uniqueError(err error) error {
	var ie *painless.IntegrityError
	if !errors.As(err, &ie) || ie.Err.Code != uniqueViolation || ie.Table != res.info.Table {
		return err
	}
	if len(ie.Fields) == 1 {
		if f := res.info.Field(ie.Fields[0]); f != nil && f.Unique {
			return FieldError(f.Name, uniqueMessage(res.info, f))
		}
	}
	for _, set := range res.info.UniqueTogether {
		if len(set) == len(ie.Fields) && !slices.ContainsFunc(set, func(n string) bool { return !slices.Contains(ie.Fields, n) }) {
			return FieldError(NonFieldErrors, uniqueTogetherMessage(set))
		}
	}
	return err
}
