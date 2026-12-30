package rest

import (
	"errors"
	"fmt"
	"reflect"
	"time"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/schema"
)

// supportedType reports whether serializers can read and write fields of
// type t.
func supportedType(t schema.FieldType) bool {
	switch t {
	case schema.TypeAuto, schema.TypeVarchar, schema.TypeText,
		schema.TypeBigInt, schema.TypeInteger, schema.TypeSmallInt,
		schema.TypeDouble, schema.TypeReal, schema.TypeBoolean, schema.TypeTimestamp,
		schema.TypeForeignKey, schema.TypeManyToMany:
		return true
	default:
		return false
	}
}

// representField returns the JSON value of field f, held in fv.
func representField(c *Context, f *painless.Field, fv reflect.Value) (any, error) {
	switch f.Type {
	case schema.TypeForeignKey:
		// With the null option, 0 means NULL; other keys are never 0 once saved.
		if id := fv.FieldByName("ID").Int(); id != 0 {
			return id, nil
		}
		return nil, nil
	case schema.TypeManyToMany:
		return manyToManyIDs(c, fv)
	}
	if fv.Kind() == reflect.Pointer {
		if fv.IsNil() {
			return nil, nil
		}
		fv = fv.Elem()
	}
	switch f.Type {
	case schema.TypeTimestamp:
		return formatDateTime(fv.Interface().(time.Time)), nil
	case schema.TypeAuto, schema.TypeBigInt, schema.TypeInteger, schema.TypeSmallInt:
		return fv.Int(), nil
	case schema.TypeDouble:
		return fv.Float(), nil
	case schema.TypeReal:
		// As float32, JSON prints 0.1 rather than 0.10000000149011612.
		return float32(fv.Float()), nil
	case schema.TypeBoolean:
		return fv.Bool(), nil
	case schema.TypeVarchar, schema.TypeText:
		return fv.String(), nil
	default:
		return nil, fmt.Errorf("unsupported field type %s", f.Type)
	}
}

// formatDateTime prints t as DRF's DateTimeField does with Python's
// isoformat: in UTC with a Z, and microseconds only when they are not zero,
// such as 2026-01-02T03:04:05Z or 2026-01-02T03:04:05.000123Z.
func formatDateTime(t time.Time) string {
	t = t.UTC()
	s := t.Format("2006-01-02T15:04:05")
	if us := t.Nanosecond() / int(time.Microsecond); us != 0 {
		s += fmt.Sprintf(".%06d", us)
	}
	return s + "Z"
}

// idsGetter is implemented by painless.ManyToMany[T].
type idsGetter interface {
	IDs() ([]int64, bool)
}

// manyToManyIDs returns the related ids of the ManyToMany in fv, never nil.
// Lists prefetch them; when they were not loaded, as for an object from a
// custom query, they are read with one query.
func manyToManyIDs(c *Context, fv reflect.Value) ([]int64, error) {
	m2m := fv.Addr()
	ids, loaded := m2m.Interface().(idsGetter).IDs()
	if !loaded {
		// ManyToMany[T].All(ctx, db) returns ([]T, error) for the related
		// type T, which only reflection can call without knowing T.
		out := m2m.MethodByName("All").Call([]reflect.Value{
			reflect.ValueOf(c.Request.Context()), reflect.ValueOf(&c.DB).Elem(),
		})
		if err, _ := out[1].Interface().(error); err != nil {
			return nil, err
		}
		if ids, loaded = m2m.Interface().(idsGetter).IDs(); !loaded {
			return nil, errors.New("related ids were not loaded")
		}
	}
	if ids == nil {
		ids = []int64{}
	}
	return ids, nil
}
