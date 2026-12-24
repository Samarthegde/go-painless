package schema

import (
	"fmt"
	"reflect"
	"strconv"
	"time"
)

// FieldType is the kind of column a field maps to.
type FieldType string

// The field types. Each maps to one Postgres column type (see ColumnType).
const (
	TypeAuto        FieldType = "auto"         // the id primary key: bigserial
	TypeVarchar     FieldType = "varchar"      // string with max_length: varchar(n)
	TypeText        FieldType = "text"         // string with text
	TypeBigInt      FieldType = "bigint"       // int, int64
	TypeInteger     FieldType = "integer"      // int32
	TypeSmallInt    FieldType = "smallint"     // int16
	TypeDouble      FieldType = "double"       // float64: double precision
	TypeReal        FieldType = "real"         // float32
	TypeBoolean     FieldType = "boolean"      // bool
	TypeTimestamp   FieldType = "timestamptz"  // time.Time
	TypeForeignKey  FieldType = "foreign_key"  // ForeignKey[T]: a bigint <name>_id column
	TypeManyToMany  FieldType = "many_to_many" // ManyToMany[T]: a join table, no column
	typeUnsupported FieldType = ""
)

// OnDelete says what happens to rows pointing at a deleted row.
type OnDelete string

// The on_delete choices, named as in Django.
const (
	Cascade   OnDelete = "cascade"
	Protect   OnDelete = "protect"
	SetNull   OnDelete = "set_null"
	Restrict  OnDelete = "restrict"
	DoNothing OnDelete = "do_nothing"
)

var onDeleteChoices = map[OnDelete]bool{
	Cascade: true, Protect: true, SetNull: true, Restrict: true, DoNothing: true,
}

// SQL returns the ON DELETE action Postgres enforces for this choice. Both
// protect and restrict refuse the delete; painless reports a refused delete
// of a protected row as ErrProtected.
func (o OnDelete) SQL() string {
	switch o {
	case Cascade:
		return "CASCADE"
	case SetNull:
		return "SET NULL"
	case Protect, Restrict:
		return "RESTRICT"
	default:
		return "NO ACTION"
	}
}

// ForeignKeyField is implemented by painless.ForeignKey[T]. It names the
// model the key points to, so this package can recognise relation fields
// without importing package painless.
type ForeignKeyField interface {
	ForeignKeyTarget() reflect.Type
}

// ManyToManyField is implemented by painless.ManyToMany[T].
type ManyToManyField interface {
	ManyToManyTarget() reflect.Type
}

var (
	timeType       = reflect.TypeFor[time.Time]()
	foreignKeyType = reflect.TypeFor[ForeignKeyField]()
	manyToManyType = reflect.TypeFor[ManyToManyField]()
)

// ColumnType returns the Postgres type of a field's column, such as
// varchar(200), or "" for a many-to-many field, which has no column.
func ColumnType(t FieldType, maxLength int) string {
	switch t {
	case TypeAuto:
		return "bigserial"
	case TypeVarchar:
		return fmt.Sprintf("varchar(%d)", maxLength)
	case TypeDouble:
		return "double precision"
	case TypeForeignKey:
		return "bigint"
	case TypeManyToMany, typeUnsupported:
		return ""
	default:
		return string(t)
	}
}

// goType classifies a Go field type. It returns the field type (strings are
// TypeVarchar until the text option says otherwise), whether a pointer made
// it nullable, and for relations the target model's type.
func goType(t reflect.Type) (ft FieldType, nullable bool, target reflect.Type) {
	if t.Kind() == reflect.Pointer {
		// *T of a scalar is nullable; a pointer to anything else, a relation
		// included, is unsupported.
		ft, _, _ = scalarType(t.Elem())
		return ft, ft != typeUnsupported, nil
	}
	if t.Implements(foreignKeyType) {
		return TypeForeignKey, false, reflect.Zero(t).Interface().(ForeignKeyField).ForeignKeyTarget()
	}
	if t.Implements(manyToManyType) {
		return TypeManyToMany, false, reflect.Zero(t).Interface().(ManyToManyField).ManyToManyTarget()
	}
	return scalarType(t)
}

func scalarType(t reflect.Type) (FieldType, bool, reflect.Type) {
	if t == timeType {
		return TypeTimestamp, false, nil
	}
	switch t.Kind() {
	case reflect.String:
		return TypeVarchar, false, nil
	case reflect.Int, reflect.Int64:
		return TypeBigInt, false, nil
	case reflect.Int32:
		return TypeInteger, false, nil
	case reflect.Int16:
		return TypeSmallInt, false, nil
	case reflect.Float64:
		return TypeDouble, false, nil
	case reflect.Float32:
		return TypeReal, false, nil
	case reflect.Bool:
		return TypeBoolean, false, nil
	default:
		return typeUnsupported, false, nil
	}
}

// parseDefault converts a default= tag value to the field's Go value:
// string, int64, float64 or bool.
func parseDefault(t FieldType, raw string) (any, error) {
	switch t {
	case TypeVarchar, TypeText:
		return raw, nil
	case TypeBigInt, TypeInteger, TypeSmallInt:
		bits := map[FieldType]int{TypeBigInt: 64, TypeInteger: 32, TypeSmallInt: 16}[t]
		n, err := strconv.ParseInt(raw, 10, bits)
		if err != nil {
			return nil, fmt.Errorf("default=%s is not a valid %s", raw, t)
		}
		return n, nil
	case TypeDouble, TypeReal:
		bits := map[FieldType]int{TypeDouble: 64, TypeReal: 32}[t]
		f, err := strconv.ParseFloat(raw, bits)
		if err != nil {
			return nil, fmt.Errorf("default=%s is not a valid number", raw)
		}
		return f, nil
	case TypeBoolean:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("default=%s is not true or false", raw)
		}
		return b, nil
	default:
		return nil, fmt.Errorf("default is not supported on %s fields", t)
	}
}
