package rest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/schema"
)

// allFieldsName is DRF's fields = '__all__'.
const allFieldsName = "__all__"

// ModelSerializer serializes model T from its field information, like DRF's
// ModelSerializer. Embed it, with DRF's class Meta options as its tag:
//
//	type ProductSerializer struct {
//	    rest.ModelSerializer[catalog.Product] `fields:"__all__" read_only_fields:"in_stock"`
//	}
//
// The options are model field names, such as in_stock or category,
// separated by commas:
//   - fields: the fields to include, in output order. __all__, or no fields
//     tag, means every field: id, then the declared fields, then the
//     other fields in declaration order, then foreign keys, then
//     many-to-many fields, as DRF orders them.
//   - exclude: fields left out of every field. It can't be combined with
//     fields.
//   - read_only_fields: output but never written from input. id, auto_now
//     and auto_now_add fields are always read-only.
//   - write_only_fields: written from input but never output.
//
// Validation hooks are methods, like DRF's validate_<field> and validate,
// and raise a ValidationError or FieldError to refuse the input:
//
//	// The value has the field's Go type ([]int64 for a many-to-many field).
//	// The value returned is the one stored.
//	func (s *ProductSerializer) ValidateTitle(r *rest.Request, title string) string
//	// Checks the object with the input applied, once every field is valid.
//	func (s *ProductSerializer) Validate(r *rest.Request, p *catalog.Product)
//
// Errors raised by ValidateTitle go under title, and those raised by
// Validate under non_field_errors, unless they name fields. Handler reports
// a hook with another signature, a Validate<Field> naming no field the
// serializer writes, names that look like misspelled hooks, and mistakes in
// the tag.
//
// Read-only declared fields, such as
// CategoryName rest.CharField `source:"category.name" read_only:"true"`,
// add keys that read through foreign keys; see CharField.
//
// Its JSON keys are the field names. A foreign key is its related id and a
// many-to-many field a list of ids, like DRF's PrimaryKeyRelatedField, a
// datetime is ISO 8601 in UTC and a date YYYY-MM-DD, as DRF prints them. A
// serializer keeps no state: one value serves every request.
type ModelSerializer[T any] struct{}

// modelInfo returns T's field information, and marks ModelSerializer and the
// types that embed it.
func (ModelSerializer[T]) modelInfo() (*painless.ModelInfo, error) { return painless.Info[T]() }

// Serializer is implemented by hand-written serializers of model T, whose
// JSON differs from the model's fields, like DRF's plain Serializer. Name it
// in a viewset's SerializerClass field in place of a ModelSerializer:
//
//	func (ProductOut) ToRepresentation(r *rest.Request, p *catalog.Product) any {
//	    return productJSON{Name: p.Title, DisplayPrice: fmt.Sprintf("$%.2f", p.Price)}
//	}
//
//	func (ProductOut) ToInternal(r *rest.Request, p *catalog.Product) {
//	    var in productInput
//	    r.Decode(&in)
//	    if in.Name == "" {
//	        rest.Raise(rest.FieldError("name", "This field is required."))
//	    }
//	    p.Title = in.Name
//	}
//
// Errors it raises are answered as from any hook: ValidationError and
// FieldError with 400, a plain error with 500.
type Serializer[T any] interface {
	// ToRepresentation returns obj as the value rendered to JSON, such as a
	// struct with json tags.
	ToRepresentation(r *Request, obj *T) any
	// ToInternal reads the request's JSON object, r.Data, into obj: a new
	// object holding the model's defaults for create, GetObject's object
	// for update and partial_update, which r.Action names.
	ToInternal(r *Request, obj *T)
}

// modelSerializer is implemented by ModelSerializer[T] and every type that
// embeds it.
type modelSerializer interface {
	modelInfo() (*painless.ModelInfo, error)
}

// problem is one configuration mistake, reported by Router.Handler.
type problem struct {
	object  string // what is wrong, such as ProductSerializer or ProductViewSet.SerializerClass
	message string
}

func (p problem) String() string { return p.object + ": " + p.message }

// problemsError lists configuration mistakes, one per line.
type problemsError []problem

func (e problemsError) Error() string {
	lines := make([]string, len(e))
	for i, p := range e {
		lines[i] = "  " + p.String()
	}
	return "painless: the API is misconfigured:\n" + strings.Join(lines, "\n")
}

// serializerField is one field a ModelSerializer reads or writes.
type serializerField struct {
	*painless.Field
	readOnly  bool
	writeOnly bool
	hook      string // the name of its Validate<Field> method, if the serializer has one
}

