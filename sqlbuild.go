package painless

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Samarthegde/go-painless/schema"
)

// maxGetResults is how many rows Get reads at most, to say how many matched
// when there is more than one, as Django's MAX_GET_RESULTS.
const maxGetResults = 21

// query is what a QuerySet describes, kept apart from its model type so the
// SQL can be built and tested without generics.
type query struct {
	filters    []filter
	conditions []Condition // from Where
	ordering   []string
	ordered    bool // OrderBy was called, replacing Meta ordering
	limit      int
	limited    bool // Limit was called
	offset     int
	related    []string // SelectRelated paths, such as category__parent
	prefetch   []string // PrefetchRelated fields, such as tags
}

func (q query) clone() query {
	q.filters = slices.Clone(q.filters)
	q.conditions = slices.Clone(q.conditions)
	q.ordering = slices.Clone(q.ordering)
	q.related = slices.Clone(q.related)
	q.prefetch = slices.Clone(q.prefetch)
	return q
}

// builder collects a statement's parameters. Values only ever reach
// Postgres as parameters, never inside the SQL text.
type builder struct {
	args []any
}

func (b *builder) arg(v any) string {
	b.args = append(b.args, v)
	return "$" + strconv.Itoa(len(b.args))
}

func quote(name string) string { return pgx.Identifier{name}.Sanitize() }

func qualified(table, column string) string { return quote(table) + "." + quote(column) }

// where writes the WHERE clause of q's filters and Where conditions, or ""
// when there are none.
func (q query) where(m *schema.ModelInfo, b *builder) (string, error) {
	var conds []string
	for _, f := range q.filters {
		c, err := b.condition(m, f)
		if err != nil {
			return "", err
		}
		conds = append(conds, c)
	}
	for _, c := range q.conditions {
		s, err := c.sql(m, b)
		if err != nil {
			return "", err
		}
		if s != "" {
			conds = append(conds, s)
		}
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), nil
}

// orderBy writes the ORDER BY clause: OrderBy's fields, or else the model's
// Meta ordering, or else fallback ("" for none).
func (q query) orderBy(m *schema.ModelInfo, fallback string) (string, error) {
	names := m.Ordering
	if q.ordered {
		names = q.ordering
	}
	if len(names) == 0 {
		names = []string{fallback}
		if fallback == "" {
			return "", nil
		}
	}
	parts := make([]string, len(names))
	for i, name := range names {
		field, desc := strings.CutPrefix(name, "-")
		f, err := columnField(m, field)
		if err != nil {
			return "", err
		}
		parts[i] = qualified(m.Table, f.Column)
		if desc {
			parts[i] += " DESC"
		}
	}
	return " ORDER BY " + strings.Join(parts, ", "), nil
}

func (q query) checkSlice() error {
	if q.limited && q.limit < 0 || q.offset < 0 {
		return fmt.Errorf("painless: Limit and Offset can't be negative")
	}
	return nil
}

func (q query) sliceClause() string {
	var s string
	if q.limited {
		s += " LIMIT " + strconv.Itoa(q.limit)
	}
	if q.offset > 0 {
		s += " OFFSET " + strconv.Itoa(q.offset)
	}
	return s
}

// columnFields returns the fields stored in the model's table, in order:
// what SELECT reads and scanning fills.
func columnFields(m *schema.ModelInfo) []*schema.Field {
	var fields []*schema.Field
	for _, f := range m.Fields {
		if f.HasColumn() {
			fields = append(fields, f)
		}
	}
	return fields
}

