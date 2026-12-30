package rest

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/schema"
)

// Declared fields are fields of a ModelSerializer struct typed by one of
// DRF's field classes, as in a DRF serializer's class body:
//
//	type ProductSerializer struct {
//	    rest.ModelSerializer[catalog.Product] `fields:"__all__"`
//	    CategoryName rest.CharField `source:"category.name" read_only:"true"`
//	}
//
// is DRF's category_name = CharField(source="category.name", read_only=True).
// They are read-only: they appear in output and input never sets them. The
// tags are:
//   - source: the field to read, a path of field names that may follow
//     foreign keys, such as category.parent.name. A NULL foreign key on the
//     way gives null. Without it, the field reads the model field of its
//     own name.
//   - read_only: "true", which this version requires.
//   - name: the JSON key, when snake_case of the Go name isn't it, such as
//     name:"categoryName".
//
// With fields:"__all__", declared fields come right after id, as DRF
// orders them; an explicit fields list must name every declared field.
// Lists read what the sources need with SelectRelated, in the same query.

// CharField is DRF's CharField as a declared field: it prints the value as
// Python's str() does, such as 25 as "25" and true as "True".
type CharField struct{}

// IntegerField is DRF's IntegerField as a declared field, over an integer.
type IntegerField struct{}

// FloatField is DRF's FloatField as a declared field, over a number.
type FloatField struct{}

// BooleanField is DRF's BooleanField as a declared field, over a bool.
type BooleanField struct{}

// DateTimeField is DRF's DateTimeField as a declared field, over a
// time.Time: ISO 8601 in UTC, such as 2026-01-02T03:04:05Z.
type DateTimeField struct{}

// DateField is DRF's DateField as a declared field, over a painless.Date:
// YYYY-MM-DD.
type DateField struct{}

// PrimaryKeyRelatedField is DRF's PrimaryKeyRelatedField as a declared
// field, over a foreign key: the related id, or null.
type PrimaryKeyRelatedField struct{}

// declaredField is implemented by the field classes.
type declaredField interface {
	class() *fieldClass
}

var declaredFieldType = reflect.TypeFor[declaredField]()

func (CharField) class() *fieldClass              { return &charClass }
func (IntegerField) class() *fieldClass           { return &integerClass }
func (FloatField) class() *fieldClass             { return &floatClass }
func (BooleanField) class() *fieldClass           { return &booleanClass }
func (DateTimeField) class() *fieldClass          { return &dateTimeClass }
func (DateField) class() *fieldClass              { return &dateClass }
func (PrimaryKeyRelatedField) class() *fieldClass { return &primaryKeyClass }

// fieldClass is what a field class reads and how it prints it.
type fieldClass struct {
	name  string // as written in Go, such as rest.CharField
	types []schema.FieldType
	// represent prints v, the value of model field f, neither NULL nor a
	// pointer.
	represent func(f *painless.Field, v reflect.Value) any
}

var (
	integerTypes = []schema.FieldType{schema.TypeAuto, schema.TypeBigInt, schema.TypeInteger, schema.TypeSmallInt}
	numberTypes  = append(slices.Clone(integerTypes), schema.TypeDouble, schema.TypeReal)

	charClass = fieldClass{
		name:      "rest.CharField",
		types:     append(slices.Clone(numberTypes), schema.TypeVarchar, schema.TypeText, schema.TypeBoolean, schema.TypeTimestamp, schema.TypeDate),
		represent: pythonStr,
	}
	integerClass = fieldClass{
		name: "rest.IntegerField", types: integerTypes,
		represent: func(_ *painless.Field, v reflect.Value) any { return v.Int() },
	}
	floatClass = fieldClass{
		name: "rest.FloatField", types: numberTypes,
		represent: func(f *painless.Field, v reflect.Value) any {
			switch f.Type {
			case schema.TypeDouble:
				return v.Float()
			case schema.TypeReal:
				return float32(v.Float())
			default:
				return float64(v.Int())
			}
		},
	}
	booleanClass = fieldClass{
		name: "rest.BooleanField", types: []schema.FieldType{schema.TypeBoolean},
		represent: func(_ *painless.Field, v reflect.Value) any { return v.Bool() },
	}
	dateTimeClass = fieldClass{
		name: "rest.DateTimeField", types: []schema.FieldType{schema.TypeTimestamp},
		represent: func(_ *painless.Field, v reflect.Value) any { return formatDateTime(v.Interface().(time.Time)) },
	}
	dateClass = fieldClass{
		name: "rest.DateField", types: []schema.FieldType{schema.TypeDate},
		represent: func(_ *painless.Field, v reflect.Value) any { return v.Interface().(painless.Date).String() },
	}
	primaryKeyClass = fieldClass{
		name: "rest.PrimaryKeyRelatedField", types: []schema.FieldType{schema.TypeForeignKey},
		represent: func(_ *painless.Field, v reflect.Value) any {
			if id := v.FieldByName("ID").Int(); id != 0 {
				return id
			}
			return nil
		},
	}
	// suggestedClasses are tried in order to suggest the class for a field
	// type: the most specific first.
	suggestedClasses = []*fieldClass{&integerClass, &floatClass, &booleanClass, &dateTimeClass, &dateClass, &primaryKeyClass, &charClass}
)

