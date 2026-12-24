package painless

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/Samarthegde/go-painless/schema"
)

// Get returns the related object and true when SelectRelated or Fetch has
// loaded it, and false when it is not loaded or the key is NULL. Changing
// ID after loading makes Get report false until it is loaded again.
func (fk ForeignKey[T]) Get() (T, bool) {
	if fk.obj == nil || fk.ID == 0 || modelID(reflect.ValueOf(fk.obj).Elem()) != fk.ID {
		var zero T
		return zero, false
	}
	return *fk.obj, true
}

// Fetch loads the related object with one query, keeps it for Get, and
// returns it. A NULL key returns an error wrapping ErrDoesNotExist.
func (fk *ForeignKey[T]) Fetch(ctx context.Context, db DB) (T, error) {
	var zero T
	if fk.ID == 0 {
		return zero, fmt.Errorf("painless: the foreign key to %s is NULL: %w", reflect.TypeFor[T](), ErrDoesNotExist)
	}
	obj, err := Objects[T](db).Get(ctx, "id", fk.ID)
	if err != nil {
		return zero, err
	}
	fk.obj = &obj
	return obj, nil
}

// modelID returns the ID of a model struct value.
func modelID(v reflect.Value) int64 { return v.FieldByName("ID").Int() }

// manyToManyBinder is implemented by *ManyToMany[T], so scanning and Save can
// tie a ManyToMany to its owner without knowing T.
type manyToManyBinder interface {
	bind(ownerID int64, f *schema.Field)
}

func (m *ManyToMany[T]) bind(ownerID int64, f *schema.Field) {
	if m.link == nil || m.link.ownerID != ownerID {
		m.ids, m.idsLoaded, m.objs, m.objsLoaded = nil, false, nil, false
	}
	m.link = &manyToManyLink{ownerID: ownerID, field: f}
}

// bindManyToMany ties every ManyToMany field of the model struct v to its
// row.
func bindManyToMany(m *schema.ModelInfo, v reflect.Value) {
	id := modelID(v)
	for _, f := range m.Fields {
		if f.Type == schema.TypeManyToMany {
			v.FieldByIndex(f.Index).Addr().Interface().(manyToManyBinder).bind(id, f)
		}
	}
}

// IDs returns the related ids, sorted, and true when they are known: after
// PrefetchRelated, All, Set, or Add and Remove on known ids.
func (m ManyToMany[T]) IDs() ([]int64, bool) { return slices.Clone(m.ids), m.idsLoaded }

// Objects returns the related objects and true when PrefetchRelated or All
// has loaded them.
func (m ManyToMany[T]) Objects() ([]T, bool) { return slices.Clone(m.objs), m.objsLoaded }

// owner returns the link, or an error when the owner was never saved.
func (m *ManyToMany[T]) owner() (*manyToManyLink, error) {
	if m.link == nil || m.link.ownerID == 0 {
		return nil, fmt.Errorf("painless: the object needs to be saved before its ManyToMany to %s can be used",
			reflect.TypeFor[T]())
	}
	return m.link, nil
}

// All loads the related objects in one query, ordered by the related
// model's Meta ordering or else by id, keeps them for Objects and IDs, and
// returns them.
func (m *ManyToMany[T]) All(ctx context.Context, db DB) ([]T, error) {
	link, err := m.owner()
	if err != nil {
		return nil, err
	}
	target, err := model[T]()
	if err != nil {
		return nil, err
	}
	order, err := query{}.orderBy(target, "id")
	if err != nil {
		return nil, err
	}
	fields := columnFields(target)
	cols := make([]string, len(fields))
	for i, f := range fields {
		cols[i] = qualified(target.Table, f.Column)
	}
	f := link.field
	sql := "SELECT " + strings.Join(cols, ", ") + " FROM " + quote(target.Table) +
		" JOIN " + quote(f.JoinTable) + " ON " + qualified(f.JoinTable, f.JoinToColumn) + " = " + qualified(target.Table, "id") +
		" WHERE " + qualified(f.JoinTable, f.JoinFromColumn) + " = $1" + order
	rows, err := db.Query(ctx, sql, link.ownerID)
	if err != nil {
		return nil, err
	}
	objs, err := scanAll[T](rows, fields)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(objs))
	for i := range objs {
		ids[i] = modelID(reflect.ValueOf(&objs[i]).Elem())
	}
	slices.Sort(ids)
	m.ids, m.idsLoaded, m.objs, m.objsLoaded = ids, true, objs, true
	return slices.Clone(objs), nil
}

// Set makes ids the related objects, removing other links and adding
// missing ones, in one transaction: an id that does not exist fails it with
// an *IntegrityError and changes nothing.
func (m *ManyToMany[T]) Set(ctx context.Context, db DB, ids ...int64) error {
	link, err := m.owner()
	if err != nil {
		return err
	}
	ids = uniqueSorted(ids)
	f := link.field
	err = Atomic(ctx, db, func(tx DB) error {
		_, err := tx.Exec(ctx, "DELETE FROM "+quote(f.JoinTable)+" WHERE "+quote(f.JoinFromColumn)+" = $1 AND NOT ("+
			quote(f.JoinToColumn)+" = ANY($2))", link.ownerID, ids)
		if err != nil {
			return err
		}
		return insertLinks(ctx, tx, link, ids)
	})
	if err != nil {
		return translateError(err)
	}
	m.ids, m.idsLoaded, m.objs, m.objsLoaded = ids, true, nil, false
	return nil
}

// Add links ids, leaving existing links as they are. An id that does not
// exist fails it with an *IntegrityError and adds none.
func (m *ManyToMany[T]) Add(ctx context.Context, db DB, ids ...int64) error {
	link, err := m.owner()
	if err != nil {
		return err
	}
	ids = uniqueSorted(ids)
	if err := insertLinks(ctx, db, link, ids); err != nil {
		return translateError(err)
	}
	if m.idsLoaded {
		m.ids = uniqueSorted(append(m.ids, ids...))
	}
	m.objs, m.objsLoaded = nil, false
	return nil
}

// Remove unlinks ids. Ids that are not linked are ignored.
func (m *ManyToMany[T]) Remove(ctx context.Context, db DB, ids ...int64) error {
	link, err := m.owner()
	if err != nil {
		return err
	}
	f := link.field
	_, err = db.Exec(ctx, "DELETE FROM "+quote(f.JoinTable)+" WHERE "+quote(f.JoinFromColumn)+" = $1 AND "+
		quote(f.JoinToColumn)+" = ANY($2)", link.ownerID, uniqueSorted(ids))
	if err != nil {
		return translateError(err)
	}
	if m.idsLoaded {
		m.ids = slices.DeleteFunc(m.ids, func(id int64) bool { return slices.Contains(ids, id) })
	}
	m.objs, m.objsLoaded = nil, false
	return nil
}

// insertLinks adds the links in one statement, skipping existing ones.
func insertLinks(ctx context.Context, db DB, link *manyToManyLink, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	f := link.field
	_, err := db.Exec(ctx, "INSERT INTO "+quote(f.JoinTable)+" ("+quote(f.JoinFromColumn)+", "+quote(f.JoinToColumn)+
		") SELECT $1, unnest($2::bigint[]) ON CONFLICT DO NOTHING", link.ownerID, ids)
	return err
}

// uniqueSorted returns ids sorted without repeats, never nil: pgx sends a
// nil slice as NULL, and "= ANY(NULL)" matches nothing.
func uniqueSorted(ids []int64) []int64 {
	out := append([]int64{}, ids...)
	slices.Sort(out)
	return slices.Compact(out)
}
