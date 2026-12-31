package painless

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"time"

	"github.com/Samarthegde/go-painless/schema"
)

// lookupNames lists the lookups Filter, Exclude and Get accept after "__",
// as in Filter("price__gte", 10).
var lookupNames = []string{
	"exact", "iexact", "contains", "icontains", "startswith", "istartswith", "endswith", "iendswith",
	"gt", "gte", "lt", "lte", "in", "isnull", "range",
}

// filter is one Filter, Exclude or Get condition, kept as given until a
// terminal method checks it against the model.
type filter struct {
	lookup string // such as price__gte
	value  any
	negate bool // from Exclude
}

// resolveField finds the model field a Filter or OrderBy name refers to:
// a field name, pk for the primary key, or a foreign key's column, such as
// category_id.
func resolveField(m *schema.ModelInfo, name string) (*schema.Field, error) {
	if name == "pk" {
		name = "id"
	}
	if f := m.Field(name); f != nil {
		return f, nil
	}
	for _, f := range m.Fields {
		if f.Type == schema.TypeForeignKey && f.Column == name {
			return f, nil
		}
	}
	return nil, fmt.Errorf("painless: Cannot resolve keyword '%s' into field. Choices are: %s",
		name, strings.Join(m.FieldNames(), ", "))
}

// columnField resolves name to a field stored in a column of the model's
// table, refusing many-to-many fields, which would need a join.
func columnField(m *schema.ModelInfo, name string) (*schema.Field, error) {
	f, err := resolveField(m, name)
	if err != nil {
		return nil, err
	}
	if !f.HasColumn() {
		return nil, fmt.Errorf("painless: %s.%s is a ManyToMany field; filtering or ordering on it is not supported", m.Label(), f.Name)
	}
	return f, nil
}

// condition writes the SQL condition for one filter, adding its values to b.
func (b *builder) condition(m *schema.ModelInfo, flt filter) (string, error) {
	name, lookup, _ := strings.Cut(flt.lookup, "__")
	if lookup == "" {
		lookup = "exact"
	}
	f, err := columnField(m, name)
	if err != nil {
		return "", err
	}
	col := qualified(m.Table, f.Column)
	value := func(v any) (any, error) { return columnValue(f, v) }

	var cond string
	switch lookup {
	case "exact":
		v, err := value(flt.value)
		if err != nil {
			return "", err
		}
		if v == nil {
			cond = col + " IS NULL"
		} else {
			cond = col + " = " + b.arg(v)
		}
	case "iexact", "contains", "icontains", "startswith", "istartswith", "endswith", "iendswith":
		s, err := stringValue(f, lookup, flt.value)
		if err != nil {
			return "", err
		}
		cond = b.textCondition(col, lookup, s)
	case "gt", "gte", "lt", "lte":
		v, err := value(flt.value)
		if err != nil {
			return "", err
		}
		if v == nil {
			return "", fmt.Errorf("painless: lookup '%s' on %s needs a value, not nil", lookup, f.Name)
		}
		op := map[string]string{"gt": ">", "gte": ">=", "lt": "<", "lte": "<="}[lookup]
		cond = col + " " + op + " " + b.arg(v)
	case "in":
		items, err := sliceItems(f, lookup, flt.value)
		if err != nil {
			return "", err
		}
		if len(items) == 0 {
			cond = "FALSE"
			break
		}
		params := make([]string, len(items))
		for i, item := range items {
			v, err := value(item)
			if err != nil {
				return "", err
			}
			params[i] = b.arg(v)
		}
		cond = col + " IN (" + strings.Join(params, ", ") + ")"
	case "isnull":
		isNull, ok := flt.value.(bool)
		if !ok {
			return "", fmt.Errorf("painless: lookup 'isnull' on %s needs true or false, not %s", f.Name, describe(flt.value))
		}
		cond = col + " IS NOT NULL"
		if isNull {
			cond = col + " IS NULL"
		}
	case "range":
		items, err := sliceItems(f, lookup, flt.value)
		if err != nil {
			return "", err
		}
		if len(items) != 2 {
			return "", fmt.Errorf("painless: lookup 'range' on %s needs two values, low and high, not %d", f.Name, len(items))
		}
		low, err := value(items[0])
		if err != nil {
			return "", err
		}
		high, err := value(items[1])
		if err != nil {
			return "", err
		}
		if low == nil || high == nil {
			return "", fmt.Errorf("painless: lookup 'range' on %s needs values, not nil", f.Name)
		}
		cond = col + " BETWEEN " + b.arg(low) + " AND " + b.arg(high)
	default:
		return "", fmt.Errorf("painless: Unsupported lookup '%s' for field '%s'. Lookups are: %s (lookups across relations are not supported)",
			lookup, f.Name, strings.Join(lookupNames, ", "))
	}
	if flt.negate {
		// Like Django's exclude, rows where the condition is unknown (a NULL
		// column) are kept.
		return "NOT COALESCE(" + cond + ", FALSE)", nil
	}
	return cond, nil
}

// textCondition writes a string lookup. contains-style values match
// literally: %, _ and \ are escaped for LIKE.
func (b *builder) textCondition(col, lookup, s string) string {
	if lookup == "iexact" {
		return "UPPER(" + col + ") = UPPER(" + b.arg(s) + ")"
	}
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
	pattern := map[string]string{
		"contains": "%" + escaped + "%", "startswith": escaped + "%", "endswith": "%" + escaped,
	}[strings.TrimPrefix(lookup, "i")]
	op := " LIKE "
	if strings.HasPrefix(lookup, "i") {
		op = " ILIKE "
	}
	return col + op + b.arg(pattern)
}