// pythonStr prints v as Python's str() prints the value Django reads from
// the column.
func pythonStr(f *painless.Field, v reflect.Value) any {
	switch f.Type {
	case schema.TypeVarchar, schema.TypeText:
		return v.String()
	case schema.TypeDouble:
		return pythonFloat(v.Float())
	case schema.TypeReal:
		// Postgres prints a real with float4's shortest digits, which
		// Python reads as the float it shows: 0.1, not 0.10000000149011612.
		x, _ := strconv.ParseFloat(strconv.FormatFloat(v.Float(), 'g', -1, 32), 64)
		return pythonFloat(x)
	case schema.TypeBoolean:
		if v.Bool() {
			return "True"
		}
		return "False"
	case schema.TypeTimestamp:
		return pythonDateTime(v.Interface().(time.Time))
	case schema.TypeDate:
		return v.Interface().(painless.Date).String()
	default:
		return strconv.FormatInt(v.Int(), 10)
	}
}

// pythonDateTime prints t as Python's str() prints an aware datetime in
// UTC, such as 2026-01-02 03:04:05+00:00.
func pythonDateTime(t time.Time) string {
	t = t.UTC()
	s := t.Format("2006-01-02 15:04:05")
	if us := t.Nanosecond() / int(time.Microsecond); us != 0 {
		s += fmt.Sprintf(".%06d", us)
	}
	return s + "+00:00"
}

// declaredSpec is one declared field of a serializer, resolved against the
// model.
type declaredSpec struct {
	key   string // its JSON key
	class *fieldClass
	// path holds the foreign keys the source follows, then the field it
	// reads.
	path []*painless.Field
}

// declaredKeys are the tag keys a declared field takes.
var declaredKeys = []string{"source", "read_only", "name"}

// declaredFields finds the declared fields of the serializer struct type t
// and resolves their sources against info, reporting each mistake under
// serializer.Field.
func declaredFields(serializer string, t reflect.Type, info *painless.ModelInfo) ([]*declaredSpec, []problem) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil, nil
	}
	var specs []*declaredSpec
	var problems []problem
	keys := map[string]string{} // JSON key → Go field name
	for i := range t.NumField() {
		sf := t.Field(i)
		if sf.Anonymous || !sf.Type.Implements(declaredFieldType) {
			continue
		}
		obj := serializer + "." + sf.Name
		report := func(format string, args ...any) {
			problems = append(problems, problem{obj, fmt.Sprintf(format, args...)})
		}
		if sf.Type.Kind() == reflect.Pointer {
			report("declare the field as a value, such as rest.CharField, not a pointer")
			continue
		}
		field := reflect.Zero(sf.Type).Interface().(declaredField)
		if !sf.IsExported() {
			report("declared fields must be exported")
			continue
		}
		values, ps := readTag(obj, sf.Tag, declaredKeys)
		problems = append(problems, ps...)
		if v := values["read_only"]; v != "true" {
			report(`declared fields are read-only in this version: add read_only:"true"`)
		}
		key, named := values["name"]
		if !named {
			key = schema.SnakeCase(sf.Name)
		}
		if key == "" {
			report("name is empty")
			continue
		}
		if other, seen := keys[key]; seen {
			report("its JSON key %q is also %s's", key, other)
			continue
		}
		keys[key] = sf.Name
		source, hasSource := values["source"]
		if !hasSource {
			source = key
		}
		path, msg := resolveSource(info, source)
		if msg != "" {
			report("%s", msg)
			continue
		}
		class := field.class()
		last := path[len(path)-1]
		if !slices.Contains(class.types, last.Type) {
			msg := fmt.Sprintf("%s can't show %s, a %s field", class.name, source, last.Type)
			for _, c := range suggestedClasses {
				if slices.Contains(c.types, last.Type) {
					msg += "; use " + c.name
					break
				}
			}
			report("%s", msg)
			continue
		}
		specs = append(specs, &declaredSpec{key: key, class: class, path: path})
	}
	return specs, problems
}

