package migrate

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Samarthegde/go-painless/schema"
)

// FieldType is the kind of column a field maps to.
type FieldType = schema.FieldType

// The field types, named for migration files.
const (
	Auto       = schema.TypeAuto       // the id primary key: bigserial
	Varchar    = schema.TypeVarchar    // varchar(MaxLength)
	Text       = schema.TypeText       // text
	BigInt     = schema.TypeBigInt     // bigint
	Integer    = schema.TypeInteger    // integer
	SmallInt   = schema.TypeSmallInt   // smallint
	Double     = schema.TypeDouble     // double precision
	Real       = schema.TypeReal       // real
	Boolean    = schema.TypeBoolean    // boolean
	Timestamp  = schema.TypeTimestamp  // timestamptz
	Date       = schema.TypeDate       // date
	ForeignKey = schema.TypeForeignKey // a bigint column with a foreign key constraint
	ManyToMany = schema.TypeManyToMany // a join table
)

// OnDelete says what happens to rows pointing at a deleted row.
type OnDelete = schema.OnDelete

// The on_delete choices.
const (
	Cascade   = schema.Cascade
	Protect   = schema.Protect
	SetNull   = schema.SetNull
	Restrict  = schema.Restrict
	DoNothing = schema.DoNothing
)

// Operation is one change a migration makes. The operations are the types in
// this package, such as CreateModel and AddField.
type Operation interface {
	// Describe says what the operation does, such as "Add field title to
	// product".
	Describe() string
	// apply makes the operation's change to the state of app's models. On
	// error s may be partly changed, and the caller discards it.
	apply(app string, s *State) error
	// forwards returns the steps that make the change in the database.
	forwards(c change) ([]Step, error)
	// backwards returns the steps that undo it, or errIrreversible.
	backwards(c change) ([]Step, error)
}

// change is one operation's context: its app and the states before and after
// it.
type change struct {
	app           string
	before, after *State
}

// CreateModel creates a model's table, its indexes and constraints, and the
// join tables of its many-to-many fields. Fields lists every field, the id
// primary key first. Table defaults to Django's <app>_<lowercased name>.
type CreateModel struct {
	Name           string
	Table          string
	Fields         []Field
	Indexes        []Index
	UniqueTogether [][]string
}

// DeleteModel drops a model's table and its join tables. Rolling it back
// recreates them empty.
type DeleteModel struct {
	Name string
}

// RenameModel renames a model. A table, join table or join column still
// carrying its default name follows the new model name, as in Django.
type RenameModel struct {
	OldName string
	NewName string
}

// AlterModelTable renames a model's table. An empty Table means the default
// name. Join tables still carrying their default names follow it.
type AlterModelTable struct {
	Name  string
	Table string
}

// AddField adds a field to a model. OneOffDefault fills existing rows when a
// non-null field without a Default is added to a table that may have rows; it
// is not kept as the column's default.
type AddField struct {
	Model         string
	Field         Field
	OneOffDefault any
}

// RemoveField removes a field and its column, or its join table.
type RemoveField struct {
	Model string
	Name  string
}

// AlterField changes a field to the definition given, which names an
// existing field. OneOffDefault fills rows holding NULL when a nullable field
// becomes non-null.
type AlterField struct {
	Model         string
	Field         Field
	OneOffDefault any
}

// RenameField renames a field. A column or join table still carrying its
// default name follows the new field name.
type RenameField struct {
	Model   string
	OldName string
	NewName string
}

// AddIndex creates an index named in a model's Meta.
type AddIndex struct {
	Model string
	Index Index
}

// RemoveIndex drops an index named in a model's Meta.
type RemoveIndex struct {
	Model string
	Name  string
}

// AlterUniqueTogether sets a model's unique_together to the sets given,
// replacing the ones it had.
type AlterUniqueTogether struct {
	Model          string
	UniqueTogether [][]string
}