// selectSQL reads the model's columns for the rows q describes, ordered by
// fallback when neither OrderBy nor Meta orders them. It also returns the
// SelectRelated joins, whose columns follow the model's, for scanning.
func (q query) selectSQL(m *schema.ModelInfo, fallbackOrder string) (string, []any, []join, error) {
	if err := q.checkSlice(); err != nil {
		return "", nil, nil, err
	}
	b := &builder{}
	where, err := q.where(m, b)
	if err != nil {
		return "", nil, nil, err
	}
	order, err := q.orderBy(m, fallbackOrder)
	if err != nil {
		return "", nil, nil, err
	}
	joins, err := q.joins(m)
	if err != nil {
		return "", nil, nil, err
	}
	var cols []string
	for _, f := range columnFields(m) {
		cols = append(cols, qualified(m.Table, f.Column))
	}
	from := quote(m.Table)
	for _, j := range joins {
		for _, f := range columnFields(j.model) {
			cols = append(cols, qualified(j.alias, f.Column))
		}
		parent := m.Table
		if j.parent >= 0 {
			parent = joins[j.parent].alias
		}
		from += " LEFT JOIN " + quote(j.model.Table) + " AS " + quote(j.alias) +
			" ON " + qualified(j.alias, "id") + " = " + qualified(parent, j.field.Column)
	}
	sql := "SELECT " + strings.Join(cols, ", ") + " FROM " + from + where + order + q.sliceClause()
	return sql, b.args, joins, nil
}

// fromSQL is the FROM, WHERE and slice clauses of the rows q describes, for
// Count and Exists, which select no columns.
func (q query) fromSQL(m *schema.ModelInfo) (string, []any, error) {
	if err := q.checkSlice(); err != nil {
		return "", nil, err
	}
	b := &builder{}
	where, err := q.where(m, b)
	if err != nil {
		return "", nil, err
	}
	return " FROM " + quote(m.Table) + where + q.sliceClause(), b.args, nil
}

func (q query) countSQL(m *schema.ModelInfo) (string, []any, error) {
	from, args, err := q.fromSQL(m)
	if err != nil {
		return "", nil, err
	}
	if !q.limited && q.offset == 0 {
		return "SELECT count(*)" + from, args, nil
	}
	// count(*) ignores LIMIT and OFFSET, so the sliced rows are counted in a
	// subquery.
	return "SELECT count(*) FROM (SELECT 1" + from + ") AS sliced", args, nil
}

func (q query) existsSQL(m *schema.ModelInfo) (string, []any, error) {
	from, args, err := q.fromSQL(m)
	if err != nil {
		return "", nil, err
	}
	return "SELECT EXISTS (SELECT 1" + from + ")", args, nil
}

// checkBulk refuses Limit and Offset on bulk writes, as Django refuses
// updating or deleting a sliced QuerySet.
func (q query) checkBulk(what string) error {
	if q.limited || q.offset != 0 {
		return fmt.Errorf("painless: Cannot use Limit or Offset with %s", what)
	}
	return nil
}

// Set gives new values by field name for QuerySet.Update:
//
//	qs.Update(ctx, painless.Set{"in_stock": false, "price": 9.5})
type Set map[string]any

func (q query) updateSQL(m *schema.ModelInfo, set Set) (string, []any, error) {
	if err := q.checkBulk("Update"); err != nil {
		return "", nil, err
	}
	if len(set) == 0 {
		return "", nil, fmt.Errorf("painless: Update needs at least one field to set")
	}
	b := &builder{}
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	slices.Sort(names)
	assignments := make([]string, len(names))
	for i, name := range names {
		f, err := columnField(m, name)
		if err != nil {
			return "", nil, err
		}
		v, err := columnValue(f, set[name])
		if err != nil {
			return "", nil, err
		}
		if v == nil && !f.Null {
			return "", nil, fmt.Errorf("painless: Field '%s' can't be set to NULL", f.Name)
		}
		assignments[i] = quote(f.Column) + " = " + b.arg(v)
	}
	where, err := q.where(m, b)
	if err != nil {
		return "", nil, err
	}
	return "UPDATE " + quote(m.Table) + " SET " + strings.Join(assignments, ", ") + where, b.args, nil
}

func (q query) deleteSQL(m *schema.ModelInfo) (string, []any, error) {
	if err := q.checkBulk("Delete"); err != nil {
		return "", nil, err
	}
	b := &builder{}
	where, err := q.where(m, b)
	if err != nil {
		return "", nil, err
	}
	return "DELETE FROM " + quote(m.Table) + where, b.args, nil
}