// resolveSource follows source, such as category.parent.name, from info. It
// returns the foreign keys followed and the field reached, or why it can't.
func resolveSource(info *painless.ModelInfo, source string) ([]*painless.Field, string) {
	parts := strings.Split(source, ".")
	var path []*painless.Field
	cur := info
	for i, part := range parts {
		f := cur.Field(part)
		if f == nil {
			return nil, fmt.Sprintf("source %q: %s has no field %q. Choices are: %s",
				source, cur.Label(), part, strings.Join(cur.FieldNames(), ", "))
		}
		path = append(path, f)
		if i == len(parts)-1 {
			break
		}
		if f.Type != schema.TypeForeignKey {
			return nil, fmt.Sprintf("source %q: %s is a %s field, not a foreign key, so it can't be followed to %s",
				source, part, f.Type, parts[i+1])
		}
		cur = f.Related
	}
	return path, ""
}

// selectRelated is the SelectRelated path the source needs, such as
// category__parent, or "" when it reads the model's own field.
func (d *declaredSpec) selectRelated() string {
	names := make([]string, len(d.path)-1)
	for i, f := range d.path[:len(d.path)-1] {
		names[i] = f.Name
	}
	return strings.Join(names, "__")
}

// value reads the declared field from obj, a model struct: through the
// related objects SelectRelated loaded, or else with one query each, kept
// in fetched for the other declared fields of the same object.
func (d *declaredSpec) value(r *Request, obj reflect.Value, fetched map[string]reflect.Value) (any, error) {
	v := obj
	for _, fk := range d.path[:len(d.path)-1] {
		fv := v.FieldByIndex(fk.Index)
		if fv.FieldByName("ID").Int() == 0 {
			return nil, nil // a NULL foreign key on the way, as DRF gives it
		}
		related, err := relatedObject(r, fv, fetched)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", fk.Name, err)
		}
		v = related
	}
	last := d.path[len(d.path)-1]
	fv := v.FieldByIndex(last.Index)
	if fv.Kind() == reflect.Pointer {
		if fv.IsNil() {
			return nil, nil
		}
		fv = fv.Elem()
	}
	return d.class.represent(last, fv), nil
}

// relatedObject returns the object the ForeignKey in fv points to: the one
// SelectRelated loaded, one fetched already for this object, or else the
// one Fetch reads, which is then kept in fetched.
func relatedObject(r *Request, fv reflect.Value, fetched map[string]reflect.Value) (reflect.Value, error) {
	// ForeignKey[T].Get and Fetch return the related type T, which only
	// reflection can call without knowing T.
	if out := fv.MethodByName("Get").Call(nil); out[1].Bool() {
		return out[0], nil
	}
	key := fmt.Sprintf("%s %d", fv.Type(), fv.FieldByName("ID").Int())
	if obj, ok := fetched[key]; ok {
		return obj, nil
	}
	// The model's own key fetches in place, so the model keeps what it
	// loaded, as Django keeps product.category. A key inside a related
	// object is a copy, which fetched stands in for.
	fk := reflect.New(fv.Type())
	if fv.CanAddr() {
		fk = fv.Addr()
	} else {
		fk.Elem().Set(fv)
	}
	out := fk.MethodByName("Fetch").Call([]reflect.Value{reflect.ValueOf(r.Context()), reflect.ValueOf(&r.DB).Elem()})
	if err, _ := out[1].Interface().(error); err != nil {
		return reflect.Value{}, err
	}
	fetched[key] = out[0]
	return out[0], nil
}
