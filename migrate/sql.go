package migrate

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/Samarthegde/go-painless/schema"
)

// errIrreversible is returned by an operation that can't be undone.
var errIrreversible = errors.New("not reversible")

// indexName names the index of a db_index or foreign key column. Like the
// constraint names in package schema (schema.UniqueName and the others), it
// depends only on the table and column, so the SQL for any migration can be
// written without asking the database. Operations that rename a table or
// column rename these with it.
func indexName(table, column string) string {
	return schema.ConstraintName(table, []string{column}, "")
}

// quote makes a Postgres identifier, so keywords such as order and user work
// as names.
func quote(ident string) string { return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"` }

func quoteAll(idents []string) string {
	quoted := make([]string, len(idents))
	for i, id := range idents {
		quoted[i] = quote(id)
	}
	return strings.Join(quoted, ", ")
}

// literal writes a normalized value as a SQL constant. DDL can't take
// parameters, so defaults are written into the statement.
func literal(v any) string {
	switch x := v.(type) {
	case string:
		quoted := "'" + strings.ReplaceAll(x, "'", "''") + "'"
		if strings.Contains(x, `\`) {
			// An escape string reads the same whatever standard_conforming_strings says.
			return "E" + strings.ReplaceAll(quoted, `\`, `\\`)
		}
		return quoted
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		switch {
		case math.IsNaN(x):
			return "'NaN'"
		case math.IsInf(x, 1):
			return "'Infinity'"
		case math.IsInf(x, -1):
			return "'-Infinity'"
		}
		return strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		panic(fmt.Sprintf("migrate: literal of unnormalized value %v (%T)", v, v))
	}
}

func columnType(f Field) string { return schema.ColumnType(f.Type, f.MaxLength) }

// columnDefinition is a column as written in CREATE TABLE or ADD COLUMN. A
// non-nil def becomes its DEFAULT.
func columnDefinition(f Field, def any) string {
	if f.Type == Auto {
		return quote(f.Column) + " bigserial NOT NULL PRIMARY KEY"
	}
	var b strings.Builder
	b.WriteString(quote(f.Column) + " " + columnType(f))
	if def != nil {
		b.WriteString(" DEFAULT " + literal(def))
	}
	if f.Null {
		b.WriteString(" NULL")
	} else {
		b.WriteString(" NOT NULL")
	}
	return b.String()
}

// foreignKeyClause is the FOREIGN KEY part of a constraint for f, whose
// target is looked up in s.
func foreignKeyClause(s *State, f Field) string {
	return fmt.Sprintf("FOREIGN KEY (%s) REFERENCES %s (%s) ON DELETE %s",
		quote(f.Column), quote(s.target(f.To).Table), quote("id"), f.OnDelete.SQL())
}

// dbObject is a named constraint or index.
type dbObject struct {
	name    string
	isIndex bool
}

// fieldObjects lists the constraints and indexes field f owns on table.
func fieldObjects(table string, f Field) []dbObject {
	var objs []dbObject
	if f.Unique {
		objs = append(objs, dbObject{schema.UniqueName(table, f.Column), false})
	}
	if f.indexed() {
		objs = append(objs, dbObject{indexName(table, f.Column), true})
	}
	if f.Type == ForeignKey {
		objs = append(objs, dbObject{schema.ForeignKeyName(table, f.Column), false})
	}
	return objs
}

// joinObjects lists the constraints and index of a join table, as
// createJoinTableSQL names them.
func joinObjects(table, from, to string) []dbObject {
	return []dbObject{
		{schema.UniqueTogetherName(table, []string{from, to}), false},
		{schema.ForeignKeyName(table, from), false},
		{schema.ForeignKeyName(table, to), false},
		{indexName(table, to), true},
	}
}

func groupColumns(m *ModelState, group []string) []string {
	columns := make([]string, len(group))
	for i, name := range group {
		columns[i] = m.Field(name).Column
	}
	return columns
}

func createIndexSQL(name, table string, columns []string) string {
	return fmt.Sprintf("CREATE INDEX %s ON %s (%s)", quote(name), quote(table), strings.Join(columns, ", "))
}

// metaIndexSQL creates one of a model's Meta indexes.
func metaIndexSQL(m *ModelState, idx Index) string {
	columns := make([]string, len(idx.Fields))
	for i, name := range idx.Fields {
		bare, desc := strings.CutPrefix(name, "-")
		columns[i] = quote(m.Field(bare).Column)
		if desc {
			columns[i] += " DESC"
		}
	}
	return createIndexSQL(idx.Name, m.Table, columns)
}

// createModelSQL creates model m's table, its indexes and its join tables.
// Related tables are looked up in s, which holds m.
func createModelSQL(s *State, m *ModelState) []string {
	var lines, constraints, after []string
	for _, f := range m.Fields {
		if !f.hasColumn() {
			continue
		}
		lines = append(lines, columnDefinition(f, f.Default))
		if f.Unique {
			constraints = append(constraints, fmt.Sprintf("CONSTRAINT %s UNIQUE (%s)",
				quote(schema.UniqueName(m.Table, f.Column)), quote(f.Column)))
		}
		if f.Type == ForeignKey {
			constraints = append(constraints, fmt.Sprintf("CONSTRAINT %s %s",
				quote(schema.ForeignKeyName(m.Table, f.Column)), foreignKeyClause(s, f)))
		}
		if f.indexed() {
			after = append(after, createIndexSQL(indexName(m.Table, f.Column), m.Table, []string{quote(f.Column)}))
		}
	}
	for _, g := range m.UniqueTogether {
		columns := groupColumns(m, g)
		constraints = append(constraints, fmt.Sprintf("CONSTRAINT %s UNIQUE (%s)",
			quote(schema.UniqueTogetherName(m.Table, columns)), quoteAll(columns)))
	}
	stmts := []string{createTableSQL(m.Table, append(lines, constraints...))}
	stmts = append(stmts, after...)
	for _, idx := range m.Indexes {
		stmts = append(stmts, metaIndexSQL(m, idx))
	}
	for _, f := range m.Fields {
		if f.Type == ManyToMany {
			stmts = append(stmts, createJoinTableSQL(s, m, f)...)
		}
	}
	return stmts
}

func createTableSQL(table string, lines []string) string {
	return fmt.Sprintf("CREATE TABLE %s (\n    %s\n)", quote(table), strings.Join(lines, ",\n    "))
}

// createJoinTableSQL creates the join table of many-to-many field f of m:
// an id, a column for each side, each pair at most once, and links that go
// when either row is deleted. The unique pair already indexes the first
// column, so only the second gets its own index.
func createJoinTableSQL(s *State, m *ModelState, f Field) []string {
	from, to := joinColumns(m, f)
	j := f.JoinTable
	objs := joinObjects(j, from, to)
	link := func(obj dbObject, column, table string) string {
		return fmt.Sprintf("CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s (%s) ON DELETE CASCADE",
			quote(obj.name), quote(column), quote(table), quote("id"))
	}
	lines := []string{
		quote("id") + " bigserial NOT NULL PRIMARY KEY",
		quote(from) + " bigint NOT NULL",
		quote(to) + " bigint NOT NULL",
		fmt.Sprintf("CONSTRAINT %s UNIQUE (%s, %s)", quote(objs[0].name), quote(from), quote(to)),
		link(objs[1], from, m.Table),
		link(objs[2], to, s.target(f.To).Table),
	}
	return []string{
		createTableSQL(j, lines),
		createIndexSQL(objs[3].name, j, []string{quote(to)}),
	}
}

// dropModelSQL drops model m's join tables and then its table.
func dropModelSQL(m *ModelState) []string {
	var stmts []string
	for _, f := range m.Fields {
		if f.Type == ManyToMany {
			stmts = append(stmts, "DROP TABLE "+quote(f.JoinTable))
		}
	}
	return append(stmts, "DROP TABLE "+quote(m.Table))
}

// addFieldSQL adds field f of model m, with related tables looked up in s.
// A non-nil oneOff fills existing rows and is then dropped as the default.
func addFieldSQL(s *State, m *ModelState, f Field, oneOff any) ([]string, error) {
	if f.Type == ManyToMany {
		return createJoinTableSQL(s, m, f), nil
	}
	oneOff, err := normalizeValue(f.Type, oneOff)
	if err != nil {
		return nil, fmt.Errorf("OneOffDefault %w", err)
	}
	def := f.Default
	if def == nil {
		def = oneOff
	}
	t := quote(m.Table)
	stmts := []string{fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s", t, columnDefinition(f, def))}
	if f.Default == nil && oneOff != nil {
		stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s DROP DEFAULT", t, quote(f.Column)))
	}
	if f.Unique {
		stmts = append(stmts, addUniqueSQL(m.Table, f.Column))
	}
	if f.indexed() {
		stmts = append(stmts, createIndexSQL(indexName(m.Table, f.Column), m.Table, []string{quote(f.Column)}))
	}
	if f.Type == ForeignKey {
		stmts = append(stmts, addForeignKeySQL(s, m.Table, f))
	}
	return stmts, nil
}

func addUniqueSQL(table, column string) string {
	return fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s UNIQUE (%s)",
		quote(table), quote(schema.UniqueName(table, column)), quote(column))
}

func addForeignKeySQL(s *State, table string, f Field) string {
	return fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s %s",
		quote(table), quote(schema.ForeignKeyName(table, f.Column)), foreignKeyClause(s, f))
}

func dropConstraintSQL(table, name string) string {
	return fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s", quote(table), quote(name))
}

// removeFieldSQL drops field f of model m: its column, whose constraints and
// indexes go with it, or its join table.
func removeFieldSQL(m *ModelState, f Field) []string {
	if f.Type == ManyToMany {
		return []string{"DROP TABLE " + quote(f.JoinTable)}
	}
	return []string{fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s", quote(m.Table), quote(f.Column))}
}

// alterFieldSQL changes field name from its definition in model before to
// its definition in model after, with related tables looked up in s. A
// non-nil oneOff fills NULLs when the field becomes non-null.
func alterFieldSQL(s *State, before, after *ModelState, name string, oneOff any) ([]string, error) {
	nf := *after.Field(name)
	// First rename the column or join table, and what is named after it, so
	// the rest compares fields stored under the same names.
	mid := before.clone()
	of := mid.Field(name)
	of.Column, of.JoinTable = nf.Column, nf.JoinTable
	stmts := renameSQL(before, mid)
	if !nf.hasColumn() {
		return stmts, nil
	}
	o := *of
	t, c := quote(after.Table), quote(nf.Column)
	alter := func(format string, args ...any) {
		stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s ", t, c)+fmt.Sprintf(format, args...))
	}

	fkChanged := o.Type == ForeignKey && (nf.Type != ForeignKey || o.To != nf.To || o.OnDelete != nf.OnDelete)
	if fkChanged {
		stmts = append(stmts, dropConstraintSQL(after.Table, schema.ForeignKeyName(after.Table, o.Column)))
	}
	if o.Unique && !nf.Unique {
		stmts = append(stmts, dropConstraintSQL(after.Table, schema.UniqueName(after.Table, o.Column)))
	}
	if o.indexed() && !nf.indexed() {
		stmts = append(stmts, "DROP INDEX "+quote(indexName(after.Table, o.Column)))
	}
	if columnType(o) != columnType(nf) {
		if o.Default != nil {
			// The old default may not cast to the new type.
			alter("DROP DEFAULT")
			o.Default = nil
		}
		alter("TYPE %s USING %s::%s", columnType(nf), c, columnType(nf))
	}
	if o.Default != nf.Default {
		if nf.Default == nil {
			alter("DROP DEFAULT")
		} else {
			alter("SET DEFAULT %s", literal(nf.Default))
		}
	}
	switch {
	case o.Null && !nf.Null:
		oneOff, err := normalizeValue(nf.Type, oneOff)
		if err != nil {
			return nil, fmt.Errorf("OneOffDefault %w", err)
		}
		if oneOff != nil {
			stmts = append(stmts, fmt.Sprintf("UPDATE %s SET %s = %s WHERE %s IS NULL", t, c, literal(oneOff), c))
		}
		alter("SET NOT NULL")
	case !o.Null && nf.Null:
		alter("DROP NOT NULL")
	}
	if !o.Unique && nf.Unique {
		stmts = append(stmts, addUniqueSQL(after.Table, nf.Column))
	}
	if !o.indexed() && nf.indexed() {
		stmts = append(stmts, createIndexSQL(indexName(after.Table, nf.Column), after.Table, []string{c}))
	}
	if nf.Type == ForeignKey && (o.Type != ForeignKey || fkChanged) {
		stmts = append(stmts, addForeignKeySQL(s, after.Table, nf))
	}
	return stmts, nil
}

// renameSQL renames what differs between two states of one model whose
// fields and unique_together sets line up one to one, as they do across a
// rename: the table, columns, join tables and join columns, and the
// constraints and indexes named after them. Meta indexes keep their names.
func renameSQL(before, after *ModelState) []string {
	var stmts []string
	if before.Table != after.Table {
		stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s RENAME TO %s", quote(before.Table), quote(after.Table)))
	}
	renameColumn := func(table, from, to string) {
		if from != to {
			stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s", quote(table), quote(from), quote(to)))
		}
	}
	renameObject := func(table string, from, to dbObject) {
		switch {
		case from.name == to.name:
		case from.isIndex:
			stmts = append(stmts, fmt.Sprintf("ALTER INDEX %s RENAME TO %s", quote(from.name), quote(to.name)))
		default:
			stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s RENAME CONSTRAINT %s TO %s",
				quote(table), quote(from.name), quote(to.name)))
		}
	}
	for i, bf := range before.Fields {
		af := after.Fields[i]
		if !bf.hasColumn() {
			if bf.JoinTable != af.JoinTable {
				stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s RENAME TO %s", quote(bf.JoinTable), quote(af.JoinTable)))
			}
			bFrom, bTo := joinColumns(before, bf)
			aFrom, aTo := joinColumns(after, af)
			renameColumn(af.JoinTable, bFrom, aFrom)
			renameColumn(af.JoinTable, bTo, aTo)
			from, to := joinObjects(bf.JoinTable, bFrom, bTo), joinObjects(af.JoinTable, aFrom, aTo)
			for j := range from {
				renameObject(af.JoinTable, from[j], to[j])
			}
			continue
		}
		renameColumn(after.Table, bf.Column, af.Column)
		moved := bf
		moved.Column = af.Column
		from, to := fieldObjects(before.Table, bf), fieldObjects(after.Table, moved)
		for j := range from {
			renameObject(after.Table, from[j], to[j])
		}
	}
	for i, g := range before.UniqueTogether {
		from := schema.UniqueTogetherName(before.Table, groupColumns(before, g))
		to := schema.UniqueTogetherName(after.Table, groupColumns(after, after.UniqueTogether[i]))
		renameObject(after.Table, dbObject{name: from}, dbObject{name: to})
	}
	return stmts
}

// renameModelsSQL renames what a model rename changes, in the renamed model
// and in the join tables of models pointing to it.
func renameModelsSQL(before, after *State, app, oldName, newName string) []string {
	var stmts []string
	for _, bm := range before.Models() {
		am := after.models[bm.Label()]
		if bm.App == app && bm.Name == oldName {
			am = after.Model(app, newName)
		}
		stmts = append(stmts, renameSQL(bm, am)...)
	}
	return stmts
}

// uniqueTogetherSQL drops the unique_together sets of before that after
// lacks, and adds the ones after has that before lacked.
func uniqueTogetherSQL(before, after *ModelState) []string {
	key := func(g []string) string { return strings.Join(g, "\x00") }
	has := func(groups [][]string, g []string) bool {
		for _, other := range groups {
			if key(other) == key(g) {
				return true
			}
		}
		return false
	}
	var stmts []string
	for _, g := range before.UniqueTogether {
		if !has(after.UniqueTogether, g) {
			stmts = append(stmts, dropConstraintSQL(before.Table, schema.UniqueTogetherName(before.Table, groupColumns(before, g))))
		}
	}
	for _, g := range after.UniqueTogether {
		if !has(before.UniqueTogether, g) {
			columns := groupColumns(after, g)
			stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s UNIQUE (%s)",
				quote(after.Table), quote(schema.UniqueTogetherName(after.Table, columns)), quoteAll(columns)))
		}
	}
	return stmts
}

func sqlSteps(stmts []string) []Step {
	steps := make([]Step, len(stmts))
	for i, s := range stmts {
		steps[i] = Step{SQL: s}
	}
	return steps
}

func (o CreateModel) forwards(c change) ([]Step, error) {
	return sqlSteps(createModelSQL(c.after, c.after.Model(c.app, o.Name))), nil
}

func (o CreateModel) backwards(c change) ([]Step, error) {
	return sqlSteps(dropModelSQL(c.after.Model(c.app, o.Name))), nil
}

func (o DeleteModel) forwards(c change) ([]Step, error) {
	return sqlSteps(dropModelSQL(c.before.Model(c.app, o.Name))), nil
}

func (o DeleteModel) backwards(c change) ([]Step, error) {
	return sqlSteps(createModelSQL(c.before, c.before.Model(c.app, o.Name))), nil
}

func (o RenameModel) forwards(c change) ([]Step, error) {
	return sqlSteps(renameModelsSQL(c.before, c.after, c.app, o.OldName, o.NewName)), nil
}

func (o RenameModel) backwards(c change) ([]Step, error) {
	return sqlSteps(renameModelsSQL(c.after, c.before, c.app, o.NewName, o.OldName)), nil
}

func (o AlterModelTable) forwards(c change) ([]Step, error) {
	return sqlSteps(renameSQL(c.before.Model(c.app, o.Name), c.after.Model(c.app, o.Name))), nil
}

func (o AlterModelTable) backwards(c change) ([]Step, error) {
	return sqlSteps(renameSQL(c.after.Model(c.app, o.Name), c.before.Model(c.app, o.Name))), nil
}

func (o AddField) forwards(c change) ([]Step, error) {
	m := c.after.Model(c.app, o.Model)
	stmts, err := addFieldSQL(c.after, m, *m.Field(o.Field.Name), o.OneOffDefault)
	return sqlSteps(stmts), err
}

func (o AddField) backwards(c change) ([]Step, error) {
	m := c.after.Model(c.app, o.Model)
	return sqlSteps(removeFieldSQL(m, *m.Field(o.Field.Name))), nil
}

func (o RemoveField) forwards(c change) ([]Step, error) {
	m := c.before.Model(c.app, o.Model)
	return sqlSteps(removeFieldSQL(m, *m.Field(o.Name))), nil
}

func (o RemoveField) backwards(c change) ([]Step, error) {
	m := c.before.Model(c.app, o.Model)
	stmts, err := addFieldSQL(c.before, m, *m.Field(o.Name), nil)
	return sqlSteps(stmts), err
}

func (o AlterField) forwards(c change) ([]Step, error) {
	stmts, err := alterFieldSQL(c.after, c.before.Model(c.app, o.Model), c.after.Model(c.app, o.Model),
		o.Field.Name, o.OneOffDefault)
	return sqlSteps(stmts), err
}

func (o AlterField) backwards(c change) ([]Step, error) {
	stmts, err := alterFieldSQL(c.before, c.after.Model(c.app, o.Model), c.before.Model(c.app, o.Model),
		o.Field.Name, nil)
	return sqlSteps(stmts), err
}

func (o RenameField) forwards(c change) ([]Step, error) {
	return sqlSteps(renameSQL(c.before.Model(c.app, o.Model), c.after.Model(c.app, o.Model))), nil
}

func (o RenameField) backwards(c change) ([]Step, error) {
	return sqlSteps(renameSQL(c.after.Model(c.app, o.Model), c.before.Model(c.app, o.Model))), nil
}

func (o AddIndex) forwards(c change) ([]Step, error) {
	return []Step{{SQL: metaIndexSQL(c.after.Model(c.app, o.Model), o.Index)}}, nil
}

func (o AddIndex) backwards(change) ([]Step, error) {
	return []Step{{SQL: "DROP INDEX " + quote(o.Index.Name)}}, nil
}

func (o RemoveIndex) forwards(change) ([]Step, error) {
	return []Step{{SQL: "DROP INDEX " + quote(o.Name)}}, nil
}

func (o RemoveIndex) backwards(c change) ([]Step, error) {
	m := c.before.Model(c.app, o.Model)
	for _, idx := range m.Indexes {
		if idx.Name == o.Name {
			return []Step{{SQL: metaIndexSQL(m, idx)}}, nil
		}
	}
	return nil, fmt.Errorf("%s has no index %s", m.Label(), o.Name)
}

func (o AlterUniqueTogether) forwards(c change) ([]Step, error) {
	return sqlSteps(uniqueTogetherSQL(c.before.Model(c.app, o.Model), c.after.Model(c.app, o.Model))), nil
}

func (o AlterUniqueTogether) backwards(c change) ([]Step, error) {
	return sqlSteps(uniqueTogetherSQL(c.after.Model(c.app, o.Model), c.before.Model(c.app, o.Model))), nil
}

func (o RunSQL) forwards(change) ([]Step, error) {
	return []Step{{SQL: trimSQL(o.SQL)}}, nil
}

func (o RunSQL) backwards(change) ([]Step, error) {
	if strings.TrimSpace(o.ReverseSQL) == "" {
		return nil, errIrreversible
	}
	return []Step{{SQL: trimSQL(o.ReverseSQL)}}, nil
}

// trimSQL drops surrounding space and a final semicolon, which sqlmigrate
// adds back when it prints the statement.
func trimSQL(sql string) string {
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(sql), ";"))
}

func (o RunGo) forwards(change) ([]Step, error) {
	return []Step{{Code: o.Code}}, nil
}

func (o RunGo) backwards(change) ([]Step, error) {
	if o.ReverseCode == nil {
		return nil, errIrreversible
	}
	return []Step{{Code: o.ReverseCode}}, nil
}
