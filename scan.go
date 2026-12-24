package painless

import (
	"fmt"
	"reflect"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Samarthegde/go-painless/schema"
)

var timeType = reflect.TypeFor[time.Time]()

// scanInto scans the current row, whose columns are fields' columns in
// order, into the struct v points to. Times come back in UTC, and a NULL
// foreign key leaves its ID at 0.
func scanInto(rows pgx.Rows, fields []*schema.Field, v reflect.Value) error {
	targets, after := scanTargets(fields, v, false)
	if err := rows.Scan(targets...); err != nil {
		return fmt.Errorf("painless: reading a row: %w", err)
	}
	for _, f := range after {
		f()
	}
	return nil
}

// scanTargets returns what rows.Scan fills for fields of the struct v, and
// what to run after the scan. With nullable set, every column may be NULL,
// as in a LEFT JOIN that found no row: the field then keeps its zero value.
func scanTargets(fields []*schema.Field, v reflect.Value, nullable bool) ([]any, []func()) {
	targets := make([]any, len(fields))
	var after []func()
	for i, f := range fields {
		fv := v.FieldByIndex(f.Index)
		switch {
		case f.Type == schema.TypeForeignKey:
			var id *int64
			targets[i] = &id
			after = append(after, func() {
				if id != nil {
					fv.FieldByName("ID").SetInt(*id)
				}
			})
		case nullable && fv.Kind() != reflect.Pointer:
			tmp := reflect.New(reflect.PointerTo(fv.Type()))
			targets[i] = tmp.Interface()
			after = append(after, func() {
				if !tmp.Elem().IsNil() {
					fv.Set(tmp.Elem().Elem())
					toUTC(fv)
				}
			})
		case f.Type == schema.TypeTimestamp:
			targets[i] = fv.Addr().Interface()
			after = append(after, func() { toUTC(fv) })
		default:
			targets[i] = fv.Addr().Interface()
		}
	}
	return targets, after
}

// toUTC sets a time.Time or *time.Time field to the same instant in UTC.
func toUTC(fv reflect.Value) {
	if fv.Kind() == reflect.Pointer {
		if fv.IsNil() {
			return
		}
		fv = fv.Elem()
	}
	if fv.Type() == timeType {
		fv.Set(reflect.ValueOf(fv.Interface().(time.Time).UTC()))
	}
}

// scanAll reads every row into a new T each, and ties each one's
// ManyToMany fields to it. It returns an empty slice, not nil, when there
// are none.
func scanAll[T any](rows pgx.Rows, fields []*schema.Field) ([]T, error) {
	defer rows.Close()
	m, err := model[T]()
	if err != nil {
		return nil, err
	}
	out := []T{}
	for rows.Next() {
		var v T
		rv := reflect.ValueOf(&v).Elem()
		if err := scanInto(rows, fields, rv); err != nil {
			return nil, err
		}
		bindManyToMany(m, rv)
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
