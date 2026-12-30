package painless

import (
	"context"
	"fmt"
	"reflect"

	"github.com/Samarthegde/go-painless/schema"
)

// QuerySet describes a set of rows of model T, like Django's QuerySet.
// Methods that refine it, such as Filter and OrderBy, return a new
// QuerySet and leave the one they were called on unchanged, so a base
// QuerySet can be reused safely. Nothing reaches the database until a
// terminal method: All, First, Get, Count, Exists, Update or Delete. Field
// names and values are checked then, so their errors come from those
// methods.
type QuerySet[T any] struct {
	db DB
	q  query
}

// Objects starts a QuerySet over every row of model T, which must be
// registered with Setup:
//
//	products, err := painless.Objects[catalog.Product](db).Filter("price__gte", 10).All(ctx)
func Objects[T any](db DB) *QuerySet[T] {
	return &QuerySet[T]{db: db}
}

func (qs *QuerySet[T]) with(change func(q *query)) *QuerySet[T] {
	c := &QuerySet[T]{db: qs.db, q: qs.q.clone()}
	change(&c.q)
	return c
}

// Filter keeps the rows matching a lookup: a field name, optionally
// followed by "__" and one of exact (the default), iexact, contains,
// icontains, startswith, istartswith, endswith, iendswith, gt, gte, lt,
// lte, in (a slice), isnull (a bool) or range (a slice of two, inclusive).
// Chained filters must all match.
//
//	qs.Filter("price__gte", 10).Filter("title__icontains", "lamp")
func (qs *QuerySet[T]) Filter(lookup string, value any) *QuerySet[T] {
	return qs.with(func(q *query) { q.filters = append(q.filters, filter{lookup: lookup, value: value}) })
}

// Exclude leaves out the rows matching a lookup, written as for Filter.
// Like Django's exclude, it keeps rows where the lookup's column is NULL.
func (qs *QuerySet[T]) Exclude(lookup string, value any) *QuerySet[T] {
	return qs.with(func(q *query) { q.filters = append(q.filters, filter{lookup: lookup, value: value, negate: true}) })
}

// OrderBy orders the rows by fields, a leading "-" meaning descending,
// replacing the model's Meta ordering. OrderBy() with no fields leaves the
// rows unordered.
//
//	qs.OrderBy("-created_at", "title")
func (qs *QuerySet[T]) OrderBy(fields ...string) *QuerySet[T] {
	return qs.with(func(q *query) { q.ordering, q.ordered = fields, true })
}

// Ordered reports whether the rows come in a defined order: OrderBy was
// given fields, or OrderBy was not called and the model's Meta has an
// ordering. Like Django's QuerySet.ordered, it is false for OrderBy() with
// no fields and for a model that is not registered.
func (qs *QuerySet[T]) Ordered() bool {
	if qs.q.ordered {
		return len(qs.q.ordering) > 0
	}
	m, err := model[T]()
	return err == nil && len(m.Ordering) > 0
}

// OrderedBy returns the fields OrderBy was given and true, or nil and false
// when OrderBy was not called, so the model's Meta ordering applies. Code
// built on QuerySets, such as a REST layer's default ordering, uses it to
// leave an explicit order alone.
func (qs *QuerySet[T]) OrderedBy() ([]string, bool) {
	if !qs.q.ordered {
		return nil, false
	}
	return append([]string{}, qs.q.ordering...), true
}

// Limit keeps at most n rows, like the end of a Django slice.
func (qs *QuerySet[T]) Limit(n int) *QuerySet[T] {
	return qs.with(func(q *query) { q.limit, q.limited = n, true })
}

// Offset skips the first n rows, like the start of a Django slice.
func (qs *QuerySet[T]) Offset(n int) *QuerySet[T] {
	return qs.with(func(q *query) { q.offset = n })
}

// model returns T's registered model.
func model[T any]() (*schema.ModelInfo, error) {
	t := reflect.TypeFor[T]()
	r := registry.Load()
	if r == nil {
		return nil, fmt.Errorf("painless: no models are registered; call painless.Setup with your apps first")
	}
	m, ok := r.Model(t)
	if !ok {
		return nil, fmt.Errorf("painless: %s is not a registered model; add it to an App in painless.Setup", t)
	}
	return m, nil
}

// All returns the rows, as an empty slice when there are none.
func (qs *QuerySet[T]) All(ctx context.Context) ([]T, error) {
	m, err := model[T]()
	if err != nil {
		return nil, err
	}
	return qs.fetch(ctx, m, qs.q, "")
}

