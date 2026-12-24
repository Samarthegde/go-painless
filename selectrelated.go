package painless

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Samarthegde/go-painless/schema"
)

// SelectRelated loads the objects that foreign keys point to in the same
// query, with a LEFT JOIN each, so ForeignKey.Get returns them. A path can
// follow several keys, such as category__parent. A NULL key leaves Get
// reporting false.
//
//	qs.SelectRelated("category__parent")
func (qs *QuerySet[T]) SelectRelated(paths ...string) *QuerySet[T] {
	return qs.with(func(q *query) { q.related = append(q.related, paths...) })
}

// join is one LEFT JOIN of a SelectRelated path.
type join struct {
	parent int           // the join whose row holds the key, or -1 for the queried model
	field  *schema.Field // the ForeignKey followed
	model  *schema.ModelInfo
	alias  string
}

// joins resolves q's SelectRelated paths into joins, sharing the ones
// paths have in common, so category and category__parent join the category
// table once.
func (q query) joins(m *schema.ModelInfo) ([]join, error) {
	var joins []join
	byPath := map[string]int{}
	for _, path := range q.related {
		parent, current, prefix := -1, m, ""
		for _, name := range strings.Split(path, "__") {
			f, err := resolveField(current, name)
			if err != nil {
				return nil, err
			}
			switch f.Type {
			case schema.TypeForeignKey:
			case schema.TypeManyToMany:
				return nil, fmt.Errorf("painless: SelectRelated: %s.%s is a ManyToMany field; use PrefetchRelated for it", current.Label(), f.Name)
			default:
				return nil, fmt.Errorf("painless: SelectRelated: %s.%s is not a ForeignKey", current.Label(), f.Name)
			}
			prefix += "__" + f.Name
			i, ok := byPath[prefix]
			if !ok {
				i = len(joins)
				byPath[prefix] = i
				joins = append(joins, join{parent: parent, field: f, model: f.Related, alias: "sr" + strconv.Itoa(i+1)})
			}
			parent, current = i, f.Related
		}
	}
	return joins, nil
}

// relatedSetter is implemented by *ForeignKey[T], so a joined object can be
// put in place without knowing T.
type relatedSetter interface {
	setRelated(obj any)
}

func (fk *ForeignKey[T]) setRelated(obj any) { fk.obj = obj.(*T) }

// scanJoined reads rows of the queried model's columns followed by each
// join's columns, and puts each joined object in its foreign key. A join
// that found no row leaves the key not loaded.
func scanJoined[T any](rows pgx.Rows, m *schema.ModelInfo, joins []join) ([]T, error) {
	defer rows.Close()
	base := columnFields(m)
	out := []T{}
	for rows.Next() {
		var v T
		rv := reflect.ValueOf(&v).Elem()
		targets, after := scanTargets(base, rv, false)
		objs := make([]reflect.Value, len(joins))
		for i, j := range joins {
			objs[i] = reflect.New(j.model.Type)
			t, a := scanTargets(columnFields(j.model), objs[i].Elem(), true)
			targets, after = append(targets, t...), append(after, a...)
		}
		if err := rows.Scan(targets...); err != nil {
			return nil, fmt.Errorf("painless: reading a row: %w", err)
		}
		for _, f := range after {
			f()
		}
		bindManyToMany(m, rv)
		for i, j := range joins {
			obj := objs[i].Elem()
			if modelID(obj) == 0 {
				continue
			}
			bindManyToMany(j.model, obj)
			holder := rv
			if j.parent >= 0 {
				holder = objs[j.parent].Elem()
			}
			holder.FieldByIndex(j.field.Index).Addr().Interface().(relatedSetter).setRelated(objs[i].Interface())
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