// stringValue checks the value of a string lookup.
func stringValue(f *schema.Field, lookup string, v any) (string, error) {
	if f.Type != schema.TypeVarchar && f.Type != schema.TypeText {
		return "", fmt.Errorf("painless: lookup '%s' is for string fields, and %s is a %s field", lookup, f.Name, f.Type)
	}
	rv := reflect.ValueOf(v)
	if rv.IsValid() && rv.Kind() == reflect.Pointer && !rv.IsNil() {
		rv = rv.Elem()
	}
	if !rv.IsValid() || rv.Kind() != reflect.String {
		return "", fmt.Errorf("painless: lookup '%s' on %s needs a string, not %s", lookup, f.Name, describe(v))
	}
	return rv.String(), nil
}

// sliceItems returns the items of the slice or array an in or range lookup
// takes.
func sliceItems(f *schema.Field, lookup string, v any) ([]any, error) {
	rv := reflect.ValueOf(v)
	if !rv.IsValid() || (rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array) {
		return nil, fmt.Errorf("painless: lookup '%s' on %s needs a slice of values, not %s", lookup, f.Name, describe(v))
	}
	items := make([]any, rv.Len())
	for i := range items {
		items[i] = rv.Index(i).Interface()
	}
	return items, nil
}

// columnValue converts a Go value given for field f to what its column
// takes: string, int64, float64, bool, time.Time (in UTC) or Date, or nil for
// NULL. A foreign key also takes a saved instance of the model it points to
// or a ForeignKey to that model; see foreignKeyValue.
func columnValue(f *schema.Field, v any) (any, error) {
	rv := reflect.ValueOf(v)
	for rv.IsValid() && rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, nil
		}
		rv = rv.Elem()
	}
	if !rv.IsValid() {
		return nil, nil
	}
	switch f.Type {
	case schema.TypeVarchar, schema.TypeText:
		if rv.Kind() == reflect.String {
			return rv.String(), nil
		}
	case schema.TypeAuto, schema.TypeBigInt, schema.TypeInteger, schema.TypeSmallInt:
		if n, ok := intValue(rv); ok {
			return n, nil
		}
	case schema.TypeForeignKey:
		if n, ok := intValue(rv); ok {
			return n, nil
		}
		if v, ok, err := foreignKeyValue(f, rv); ok || err != nil {
			return v, err
		}
	case schema.TypeDouble, schema.TypeReal:
		switch rv.Kind() {
		case reflect.Float32, reflect.Float64:
			return rv.Float(), nil
		}
		if n, ok := intValue(rv); ok {
			return float64(n), nil
		}
	case schema.TypeBoolean:
		if rv.Kind() == reflect.Bool {
			return rv.Bool(), nil
		}
	case schema.TypeTimestamp:
		if t, ok := rv.Interface().(time.Time); ok {
			return t.UTC(), nil
		}
	case schema.TypeDate:
		if d, ok := rv.Interface().(Date); ok && d.IsValid() {
			return d, nil
		}
	}
	return nil, fmt.Errorf("painless: Field '%s' expected %s but got %s", f.Name, expectedValue(f.Type), describe(v))
}

// foreignKeyValue converts rv, given for foreign key f, when it is a model
// instance or a ForeignKey. Like Django's related filters, it takes only an
// instance of the model f points to, or a ForeignKey to that model, and
// refuses other models with Django's message. It reports false for a value
// that is neither, which the caller refuses.
//
// A ForeignKey with ID 0 is unset, so it gives NULL on a nullable key, as Save
// stores it. An instance with ID 0 was never saved, and is an error, as in
// Django.
func foreignKeyValue(f *schema.Field, rv reflect.Value) (any, bool, error) {
	var target reflect.Type
	switch fk, ok := rv.Interface().(interface{ ForeignKeyTarget() reflect.Type }); {
	case ok:
		target = fk.ForeignKeyTarget()
	case isModel(rv.Type()):
		target = rv.Type()
	default:
		return nil, false, nil
	}
	id := rv.FieldByName("ID").Int()
	if target != f.Target {
		return nil, true, fmt.Errorf("painless: Cannot query \"%s object (%d)\": Must be \"%s\" instance.",
			target.Name(), id, f.Target.Name())
	}
	if id != 0 {
		return id, true, nil
	}
	if rv.Type() == target {
		return nil, true, errors.New("painless: Model instances passed to related filters must be saved.")
	}
	if f.Null {
		return nil, true, nil
	}
	return id, true, nil
}

// isModel reports whether t is a struct that embeds painless.Model.
func isModel(t reflect.Type) bool {
	if t.Kind() != reflect.Struct {
		return false
	}
	sf, ok := t.FieldByName("Model")
	return ok && sf.Anonymous && sf.Type == reflect.TypeFor[Model]()
}

func intValue(rv reflect.Value) (int64, bool) {
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if rv.Uint() <= math.MaxInt64 {
			return int64(rv.Uint()), true
		}
	}
	return 0, false
}

func expectedValue(t schema.FieldType) string {
	switch t {
	case schema.TypeVarchar, schema.TypeText:
		return "a string"
	case schema.TypeAuto, schema.TypeBigInt, schema.TypeInteger, schema.TypeSmallInt:
		return "a whole number"
	case schema.TypeForeignKey:
		return "an id or a model"
	case schema.TypeDouble, schema.TypeReal:
		return "a number"
	case schema.TypeBoolean:
		return "true or false"
	case schema.TypeTimestamp:
		return "a time.Time"
	case schema.TypeDate:
		return "a valid painless.Date"
	default:
		return string(t)
	}
}

// describe shows a value in an error, as in "abc" (string).
func describe(v any) string {
	if v == nil {
		return "nil"
	}
	if d, ok := v.(Date); ok {
		return d.String() + " (painless.Date)"
	}
	return fmt.Sprintf("%#v (%T)", v, v)
}