// fetch reads the rows q describes, with its SelectRelated joins, then runs
// one query per PrefetchRelated field.
func (qs *QuerySet[T]) fetch(ctx context.Context, m *schema.ModelInfo, q query, fallbackOrder string) ([]T, error) {
	sql, args, joins, err := q.selectSQL(m, fallbackOrder)
	if err != nil {
		return nil, err
	}
	prefetches, err := q.prefetchFields(m)
	if err != nil {
		return nil, err
	}
	rows, err := qs.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	var out []T
	if len(joins) > 0 {
		out, err = scanJoined[T](rows, m, joins)
	} else {
		out, err = scanAll[T](rows, columnFields(m))
	}
	if err != nil {
		return nil, err
	}
	for _, f := range prefetches {
		if err := prefetch(ctx, qs.db, m, reflect.ValueOf(out), f); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// First returns the first row, in the QuerySet's order or else by id. It
// returns an error wrapping ErrDoesNotExist when there are no rows.
func (qs *QuerySet[T]) First(ctx context.Context) (T, error) {
	var zero T
	m, err := model[T]()
	if err != nil {
		return zero, err
	}
	q := qs.q.clone()
	if !q.limited || q.limit > 1 {
		q.limit, q.limited = 1, true
	}
	rows, err := qs.fetch(ctx, m, q, "id")
	if err != nil {
		return zero, err
	}
	if len(rows) == 0 {
		return zero, doesNotExist(m)
	}
	return rows[0], nil
}

func doesNotExist(m *schema.ModelInfo) error {
	return fmt.Errorf("painless: %s matching query does not exist: %w", m.Label(), ErrDoesNotExist)
}

// Get returns the one row matching the QuerySet and the given lookups,
// written in pairs as for Filter:
//
//	p, err := painless.Objects[catalog.Product](db).Get(ctx, "id", 5)
//
// It returns an error wrapping ErrDoesNotExist when no row matches, and
// one wrapping ErrMultipleObjectsReturned when more than one does.
func (qs *QuerySet[T]) Get(ctx context.Context, lookups ...any) (T, error) {
	var zero T
	m, err := model[T]()
	if err != nil {
		return zero, err
	}
	if len(lookups)%2 != 0 {
		return zero, fmt.Errorf("painless: Get takes lookups and values in pairs, such as Get(ctx, \"id\", 5)")
	}
	q := qs.q.clone()
	for i := 0; i < len(lookups); i += 2 {
		lookup, ok := lookups[i].(string)
		if !ok {
			return zero, fmt.Errorf("painless: Get lookup %d is %s, not a string such as \"id\"", i/2+1, describe(lookups[i]))
		}
		q.filters = append(q.filters, filter{lookup: lookup, value: lookups[i+1]})
	}
	q.ordering, q.ordered = nil, true
	if !q.limited || q.limit > maxGetResults {
		q.limit, q.limited = maxGetResults, true
	}
	rows, err := qs.fetch(ctx, m, q, "")
	if err != nil {
		return zero, err
	}
	switch n := len(rows); {
	case n == 0:
		return zero, doesNotExist(m)
	case n == 1:
		return rows[0], nil
	case n == maxGetResults:
		return zero, fmt.Errorf("painless: get() returned more than one %s -- it returned more than %d: %w",
			m.Name, maxGetResults-1, ErrMultipleObjectsReturned)
	default:
		return zero, fmt.Errorf("painless: get() returned more than one %s -- it returned %d: %w",
			m.Name, n, ErrMultipleObjectsReturned)
	}
}

// Count returns the number of rows.
func (qs *QuerySet[T]) Count(ctx context.Context) (int64, error) {
	m, err := model[T]()
	if err != nil {
		return 0, err
	}
	sql, args, err := qs.q.countSQL(m)
	if err != nil {
		return 0, err
	}
	var n int64
	if err := qs.db.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// Exists reports whether there is at least one row.
func (qs *QuerySet[T]) Exists(ctx context.Context) (bool, error) {
	m, err := model[T]()
	if err != nil {
		return false, err
	}
	sql, args, err := qs.q.existsSQL(m)
	if err != nil {
		return false, err
	}
	var ok bool
	if err := qs.db.QueryRow(ctx, sql, args...).Scan(&ok); err != nil {
		return false, err
	}
	return ok, nil
}

// Update sets fields to new values on every row in one UPDATE and returns
// how many rows changed. Like Django's update, it does not touch auto_now
// fields. A broken constraint gives an *IntegrityError.
func (qs *QuerySet[T]) Update(ctx context.Context, set Set) (int64, error) {
	m, err := model[T]()
	if err != nil {
		return 0, err
	}
	sql, args, err := qs.q.updateSQL(m, set)
	if err != nil {
		return 0, err
	}
	return qs.exec(ctx, sql, args, translateError)
}

// Delete deletes every row in one DELETE and returns how many went. Rows
// that others still point to through a protect or restrict foreign key make
// it fail with an error wrapping ErrProtected, and nothing is deleted.
func (qs *QuerySet[T]) Delete(ctx context.Context) (int64, error) {
	m, err := model[T]()
	if err != nil {
		return 0, err
	}
	sql, args, err := qs.q.deleteSQL(m)
	if err != nil {
		return 0, err
	}
	return qs.exec(ctx, sql, args, translateDeleteError)
}

// exec runs a bulk UPDATE or DELETE, turning its error into a painless error
// with translate.
func (qs *QuerySet[T]) exec(ctx context.Context, sql string, args []any, translate func(error) error) (int64, error) {
	tag, err := qs.db.Exec(ctx, sql, args...)
	if err != nil {
		return 0, translate(err)
	}
	return tag.RowsAffected(), nil
}