// RunSQL runs hand-written SQL, which may hold several statements. Without
// ReverseSQL the migration can't be rolled back. It does not change the
// models' state.
type RunSQL struct {
	SQL        string
	ReverseSQL string
}

// RunGo runs a data migration inside the migration's transaction. Without
// ReverseCode the migration can't be rolled back. It uses today's model
// structs, not historical ones, so prefer SQL for data migrations that must
// keep working as models change.
type RunGo struct {
	Code        func(ctx context.Context, tx pgx.Tx) error
	ReverseCode func(ctx context.Context, tx pgx.Tx) error
}

// Descriptions match the ones Django prints for the migrations it generates.
// Its autodetector gives CreateModel, DeleteModel and RenameModel the model's
// name as written, and every other operation the lowercased name.

func (o CreateModel) Describe() string { return "Create model " + o.Name }
func (o DeleteModel) Describe() string { return "Delete model " + o.Name }
func (o RenameModel) Describe() string { return "Rename model " + o.OldName + " to " + o.NewName }
func (o AlterModelTable) Describe() string {
	return fmt.Sprintf("Rename table for %s to %s", strings.ToLower(o.Name), orDefault(o.Table))
}
func (o AddField) Describe() string {
	return "Add field " + o.Field.Name + " to " + strings.ToLower(o.Model)
}
func (o RemoveField) Describe() string {
	return "Remove field " + o.Name + " from " + strings.ToLower(o.Model)
}
func (o AlterField) Describe() string {
	return "Alter field " + o.Field.Name + " on " + strings.ToLower(o.Model)
}
func (o RenameField) Describe() string {
	return "Rename field " + o.OldName + " on " + strings.ToLower(o.Model) + " to " + o.NewName
}
func (o AddIndex) Describe() string {
	return fmt.Sprintf("Create index %s on field(s) %s of model %s",
		o.Index.Name, strings.Join(o.Index.Fields, ", "), strings.ToLower(o.Model))
}
func (o RemoveIndex) Describe() string {
	return "Remove index " + o.Name + " from " + strings.ToLower(o.Model)
}
func (o AlterUniqueTogether) Describe() string {
	return fmt.Sprintf("Alter unique_together for %s (%d constraint(s))", strings.ToLower(o.Model), len(o.UniqueTogether))
}
func (o RunSQL) Describe() string { return "Raw SQL operation" }
func (o RunGo) Describe() string  { return "Raw Go operation" }

func orDefault(table string) string {
	if table == "" {
		return "(default)"
	}
	return table
}

func (s *State) model(app, name string) (*ModelState, error) {
	m := s.Model(app, name)
	if m == nil {
		return nil, fmt.Errorf("model %s.%s does not exist at this point in the migrations", app, name)
	}
	return m, nil
}

// field returns the named field of m, refusing the id primary key, which
// operations can't change.
func (m *ModelState) field(name string) (*Field, error) {
	f := m.Field(name)
	if f == nil {
		return nil, fmt.Errorf("%s has no field %s", m.Label(), name)
	}
	if f.Type == Auto {
		return nil, fmt.Errorf("the id primary key of %s can't be changed", m.Label())
	}
	return f, nil
}

// columnUser names the field of m, other than except, stored in column, or "".
func (m *ModelState) columnUser(column, except string) string {
	for _, f := range m.Fields {
		if f.Name != except && f.hasColumn() && f.Column == column {
			return f.Name
		}
	}
	return ""
}

