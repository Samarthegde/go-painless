package painless

import (
	"context"
	"fmt"
	"slices"

	"github.com/Samarthegde/go-painless/schema"
)

// Raw runs hand-written SQL and maps each row into a T by column name, like
// Django's Model.objects.raw:
//
//	rows, err := painless.Raw[catalog.Product](ctx, db,
//	    "SELECT id, title FROM catalog_product WHERE price > $1", 10)
//
// Fields whose columns the query does not return stay at their zero value.
// A column that is not a field of T is an error. Pass values as args, never
// inside sql: args reach Postgres as parameters, while sql is sent as it is.
// It returns an empty slice, not nil, when there are no rows.
func Raw[T any](ctx context.Context, db DB, sql string, args ...any) ([]T, error) {
	m, err := model[T]()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, translateError(err)
	}
	descriptions := rows.FieldDescriptions()
	fields := make([]*schema.Field, len(descriptions))
	for i, d := range descriptions {
		f := fieldForColumn(m, d.Name)
		if f == nil {
			rows.Close()
			return nil, fmt.Errorf("painless: Raw: column %q is not a field of %s", d.Name, m.Label())
		}
		if slices.Contains(fields[:i], f) {
			rows.Close()
			return nil, fmt.Errorf("painless: Raw: column %q appears more than once", d.Name)
		}
		fields[i] = f
	}
	return scanAll[T](rows, fields)
}

// fieldForColumn returns the field stored in column, or nil.
func fieldForColumn(m *schema.ModelInfo, column string) *schema.Field {
	for _, f := range m.Fields {
		if f.HasColumn() && f.Column == column {
			return f
		}
	}
	return nil
}
