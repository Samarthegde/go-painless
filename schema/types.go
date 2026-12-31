package schema

import (
	"database/sql/driver"
	"errors"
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
	TypeDate        FieldType = "date"         // Date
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
	dateType       = reflect.TypeFor[Date]()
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
	if t == dateType {
		return TypeDate, false, nil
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
// string, int64, float64, bool or Date.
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
	case TypeDate:
		d, err := ParseDate(raw)
		if err != nil {
			return nil, fmt.Errorf("default=%s is not a valid date such as 2026-01-02", raw)
		}
		return d, nil
	default:
		return nil, fmt.Errorf("default is not supported on %s fields", t)
	}
}

// Date is a calendar date without a time or a time zone, stored in a
// Postgres date column, like a Django DateField. Models use it as
// painless.Date. The zero Date is not a valid date, so Save refuses it.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// dateLayout is how a Date is written: YYYY-MM-DD, as Python's
// date.isoformat writes it.
const dateLayout = "2006-01-02"

// DateOf returns the date of t in t's location.
func DateOf(t time.Time) Date {
	y, m, d := t.Date()
	return Date{y, m, d}
}

// ParseDate reads a date written as YYYY-MM-DD, such as 2026-01-02. It
// refuses any other form and dates that don't exist, such as 2026-02-30.
func ParseDate(s string) (Date, error) {
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		return Date{}, fmt.Errorf("painless: %q is not a valid date in the form YYYY-MM-DD", s)
	}
	return DateOf(t), nil
}

// String writes d as YYYY-MM-DD, such as 2026-01-02.
func (d Date) String() string {
	return fmt.Sprintf("%04d-%02d-%02d", d.Year, int(d.Month), d.Day)
}

// IsValid reports whether d is a date that exists, in years 1 to 9999 as
// Python's dates are.
func (d Date) IsValid() bool {
	return d.Year >= 1 && d.Year <= 9999 && DateOf(d.Time()) == d
}

// Time returns midnight UTC at the start of d.
func (d Date) Time() time.Time {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC)
}

// Value writes d to the database, as database/sql's driver.Valuer, so a
// Date works as a query parameter. It refuses a date that is not valid.
func (d Date) Value() (driver.Value, error) {
	if !d.IsValid() {
		return nil, fmt.Errorf("painless: %s is not a valid date", d)
	}
	return d.Time(), nil
}

// Scan reads a date column, as database/sql's Scanner. Use a *Date field
// for a column that may be NULL.
func (d *Date) Scan(src any) error {
	switch v := src.(type) {
	case time.Time:
		*d = DateOf(v)
		return nil
	case nil:
		return errors.New("painless: a NULL date can't be read into a Date; use *Date")
	default:
		return fmt.Errorf("painless: %#v (%T) can't be read as a Date", src, src)
	}
}