func (o CreateModel) apply(app string, s *State) error {
	if o.Name == "" {
		return fmt.Errorf("CreateModel needs a Name")
	}
	if s.Model(app, o.Name) != nil {
		return fmt.Errorf("model %s.%s already exists", app, o.Name)
	}
	m := &ModelState{App: app, Name: o.Name, Table: o.Table}
	if m.Table == "" {
		m.Table = schema.TableName(app, o.Name)
	}
	if owner := s.tableOwner(m.Table); owner != "" {
		return fmt.Errorf("table %q is already used by %s", m.Table, owner)
	}
	autos := 0
	for _, f := range o.Fields {
		f, err := resolveField(s, m, f)
		if err != nil {
			return err
		}
		if m.Field(f.Name) != nil {
			return fmt.Errorf("field %s is listed twice", f.Name)
		}
		if f.hasColumn() {
			if other := m.columnUser(f.Column, ""); other != "" {
				return fmt.Errorf("field %s uses column %q, already used by %s", f.Name, f.Column, other)
			}
		} else if err := checkJoinTable(s, m, f); err != nil {
			return err
		}
		if f.Type == Auto {
			autos++
			if f.Name != "id" {
				return fmt.Errorf("the Auto primary key must be named id, not %s", f.Name)
			}
		}
		m.Fields = append(m.Fields, f)
	}
	if autos != 1 {
		return fmt.Errorf("a model needs exactly one Auto field, the id primary key")
	}
	if err := checkFieldRefs(m, o.Indexes, o.UniqueTogether); err != nil {
		return err
	}
	for _, idx := range o.Indexes {
		if err := checkIndexName(s, m, idx.Name); err != nil {
			return err
		}
		m.Indexes = append(m.Indexes, Index{Name: idx.Name, Fields: slices.Clone(idx.Fields)})
	}
	m.UniqueTogether = cloneGroups(o.UniqueTogether)
	s.models[m.Label()] = m
	return nil
}

// checkJoinTable reports a many-to-many field whose join table is already
// used by a model, or by another field of m.
func checkJoinTable(s *State, m *ModelState, f Field) error {
	if owner := s.tableOwner(f.JoinTable); owner != "" && owner != m.Label()+"."+f.Name {
		return fmt.Errorf("field %s: table %q is already used by %s", f.Name, f.JoinTable, owner)
	}
	if f.JoinTable == m.Table {
		return fmt.Errorf("field %s: table %q is already used by %s", f.Name, f.JoinTable, m.Label())
	}
	for _, other := range m.Fields {
		if other.Name != f.Name && other.Type == ManyToMany && other.JoinTable == f.JoinTable {
			return fmt.Errorf("field %s: table %q is already used by %s.%s", f.Name, f.JoinTable, m.Label(), other.Name)
		}
	}
	return nil
}

// checkIndexName reports an index name already used in the state, or in m.
func checkIndexName(s *State, m *ModelState, name string) error {
	owner := s.indexOwner(name)
	if owner == "" && slices.ContainsFunc(m.Indexes, func(i Index) bool { return i.Name == name }) {
		owner = m.Label()
	}
	if owner != "" {
		return fmt.Errorf("index name %q is already used by %s", name, owner)
	}
	return nil
}

func (o DeleteModel) apply(app string, s *State) error {
	m, err := s.model(app, o.Name)
	if err != nil {
		return err
	}
	if refs := s.references(m.Label()); len(refs) > 0 {
		return fmt.Errorf("%s is still referred to by %s; remove or alter those fields first",
			m.Label(), strings.Join(refs, ", "))
	}
	delete(s.models, m.Label())
	return nil
}

func (o RenameModel) apply(app string, s *State) error {
	m, err := s.model(app, o.OldName)
	if err != nil {
		return err
	}
	if o.NewName == "" || o.NewName == o.OldName {
		return fmt.Errorf("RenameModel needs a NewName different from the old one")
	}
	if s.Model(app, o.NewName) != nil {
		return fmt.Errorf("model %s.%s already exists", app, o.NewName)
	}
	oldLabel, oldTable := m.Label(), m.Table
	delete(s.models, oldLabel)
	m.Name = o.NewName
	if m.Table == schema.TableName(app, o.OldName) {
		m.Table = schema.TableName(app, o.NewName)
		if owner := s.tableOwner(m.Table); owner != "" {
			return fmt.Errorf("table %q is already used by %s", m.Table, owner)
		}
	}
	if err := followJoinTables(s, m, oldTable); err != nil {
		return err
	}
	s.models[m.Label()] = m
	for _, other := range s.models {
		for i := range other.Fields {
			if other.Fields[i].To == oldLabel {
				other.Fields[i].To = m.Label()
			}
		}
	}
	return nil
}

