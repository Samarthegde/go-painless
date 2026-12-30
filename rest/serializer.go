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

// AllFields, as SerializerMeta.Fields, includes every field of the model,
// like DRF's fields = '__all__'. It is also what an empty Fields means.
var AllFields = []string{allFieldsName}

// SerializerMeta configures a ModelSerializer, like the Meta class of DRF's
// ModelSerializer. Names are model field names, such as in_stock or
// category.
type SerializerMeta struct {
	// Fields lists the fields to include, in output order. Empty, or
	// AllFields, means every field: id, then the other fields in declaration
	// order, then foreign keys, then many-to-many fields, as DRF orders them.
	Fields []string
	// Exclude leaves fields out of the default list. It can't be combined
	// with Fields.
	Exclude []string
	// ReadOnlyFields are output but never written from input. id, auto_now
	// and auto_now_add fields are always read-only.
	ReadOnlyFields []string
	// WriteOnlyFields are written from input but never output.
	WriteOnlyFields []string
}

// ModelSerializer serializes model T from its field information, like DRF's
// ModelSerializer. Embed it and configure it with a Meta method:
//
//	type ProductSerializer struct {
//	    rest.ModelSerializer[catalog.Product]
//	}
//
//	func (ProductSerializer) Meta() rest.SerializerMeta {
//	    return rest.SerializerMeta{Fields: rest.AllFields, ReadOnlyFields: []string{"in_stock"}}
//	}
//
// Validation hooks are methods, like DRF's validate_<field> and validate:
//
//	// The value has the field's Go type ([]int64 for a many-to-many field).
//	// The value returned is the one stored.
//	func (s *ProductSerializer) ValidateTitle(c *rest.Context, title string) (string, error)
//	// Checks the object with the input applied, once every field is valid.
//	func (s *ProductSerializer) Validate(c *rest.Context, p *catalog.Product) error
//
// Register reports a hook with another signature, a Validate<Field> naming
// no field the serializer writes, and names that look like misspelled hooks.
//
// Its JSON keys are the field names. A foreign key is its related id and a
// many-to-many field a list of ids, like DRF's PrimaryKeyRelatedField, and
// a datetime is ISO 8601 in UTC, as DRF prints it. A serializer keeps no
// state: one value serves every request, and Meta must return the same
// configuration every time.
type ModelSerializer[T any] struct{}

// Meta returns the default configuration: every field. A serializer that
// embeds ModelSerializer overrides it by defining its own Meta method.
func (ModelSerializer[T]) Meta() SerializerMeta { return SerializerMeta{} }

// modelInfo returns T's field information, and marks ModelSerializer and the
// types that embed it.
func (ModelSerializer[T]) modelInfo() (*painless.ModelInfo, error) { return painless.Info[T]() }

// Serializer is implemented by hand-written serializers of model T, whose
// JSON differs from the model's fields, like DRF's plain Serializer. Put a
// value in Meta.Serializer in place of a ModelSerializer:
//
//	func (ProductOut) ToRepresentation(c *rest.Context, p *catalog.Product) (any, error) {
//	    return productJSON{Name: p.Title, DisplayPrice: fmt.Sprintf("$%.2f", p.Price)}, nil
//	}
//
//	func (ProductOut) ToInternal(c *rest.Context, data json.RawMessage, p *catalog.Product) error {
//	    var in productInput
//	    if err := json.Unmarshal(data, &in); err != nil { ... }
//	    if in.Name == "" { return rest.FieldError("name", "This field is required.") }
//	    p.Title = in.Name
//	    return nil
//	}
//
// Errors are answered as from any hook: ValidationError and FieldError with
// 400, a plain error with 500.
type Serializer[T any] interface {
	// ToRepresentation returns obj as the value rendered to JSON, such as a
	// struct with json tags.
	ToRepresentation(c *Context, obj *T) (any, error)
	// ToInternal reads the request's JSON object into obj: a new object
	// holding the model's defaults for create, GetObject's object for
	// update and partial_update, which c.Action names.
	ToInternal(c *Context, data json.RawMessage, obj *T) error
}

// modelSerializer is implemented by ModelSerializer[T] and every type that
// embeds it.
type modelSerializer interface {
	Meta() SerializerMeta
	modelInfo() (*painless.ModelInfo, error)
}

// problem is one configuration mistake, reported by Router.Handler.
type problem struct {
	object  string // what is wrong, such as ProductSerializer.Meta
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
// type and Meta.
type serializerPlan struct {
	name     string // the serializer's type name, for messages
	info     *painless.ModelInfo
	fields   []serializerField // in output order
	validate bool              // the serializer has a Validate method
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
	meta := s.Meta()
	obj := name + ".Meta"
	var problems []problem
	report := func(format string, args ...any) {
		problems = append(problems, problem{obj, fmt.Sprintf(format, args...)})
	}
	// known checks the names of one Meta list.
	known := func(list string, names []string) map[string]bool {
		set := map[string]bool{}
		for _, n := range names {
			switch {
			case info.Field(n) == nil:
				report("%s has %q, which is not a field of %s. Choices are: %s",
					list, n, info.Label(), strings.Join(info.FieldNames(), ", "))
			case set[n]:
				report("%s lists %q twice", list, n)
			}
			set[n] = true
		}
		return set
	}

	useAll := len(meta.Fields) == 0 || slices.Equal(meta.Fields, AllFields)
	if !useAll && slices.Contains(meta.Fields, allFieldsName) {
		report("Fields can't combine AllFields with field names")
	}
	if len(meta.Fields) > 0 && len(meta.Exclude) > 0 {
		report("Cannot set both 'fields' and 'exclude' options on serializer %s.", name)
	}
	names := slices.DeleteFunc(slices.Clone(meta.Fields), func(n string) bool { return n == allFieldsName })
	known("Fields", names)
	exclude := known("Exclude", meta.Exclude)
	if useAll {
		names = nil
		for _, f := range defaultFieldOrder(info) {
			if !exclude[f.Name] {
				names = append(names, f.Name)
			}
		}
	}
	readOnly := known("ReadOnlyFields", meta.ReadOnlyFields)
	writeOnly := known("WriteOnlyFields", meta.WriteOnlyFields)
	for _, n := range meta.ReadOnlyFields {
		if writeOnly[n] {
			report("%q can't be in both ReadOnlyFields and WriteOnlyFields", n)
		}
	}

	p := &serializerPlan{name: name, info: info}
	for _, n := range names {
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
	}
	if len(problems) > 0 {
		return nil, problems
	}
	t := reflect.TypeOf(s)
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

// represent returns the JSON object of obj, a pointer to a model struct:
// DRF's to_representation.
func (p *serializerPlan) represent(c *Context, obj any) (object, error) {
	v := reflect.ValueOf(obj).Elem()
	out := make(object, 0, len(p.fields))
	for _, f := range p.fields {
		if f.writeOnly {
			continue
		}
		val, err := representField(c, f.Field, v.FieldByIndex(f.Index))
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
