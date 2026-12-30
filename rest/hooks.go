package rest

import (
	"fmt"
	"reflect"
	"strings"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/schema"
)

// Hooks are found by method name, as Python finds a subclass's overrides.
// Go can't check them at compile time, so Register checks them at startup:
// a method with a hook's name must have the hook's signature, and a method
// whose name is close to a hook's is reported as a likely misspelling.

var (
	requestType = reflect.TypeFor[*Request]()
	idsType     = reflect.TypeFor[[]int64]()
)

// hook is a method looked for on a viewset or serializer, with its
// signature, receiver left out.
type hook struct {
	name string
	typ  reflect.Type
}

// funcType returns a method's type without its receiver.
func funcType(m reflect.Method) reflect.Type {
	t := m.Type
	in := make([]reflect.Type, t.NumIn()-1)
	for i := range in {
		in[i] = t.In(i + 1)
	}
	out := make([]reflect.Type, t.NumOut())
	for i := range out {
		out[i] = t.Out(i)
	}
	return reflect.FuncOf(in, out, t.IsVariadic())
}

// viewSetHooks returns the hooks of a viewset of T: ModelViewSet[T]'s
// exported methods, with their signatures.
func viewSetHooks[T any]() []hook {
	t := reflect.TypeFor[*ModelViewSet[T]]()
	hooks := make([]hook, t.NumMethod())
	for i := range hooks {
		m := t.Method(i)
		hooks[i] = hook{m.Name, funcType(m)}
	}
	return hooks
}

// checkMethods checks the exported methods of t, named owner in messages,
// against hooks: a hook's name with another signature is reported, and so
// is a name that looks like a misspelling of a hook. other, when not nil,
// handles a method that is not a hook first and reports whether it did.
func checkMethods(owner string, t reflect.Type, hooks []hook, other func(name string) (bool, []problem)) []problem {
	byName := map[string]reflect.Type{}
	names := make([]string, len(hooks))
	for i, h := range hooks {
		byName[h.name] = h.typ
		names[i] = h.name
	}
	var problems []problem
	for i := range t.NumMethod() {
		m := t.Method(i)
		obj := owner + "." + m.Name
		if want, ok := byName[m.Name]; ok {
			if got := funcType(m); got != want {
				problems = append(problems, problem{obj, fmt.Sprintf("has signature %s; want %s", got, want)})
			}
			continue
		}
		if other != nil {
			if handled, ps := other(m.Name); handled {
				problems = append(problems, ps...)
				continue
			}
		}
		if near := nearest(m.Name, names); near != "" {
			problems = append(problems, problem{obj, "looks like a misspelling of " + near})
		}
	}
	return problems
}

// nearest returns the candidate that name most likely misspells, or "".
// Case differences always count, as in Getqueryset; otherwise names of 5
// letters or more may differ by one edit, and of 10 or more by two, an edit
// being a letter added, removed, changed, or swapped with its neighbour.
func nearest(name string, candidates []string) string {
	best, bestDistance := "", 3
	for _, c := range candidates {
		if strings.EqualFold(name, c) {
			return c
		}
		allowed := 0
		switch {
		case len(c) >= 10:
			allowed = 2
		case len(c) >= 5:
			allowed = 1
		}
		if d := editDistance(strings.ToLower(name), strings.ToLower(c)); d <= allowed && d < bestDistance {
			best, bestDistance = c, d
		}
	}
	return best
}