func (o AlterModelTable) apply(app string, s *State) error {
	m, err := s.model(app, o.Name)
	if err != nil {
		return err
	}
	table := o.Table
	if table == "" {
		table = schema.TableName(app, o.Name)
	}
	if len(table) > schema.MaxIdentifierLength {
		return fmt.Errorf("table %q is longer than Postgres's %d-character limit", table, schema.MaxIdentifierLength)
	}
	if owner := s.tableOwner(table); owner != "" && owner != m.Label() {
		return fmt.Errorf("table %q is already used by %s", table, owner)
	}
	oldTable := m.Table
	m.Table = table
	return followJoinTables(s, m, oldTable)
}

// followJoinTables renames the join tables of m that still carry the default
// name for oldTable.
func followJoinTables(s *State, m *ModelState, oldTable string) error {
	for i, f := range m.Fields {
		if f.Type != ManyToMany || f.JoinTable != schema.JoinTableName(oldTable, f.Name) {
			continue
		}
		f.JoinTable = schema.JoinTableName(m.Table, f.Name)
		if err := checkJoinTable(s, m, f); err != nil {
			return err
		}
		m.Fields[i] = f
	}
	return nil
}

func (o AddField) apply(app string, s *State) error {
	m, err := s.model(app, o.Model)
	if err != nil {
		return err
	}
	f, err := resolveField(s, m, o.Field)
	if err != nil {
		return err
	}
	if f.Type == Auto {
		return fmt.Errorf("the id primary key can't be added")
	}
	if m.Field(f.Name) != nil {
		return fmt.Errorf("%s already has a field %s", m.Label(), f.Name)
	}
	if f.hasColumn() {
		if other := m.columnUser(f.Column, ""); other != "" {
			return fmt.Errorf("field %s uses column %q, already used by %s", f.Name, f.Column, other)
		}
	} else if err := checkJoinTable(s, m, f); err != nil {
		return err
	}
	if o.OneOffDefault != nil {
		if !f.hasColumn() || f.Null || f.Default != nil {
			return fmt.Errorf("OneOffDefault is only for a non-null field without a Default")
		}
		if _, err := normalizeValue(f.Type, o.OneOffDefault); err != nil {
			return fmt.Errorf("OneOffDefault %w", err)
		}
	}
	m.Fields = append(m.Fields, f)
	return nil
}

func (o RemoveField) apply(app string, s *State) error {
	m, err := s.model(app, o.Model)
	if err != nil {
		return err
	}
	if _, err := m.field(o.Name); err != nil {
		return err
	}
	for _, idx := range m.Indexes {
		for _, name := range idx.Fields {
			if strings.TrimPrefix(name, "-") == o.Name {
				return fmt.Errorf("%s.%s is used by index %s; remove the index first", m.Label(), o.Name, idx.Name)
			}
		}
	}
	for _, g := range m.UniqueTogether {
		if slices.Contains(g, o.Name) {
			return fmt.Errorf("%s.%s is used by unique_together; alter it first", m.Label(), o.Name)
		}
	}
	m.Fields = slices.DeleteFunc(m.Fields, func(f Field) bool { return f.Name == o.Name })
	return nil
}

