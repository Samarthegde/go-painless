package schema

import (
	"fmt"
	"strings"
)

// Problem is one mistake found by the startup checks. Object names where it
// is, such as catalog.Product.title or catalog.Product.Meta.
type Problem struct {
	Object  string
	Message string
}

func (p Problem) String() string { return p.Object + ": " + p.Message }

// CheckError lists every problem the startup checks found, like Django's
// SystemCheckError.
type CheckError struct {
	Problems []Problem
}

func (e *CheckError) Error() string {
	var b strings.Builder
	noun := "problems"
	if len(e.Problems) == 1 {
		noun = "problem"
	}
	fmt.Fprintf(&b, "system check found %d %s:", len(e.Problems), noun)
	for _, p := range e.Problems {
		b.WriteString("\n  ")
		b.WriteString(p.String())
	}
	return b.String()
}

// check runs the checks that need every model: relations, many-to-many join
// tables, Meta, and names that must be unique.
func (r *Registry) check() []Problem {
	var problems []Problem
	for _, m := range r.models {
		problems = append(problems, r.resolveRelations(m)...)
		problems = append(problems, checkFieldNames(m)...)
		problems = append(problems, applyMeta(m)...)
	}
	return append(problems, r.checkUniqueNames()...)
}

// resolveRelations links each relation to the model it points to and names
// many-to-many join tables and their columns.
func (r *Registry) resolveRelations(m *ModelInfo) []Problem {
	var problems []Problem
	for _, f := range m.Fields {
		if !f.IsRelation() {
			continue
		}
		related, ok := r.Model(f.Target)
		if !ok {
			kind := map[FieldType]string{TypeForeignKey: "ForeignKey", TypeManyToMany: "ManyToMany"}[f.Type]
			problems = append(problems, Problem{m.Label() + "." + f.Name, fmt.Sprintf(
				"%s points to %s, which is not registered in any painless.App", kind, f.Target)})
			continue
		}
		f.Related = related
		if f.Type != TypeManyToMany {
			continue
		}
		f.JoinTable = f.dbTable
		if f.JoinTable == "" {
			f.JoinTable = JoinTableName(m.Table, f.Name)
		}
		from, to := m.ModelName()+"_id", related.ModelName()+"_id"
		if from == to {
			// A model linked to itself, as Django names it.
			from, to = "from_"+from, "to_"+to
		}
		f.JoinFromColumn, f.JoinToColumn = from, to
	}
	return problems
}

// checkFieldNames reports two fields with the same name or column.
func checkFieldNames(m *ModelInfo) []Problem {
	var problems []Problem
	names := map[string]string{}
	columns := map[string]string{}
	for _, f := range m.Fields {
		obj := m.Label() + "." + f.Name
		if other, dup := names[f.Name]; dup {
			problems = append(problems, Problem{obj, fmt.Sprintf(
				"field name %q is already used by Go field %s", f.Name, other)})
			continue
		}
		names[f.Name] = f.GoName
		if !f.HasColumn() {
			continue
		}
		if other, dup := columns[f.Column]; dup {
			problems = append(problems, Problem{obj, fmt.Sprintf(
				"column %q is already used by %s.%s", f.Column, m.Label(), other)})
			continue
		}
		columns[f.Column] = f.Name
	}
	return problems
}

// applyMeta checks the field names Meta refers to and fills in the model's
// ordering, indexes and unique_together.
func applyMeta(m *ModelInfo) []Problem {
	obj := m.Label() + ".Meta"
	var problems []Problem
	// fieldColumn returns the column of a field Meta names, with "-" kept
	// when descending is allowed, or "" after reporting an unknown name.
	fieldColumn := func(where, name string, allowDesc bool) string {
		bare, desc := name, false
		if allowDesc {
			bare, desc = strings.CutPrefix(name, "-")
		}
		f := m.Field(bare)
		if f == nil || !f.HasColumn() {
			problems = append(problems, Problem{obj, fmt.Sprintf(
				"%s refers to unknown field %q. Choices are: %s", where, name, strings.Join(columnFieldNames(m), ", "))})
			return ""
		}
		if desc {
			return "-" + f.Column
		}
		return f.Column
	}

	for _, name := range m.meta.Ordering {
		fieldColumn("Ordering", name, true)
	}
	m.Ordering = m.meta.Ordering

	for i, idx := range m.meta.Indexes {
		where := fmt.Sprintf("Indexes[%d]", i)
		if len(idx.Fields) == 0 {
			problems = append(problems, Problem{obj, where + " needs at least one field"})
			continue
		}
		var columns []string
		for _, name := range idx.Fields {
			columns = append(columns, fieldColumn(where, name, true))
		}
		if len(idx.Name) > MaxIdentifierLength {
			problems = append(problems, Problem{obj, fmt.Sprintf(
				"%s name %q is longer than Postgres's %d-character limit", where, idx.Name, MaxIdentifierLength)})
		}
		if idx.Name == "" && columns[0] != "" {
			idx.Name = IndexName(m.Table, columns)
		}
		m.Indexes = append(m.Indexes, Index{Fields: idx.Fields, Name: idx.Name})
	}

	for i, group := range m.meta.UniqueTogether {
		where := fmt.Sprintf("UniqueTogether[%d]", i)
		if len(group) == 0 {
			problems = append(problems, Problem{obj, where + " needs at least one field"})
			continue
		}
		for _, name := range group {
			fieldColumn(where, name, false)
		}
	}
	m.UniqueTogether = m.meta.UniqueTogether
	return problems
}

// columnFieldNames lists, sorted, the fields Meta may refer to: those with
// a column.
func columnFieldNames(m *ModelInfo) []string {
	var names []string
	for _, name := range m.FieldNames() {
		if m.Field(name).HasColumn() {
			names = append(names, name)
		}
	}
	return names
}

// checkUniqueNames reports two models or join tables using the same table,
// and two indexes with the same name, which Postgres would refuse.
func (r *Registry) checkUniqueNames() []Problem {
	var problems []Problem
	tables := map[string]string{}
	claimTable := func(obj, table string) {
		if other, dup := tables[table]; dup {
			problems = append(problems, Problem{obj, fmt.Sprintf("table %q is already used by %s", table, other)})
			return
		}
		tables[table] = obj
	}
	indexes := map[string]string{}
	for _, m := range r.models {
		claimTable(m.Label(), m.Table)
		for _, f := range m.Fields {
			if f.Type == TypeManyToMany && f.JoinTable != "" {
				claimTable(m.Label()+"."+f.Name, f.JoinTable)
			}
		}
		for _, idx := range m.Indexes {
			if idx.Name == "" {
				continue
			}
			if other, dup := indexes[idx.Name]; dup {
				problems = append(problems, Problem{m.Label() + ".Meta", fmt.Sprintf(
					"index name %q is already used by %s", idx.Name, other)})
				continue
			}
			indexes[idx.Name] = m.Label()
		}
	}
	return problems
}