// editDistance is the optimal string alignment distance between a and b:
// Levenshtein's, with swapping two neighbouring letters as one edit.
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	d := make([][]int, len(ra)+1)
	for i := range d {
		d[i] = make([]int, len(rb)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(ra); i++ {
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(ra)][len(rb)]
}

// findHooks finds a ModelSerializer's Validate and Validate<Field>
// hooks, setting p.validate and each field's hook, and reports the problems
// in its methods. t is the serializer's pointer type.
func (p *serializerPlan) findHooks(t reflect.Type) []problem {
	model := p.info.Type
	hooks := []hook{
		{"Validate", reflect.FuncOf([]reflect.Type{requestType, reflect.PointerTo(model)}, nil, false)},
	}
	fieldHook := map[string]int{} // hook name → index in p.fields
	for i, f := range p.fields {
		if f.readOnly {
			continue
		}
		v := hookValueType(model, f.Field)
		hooks = append(hooks, hook{"Validate" + f.GoName,
			reflect.FuncOf([]reflect.Type{requestType, v}, []reflect.Type{v}, false)})
		fieldHook["Validate"+f.GoName] = i
	}
	names := make([]string, len(hooks))
	for i, h := range hooks {
		names[i] = h.name
	}
	// A Validate<Name> method that names no writable field is never called.
	other := func(name string) (bool, []problem) {
		goName, ok := strings.CutPrefix(name, "Validate")
		if !ok || goName == "" {
			return false, nil
		}
		obj := p.name + "." + name
		for _, f := range p.info.Fields {
			if f.GoName == goName {
				return true, []problem{{obj, fmt.Sprintf(
					"%s.%s is not a field this serializer writes, so %s is never called", p.info.Name, goName, name)}}
			}
		}
		msg := fmt.Sprintf("%s has no field %s", p.info.Name, goName)
		if near := nearest(name, names); near != "" {
			msg += "; did you mean " + near + "?"
		}
		return true, []problem{{obj, msg}}
	}
	problems := checkMethods(p.name, t, hooks, other)
	if len(problems) > 0 {
		return problems
	}
	_, p.validate = t.MethodByName("Validate")
	for name, i := range fieldHook {
		if _, ok := t.MethodByName(name); ok {
			p.fields[i].hook = name
		}
	}
	return nil
}

// hookValueType is the type a Validate<Field> hook takes and returns: the
// field's Go type, or []int64, the ids, for a many-to-many field.
func hookValueType(model reflect.Type, f *painless.Field) reflect.Type {
	if f.Type == schema.TypeManyToMany {
		return idsType
	}
	return model.FieldByIndex(f.Index).Type
}

// runFieldHooks calls the Validate<Field> hook of each validated value on
// the serializer s, like DRF's validate_<field>: the value it returns is
// the one stored, and the validation errors it raises are added to invalid,
// under the field unless they name fields. Any other error it raises goes
// on.
func (p *serializerPlan) runFieldHooks(r *Request, s reflect.Value, values []fieldValue, invalid *ValidationErrors) []fieldValue {
	hooks := map[*painless.Field]string{}
	for _, f := range p.fields {
		if f.hook != "" {
			hooks[f.Field] = f.hook
		}
	}
	out := values[:0:0]
	for _, v := range values {
		name, ok := hooks[v.field]
		if !ok {
			out = append(out, v)
			continue
		}
		arg := Must(p.hookArg(v))
		var res []reflect.Value
		if err := catch(func() { res = s.MethodByName(name).Call([]reflect.Value{reflect.ValueOf(r), arg}) }); err != nil {
			ve, ok := asValidationErrors(err)
			if !ok {
				Raise(err)
			}
			invalid.merge(&ValidationErrors{Fields: ve.Fields})
			if len(ve.Messages) > 0 || len(ve.Fields) == 0 {
				// An error without messages is DRF's "Invalid input.", so
				// the field is still refused.
				invalid.merge(&ValidationErrors{Fields: map[string][]string{v.field.Name: orInvalidInput(ve.Messages)}})
			}
			continue
		}
		out = append(out, fieldValue{field: v.field, value: hookResult(v.field, res[0])})
	}
	return out
}

// runValidate calls the serializer's Validate hook on obj, the model with
// the input applied, like DRF's validate. What it raises goes on.
func (p *serializerPlan) runValidate(r *Request, s reflect.Value, obj any) {
	if !p.validate {
		return
	}
	// Messages Validate raises belong to no field, so they go under
	// non_field_errors, as in DRF's serializers.
	err := catch(func() { s.MethodByName("Validate").Call([]reflect.Value{reflect.ValueOf(r), reflect.ValueOf(obj)}) })
	if err != nil {
		Raise(asSerializerError(err))
	}
}

// hookArg returns a validated value as its field's Go type.
func (p *serializerPlan) hookArg(v fieldValue) (reflect.Value, error) {
	if v.field.Type == schema.TypeManyToMany {
		ids, _ := v.value.([]int64)
		return reflect.ValueOf(append([]int64{}, ids...)), nil
	}
	scratch := reflect.New(p.info.Type).Elem()
	if err := setField(scratch, v); err != nil {
		return reflect.Value{}, err
	}
	return scratch.FieldByIndex(v.field.Index), nil
}

// hookResult reads back the value a Validate<Field> hook returned, as
// setField stores it.
func hookResult(f *painless.Field, rv reflect.Value) any {
	switch f.Type {
	case schema.TypeManyToMany:
		ids, _ := rv.Interface().([]int64)
		return ids
	case schema.TypeForeignKey:
		if id := rv.FieldByName("ID").Int(); id != 0 {
			return id
		}
		return nil
	}
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.String:
		return rv.String()
	case reflect.Int, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int()
	case reflect.Float32, reflect.Float64:
		return rv.Float()
	case reflect.Bool:
		return rv.Bool()
	default:
		// time.Time or painless.Date, which setField stores as they are.
		return rv.Interface()
	}
}
