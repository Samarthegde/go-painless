package painless

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/Samarthegde/go-painless/schema"
)

// PrefetchRelated loads ManyToMany fields for every row with one extra
// query per field, so ManyToMany.Objects and IDs return them without a query
// per row.
//
//	qs.PrefetchRelated("tags")
func (qs *QuerySet[T]) PrefetchRelated(fields ...string) *QuerySet[T] {
	return qs.with(func(q *query) { q.prefetch = append(q.prefetch, fields...) })
}

// prefetchFields resolves q's PrefetchRelated names to ManyToMany fields.
func (q query) prefetchFields(m *schema.ModelInfo) ([]*schema.Field, error) {
	var fields []*schema.Field
	for _, name := range q.prefetch {
		if strings.Contains(name, "__") {
			return nil, fmt.Errorf("painless: PrefetchRelated(%q): only ManyToMany fields of %s itself can be prefetched", name, m.Label())
		}
		f, err := resolveField(m, name)
		if err != nil {
			return nil, err
		}
		if f.Type != schema.TypeManyToMany {
			return nil, fmt.Errorf("painless: PrefetchRelated: %s.%s is not a ManyToMany field; use SelectRelated for a ForeignKey", m.Label(), f.Name)
		}
		if !slices.Contains(fields, f) {
			fields = append(fields, f)
		}
	}
	return fields, nil
}

// prefetchSetter is implemented by *ManyToMany[T], so prefetched objects can
// be put in place without knowing T.
type prefetchSetter interface {
	setPrefetched(objs []reflect.Value)
}

func (m *ManyToMany[T]) setPrefetched(objs []reflect.Value) {
	m.objs = make([]T, len(objs))
	m.ids = make([]int64, len(objs))
	for i, o := range objs {
		m.objs[i] = *o.Interface().(*T)
		m.ids[i] = modelID(o.Elem())
	}
	slices.Sort(m.ids)
	m.idsLoaded, m.objsLoaded = true, true
}

// prefetch loads field for every row of rows, which are model structs of m,
// with one query.
func prefetch(ctx context.Context, db DB, m *schema.ModelInfo, rows reflect.Value, f *schema.Field) error {
	if rows.Len() == 0 {
		return nil
	}
	owners := make([]int64, rows.Len())
	for i := range owners {
		owners[i] = modelID(rows.Index(i))
	}
	target := f.Related
	order, err := query{}.orderBy(target, "id")
	if err != nil {
		return err
	}
	fields := columnFields(target)
	cols := []string{qualified(f.JoinTable, f.JoinFromColumn)}
	for _, tf := range fields {
		cols = append(cols, qualified(target.Table, tf.Column))
	}
	sql := "SELECT " + strings.Join(cols, ", ") + " FROM " + quote(target.Table) +
		" JOIN " + quote(f.JoinTable) + " ON " + qualified(f.JoinTable, f.JoinToColumn) + " = " + qualified(target.Table, "id") +
		" WHERE " + qualified(f.JoinTable, f.JoinFromColumn) + " = ANY($1)" + order
	result, err := db.Query(ctx, sql, owners)
	if err != nil {
		return err
	}
	defer result.Close()
	byOwner := map[int64][]reflect.Value{}
	for result.Next() {
		var owner int64
		obj := reflect.New(target.Type)
		targets, after := scanTargets(fields, obj.Elem(), false)
		if err := result.Scan(append([]any{&owner}, targets...)...); err != nil {
			return fmt.Errorf("painless: reading prefetched %s: %w", f.Name, err)
		}
		for _, a := range after {
			a()
		}
		bindManyToMany(target, obj.Elem())
		byOwner[owner] = append(byOwner[owner], obj)
	}
	if err := result.Err(); err != nil {
		return err
	}
	for i := range rows.Len() {
		row := rows.Index(i)
		row.FieldByIndex(f.Index).Addr().Interface().(prefetchSetter).setPrefetched(byOwner[modelID(row)])
	}
	return nil
}