// serializerPlan is what a ModelSerializer does, worked out once from its
// type and tag.
type serializerPlan struct {
	name     string // the serializer's type name, for messages
	info     *painless.ModelInfo
	fields   []serializerField // the model fields it reads or writes, in output order
	output   []outputItem      // what it outputs, in order
	validate bool              // the serializer has a Validate method
}

// outputItem is one key of a serializer's output: a declared field, or else
// the model field at an index of the plan's fields.
type outputItem struct {
	declared *declaredSpec
	field    int
}

// plans caches a plan per serializer type, for the serializers GetSerializer
// returns per request.
var plans sync.Map // reflect.Type → *serializerPlan

// planFor returns the plan of a ModelSerializer, or the problems in its
// configuration.
func planFor(s modelSerializer) (*serializerPlan, []problem) {
	t := reflect.TypeOf(s)
	if p, ok := plans.Load(t); ok {
		return p.(*serializerPlan), nil
	}
	p, problems := newPlan(typeName(t), s)
	if len(problems) > 0 {
		return nil, problems
	}
	actual, _ := plans.LoadOrStore(t, p)
	return actual.(*serializerPlan), nil
}

// packagePath matches the package path before a type name, such as
// github.com/Samarthegde/go-painless/rest. in a generic type's arguments.
var packagePath = regexp.MustCompile(`(?:[\w.-]+/)*[\w-]+\.`)

// typeName names a type as its user wrote it, without packages or a
// pointer: ProductSerializer, or ModelSerializer[Tag].
func typeName(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	name := t.Name()
	if base, args, ok := strings.Cut(name, "["); ok {
		name = base + "[" + packagePath.ReplaceAllString(args, "")
	}
	return name
}