func (o AlterField) apply(app string, s *State) error {
	m, err := s.model(app, o.Model)
	if err != nil {
		return err
	}
	old, err := m.field(o.Field.Name)
	if err != nil {
		return err
	}
	f, err := resolveField(s, m, o.Field)
	if err != nil {
		return err
	}
	switch {
	case f.Type == Auto:
		return fmt.Errorf("a field can't become the id primary key")
	case (old.Type == ManyToMany) != (f.Type == ManyToMany):
		return fmt.Errorf("AlterField can't turn %s into or out of a ManyToMany; use RemoveField and AddField", f.Name)
	case f.Type == ManyToMany && f.To != old.To:
		return fmt.Errorf("AlterField can't change what ManyToMany %s points to; use RemoveField and AddField", f.Name)
	}
	if f.hasColumn() {
		if other := m.columnUser(f.Column, f.Name); other != "" {
			return fmt.Errorf("field %s uses column %q, already used by %s", f.Name, f.Column, other)
		}
	} else if err := checkJoinTable(s, m, f); err != nil {
		return err
	}
	if o.OneOffDefault != nil {
		if !old.Null || f.Null {
			return fmt.Errorf("OneOffDefault is only for a nullable field becoming non-null")
		}
		if _, err := normalizeValue(f.Type, o.OneOffDefault); err != nil {
			return fmt.Errorf("OneOffDefault %w", err)
		}
	}
	*old = f
	return nil
}

func (o RenameField) apply(app string, s *State) error {
	m, err := s.model(app, o.Model)
	if err != nil {
		return err
	}
	f, err := m.field(o.OldName)
	if err != nil {
		return err
	}
	if o.NewName == "" || o.NewName == o.OldName {
		return fmt.Errorf("RenameField needs a NewName different from the old one")
	}
	if m.Field(o.NewName) != nil {
		return fmt.Errorf("%s already has a field %s", m.Label(), o.NewName)
	}
	renamed := *f
	renamed.Name = o.NewName
	if f.hasColumn() && f.Column == defaultColumn(*f) {
		renamed.Column = defaultColumn(renamed)
		if other := m.columnUser(renamed.Column, f.Name); other != "" {
			return fmt.Errorf("field %s would use column %q, already used by %s", o.NewName, renamed.Column, other)
		}
	}
	if f.Type == ManyToMany && f.JoinTable == schema.JoinTableName(m.Table, f.Name) {
		renamed.JoinTable = schema.JoinTableName(m.Table, o.NewName)
		if err := checkJoinTable(s, m, renamed); err != nil {
			return err
		}
	}
	*f = renamed
	for i, idx := range m.Indexes {
		for j, name := range idx.Fields {
			switch name {
			case o.OldName:
				m.Indexes[i].Fields[j] = o.NewName
			case "-" + o.OldName:
				m.Indexes[i].Fields[j] = "-" + o.NewName
			}
		}
	}
	for _, g := range m.UniqueTogether {
		for j, name := range g {
			if name == o.OldName {
				g[j] = o.NewName
			}
		}
	}
	return nil
}

func (o AddIndex) apply(app string, s *State) error {
	m, err := s.model(app, o.Model)
	if err != nil {
		return err
	}
	if err := checkFieldRefs(m, []Index{o.Index}, nil); err != nil {
		return err
	}
	if err := checkIndexName(s, m, o.Index.Name); err != nil {
		return err
	}
	m.Indexes = append(m.Indexes, Index{Name: o.Index.Name, Fields: slices.Clone(o.Index.Fields)})
	return nil
}

func (o RemoveIndex) apply(app string, s *State) error {
	m, err := s.model(app, o.Model)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(m.Indexes, func(idx Index) bool { return idx.Name == o.Name })
	if i < 0 {
		return fmt.Errorf("%s has no index %s", m.Label(), o.Name)
	}
	m.Indexes = slices.Delete(m.Indexes, i, i+1)
	return nil
}

func (o AlterUniqueTogether) apply(app string, s *State) error {
	m, err := s.model(app, o.Model)
	if err != nil {
		return err
	}
	if err := checkFieldRefs(m, nil, o.UniqueTogether); err != nil {
		return err
	}
	m.UniqueTogether = cloneGroups(o.UniqueTogether)
	return nil
}

func (o RunSQL) apply(string, *State) error {
	if strings.TrimSpace(o.SQL) == "" {
		return fmt.Errorf("RunSQL needs SQL")
	}
	return nil
}

func (o RunGo) apply(string, *State) error {
	if o.Code == nil {
		return fmt.Errorf("RunGo needs Code")
	}
	return nil
}
