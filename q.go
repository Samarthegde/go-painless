package painless

import (
	"slices"
	"strings"

	"github.com/Samarthegde/go-painless/schema"
)

// Condition is a Django Q object: lookups joined with AND and OR, and
// negated with Not, for QuerySet.Where. Make one with Q, And, Or or Not.
// The zero Condition, like Django's empty Q(), matches every row.
type Condition struct {
	op       string // "AND" or "OR" for a group, "" for one lookup
	lookup   filter
	children []Condition
	negate   bool
}

// Q is one lookup, written as for Filter, as a Condition:
//
//	painless.Q("title__icontains", "red").Or(painless.Q("body__icontains", "red"))
func Q(lookup string, value any) Condition {
	return Condition{lookup: filter{lookup: lookup, value: value}}
}

// And matches the rows every condition matches. With none, it matches
// every row.
func And(conditions ...Condition) Condition {
	return Condition{op: "AND", children: slices.Clone(conditions)}
}

// Or matches the rows any condition matches. With none, it matches every
// row, as Django's empty Q() does.
func Or(conditions ...Condition) Condition {
	return Condition{op: "OR", children: slices.Clone(conditions)}
}

// Not matches the rows c does not, like Django's ~Q. Like Exclude, it keeps
// rows where c is unknown because a column is NULL.
func Not(c Condition) Condition {
	c.negate = !c.negate
	return c
}

// And matches the rows both c and other match.
func (c Condition) And(other Condition) Condition { return And(c, other) }

// Or matches the rows c or other matches.
func (c Condition) Or(other Condition) Condition { return Or(c, other) }

// Where keeps the rows matching c, as Django's filter(Q(...)) does. It
// combines with Filter, Exclude and other Where calls by AND.
//
//	qs.Where(painless.Q("price__lt", 10).Or(painless.Q("in_stock", false)))
func (qs *QuerySet[T]) Where(c Condition) *QuerySet[T] {
	return qs.with(func(q *query) { q.conditions = append(q.conditions, c) })
}

// sql writes c's condition, adding its values to b, or "" when c matches
// every row.
func (c Condition) sql(m *schema.ModelInfo, b *builder) (string, error) {
	var cond string
	if c.op == "" {
		if c.lookup.lookup == "" {
			return "", nil // the empty Q()
		}
		s, err := b.condition(m, c.lookup)
		if err != nil {
			return "", err
		}
		cond = s
	} else {
		var parts []string
		for _, child := range c.children {
			s, err := child.sql(m, b)
			if err != nil {
				return "", err
			}
			if s != "" {
				parts = append(parts, s)
			}
		}
		if len(parts) == 0 {
			return "", nil
		}
		cond = "(" + strings.Join(parts, " "+c.op+" ") + ")"
	}
	if c.negate {
		// As for Exclude: a condition that is unknown because of a NULL
		// column counts as false, so its negation keeps the row.
		return "NOT COALESCE(" + cond + ", FALSE)", nil
	}
	return cond, nil
}