func newPlan(name string, s modelSerializer) (*serializerPlan, []problem) {
	info, err := s.modelInfo()
	if err != nil {
		return nil, []problem{{name, err.Error()}}
	}
	t := reflect.TypeOf(s)
	tag, _ := embeddedTag(t, "ModelSerializer")
	values, problems := readTag(name, tag, serializerKeys)
	report := func(format string, args ...any) {
		problems = append(problems, problem{name, fmt.Sprintf(format, args...)})
	}
	declared, ps := declaredFields(name, t, info)
	problems = append(problems, ps...)
	declaredByKey := map[string]*declaredSpec{}
	for _, d := range declared {
		declaredByKey[d.key] = d
	}
	isModelName := func(n string) bool { return declaredByKey[n] == nil }

	fieldsList, hasFields := values["fields"]
	fields := splitList(fieldsList)
	useAll := !hasFields || slices.Equal(fields, []string{allFieldsName})
	switch {
	case hasFields && len(fields) == 0:
		report("fields is empty; list field names, or use __all__")
	case !useAll && slices.Contains(fields, allFieldsName):
		report("fields can't combine __all__ with field names")
	}
	excludeList := splitList(values["exclude"])
	if hasFields && len(excludeList) > 0 {
		report("Cannot set both 'fields' and 'exclude' options on serializer %s.", name)
	}
	for _, n := range excludeList {
		if !isModelName(n) {
			report("Cannot both declare the field '%s' and include it in the %s 'exclude' option. Remove the field.", n, name)
		}
	}
	names := slices.DeleteFunc(slices.Clone(fields), func(n string) bool { return n == allFieldsName })
	_, ps = fieldNames(name, "fields", slices.DeleteFunc(slices.Clone(names), func(n string) bool { return !isModelName(n) }), info)
	problems = append(problems, ps...)
	exclude, ps := fieldNames(name, "exclude", slices.DeleteFunc(slices.Clone(excludeList), func(n string) bool { return !isModelName(n) }), info)
	problems = append(problems, ps...)
	if useAll {
		// DRF's default order: the primary key, the declared fields, then
		// the model's other fields. A declared field replaces the model
		// field of its name.
		names = nil
		order := defaultFieldOrder(info)
		if len(order) > 0 && order[0].PrimaryKey && isModelName(order[0].Name) {
			if !exclude[order[0].Name] {
				names = append(names, order[0].Name)
			}
			order = order[1:]
		}
		for _, d := range declared {
			names = append(names, d.key)
		}
		for _, f := range order {
			if !exclude[f.Name] && isModelName(f.Name) {
				names = append(names, f.Name)
			}
		}
	} else {
		for _, d := range declared {
			if !slices.Contains(names, d.key) {
				report("The field '%s' was declared on serializer %s, but has not been included in the 'fields' option.", d.key, name)
			}
		}
	}
	readOnlyList := splitList(values["read_only_fields"])
	readOnly, ps := fieldNames(name, "read_only_fields", readOnlyList, info)
	problems = append(problems, ps...)
	writeOnly, ps := fieldNames(name, "write_only_fields", splitList(values["write_only_fields"]), info)
	problems = append(problems, ps...)
	for _, n := range readOnlyList {
		if writeOnly[n] {
			report("%q can't be in both read_only_fields and write_only_fields", n)
		}
	}

	p := &serializerPlan{name: name, info: info}
	for _, n := range names {
		if d := declaredByKey[n]; d != nil {
			p.output = append(p.output, outputItem{declared: d})
			continue
		}
		f := info.Field(n)
		if f == nil {
			continue // reported above
		}
		if !supportedType(f.Type) {
			problems = append(problems, problem{name, fmt.Sprintf(
				"field %s of %s has type %s, which serializers don't support", n, info.Label(), f.Type)})
			continue
		}
		// Django marks the primary key and auto_now(_add) fields not
		// editable, which DRF makes read-only.
		ro := readOnly[n] || f.PrimaryKey || f.AutoNow || f.AutoNowAdd
		p.fields = append(p.fields, serializerField{Field: f, readOnly: ro, writeOnly: writeOnly[n] && !ro})
		if !p.fields[len(p.fields)-1].writeOnly {
			p.output = append(p.output, outputItem{field: len(p.fields) - 1})
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	if t.Kind() != reflect.Pointer {
		return nil, []problem{{name, fmt.Sprintf("pass a pointer to the serializer, such as &%s{}", name)}}
	}
	return p, p.findHooks(t)
}

// defaultFieldOrder is DRF's order for fields = '__all__': the primary key,
// the other fields without relations, then foreign keys, then many-to-many
// fields, each in declaration order.
func defaultFieldOrder(info *painless.ModelInfo) []*painless.Field {
	var pk, plain, fks, m2m []*painless.Field
	for _, f := range info.Fields {
		switch {
		case f.PrimaryKey:
			pk = append(pk, f)
		case f.Type == schema.TypeForeignKey:
			fks = append(fks, f)
		case f.Type == schema.TypeManyToMany:
			m2m = append(m2m, f)
		default:
			plain = append(plain, f)
		}
	}
	return slices.Concat(pk, plain, fks, m2m)
}

// manyToManyOutput returns the names of the many-to-many fields the plan
// outputs, to prefetch for a list in one query each.
func (p *serializerPlan) manyToManyOutput() []string {
	var names []string
	for _, f := range p.fields {
		if f.Type == schema.TypeManyToMany && !f.writeOnly {
			names = append(names, f.Name)
		}
	}
	return names
}

// selectRelated returns the SelectRelated paths the declared fields'
// sources follow, for a list to load in the same query.
func (p *serializerPlan) selectRelated() []string {
	var paths []string
	for _, o := range p.output {
		if o.declared == nil {
			continue
		}
		if path := o.declared.selectRelated(); path != "" && !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	return paths
}

// represent returns the JSON object of obj, a pointer to a model struct:
// DRF's to_representation.
func (p *serializerPlan) represent(r *Request, obj any) (object, error) {
	v := reflect.ValueOf(obj).Elem()
	out := make(object, 0, len(p.output))
	fetched := map[string]reflect.Value{} // related rows the declared fields read
	for _, o := range p.output {
		if d := o.declared; d != nil {
			val, err := d.value(r, v, fetched)
			if err != nil {
				return nil, fmt.Errorf("painless: serializing %s's %s: %w", p.name, d.key, err)
			}
			out = append(out, member{d.key, val})
			continue
		}
		f := p.fields[o.field]
		val, err := representField(r, f.Field, v.FieldByIndex(f.Index))
		if err != nil {
			return nil, fmt.Errorf("painless: serializing %s.%s: %w", p.info.Label(), f.Name, err)
		}
		out = append(out, member{f.Name, val})
	}
	return out, nil
}

// object is a JSON object that keeps its keys in order, as DRF's ReturnDict
// does.
type object []member

type member struct {
	key   string
	value any
}

// MarshalJSON writes the members in order, leaving <, > and & unescaped
// like the rest of the response.
func (o object) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	buf.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			buf.WriteByte(',')
		}
		if err := enc.Encode(m.key); err != nil {
			return nil, err
		}
		buf.Truncate(buf.Len() - 1) // the newline Encode adds
		buf.WriteByte(':')
		if err := enc.Encode(m.value); err != nil {
			return nil, err
		}
		buf.Truncate(buf.Len() - 1)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}
