package migrate

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/Samarthegde/go-painless/schema"
)

// Field is one model field as a migration describes it: only what the
// database sees. Options that live only in Go, such as blank, verbose_name and
// auto_now, are not part of migrations.
type Field struct {
	Name      string
	Type      FieldType
	Column    string // defaults to Name, or Name + "_id" for a ForeignKey
	MaxLength int    // Varchar only
	Null      bool
	Unique    bool
	Index     bool // db_index; a ForeignKey is indexed unless it is unique
	Default   any  // string, int64, float64 or bool, written into the column's DEFAULT
	To        string
	OnDelete  OnDelete // ForeignKey only
	JoinTable string   // ManyToMany only; defaults to <table>_<name>
}

// Index is an index named in a model's Meta. A leading "-" on a field name
// makes that column descending.
type Index struct {
	Name   string
	Fields []string
}

// ModelState is a model as it stands after some migrations.
type ModelState struct {
	App            string
	Name           string
	Table          string
	Fields         []Field
	Indexes        []Index
	UniqueTogether [][]string
}

// Label is the model's app and name, such as catalog.Product.
func (m *ModelState) Label() string { return m.App + "." + m.Name }

// Field returns the field with the given name, or nil.
func (m *ModelState) Field(name string) *Field {
	for i := range m.Fields {
		if m.Fields[i].Name == name {
			return &m.Fields[i]
		}
	}
	return nil
}

func (m *ModelState) clone() *ModelState {
	c := *m
	c.Fields = slices.Clone(m.Fields)
	c.Indexes = make([]Index, len(m.Indexes))
	for i, idx := range m.Indexes {
		c.Indexes[i] = Index{Name: idx.Name, Fields: slices.Clone(idx.Fields)}
	}
	c.UniqueTogether = cloneGroups(m.UniqueTogether)
	return &c
}

func cloneGroups(groups [][]string) [][]string {
	if groups == nil {
		return nil
	}
	c := make([][]string, len(groups))
	for i, g := range groups {
		c[i] = slices.Clone(g)
	}
	return c
}

// State is every model as it stands after some migrations. It is rebuilt by
// replaying migrations, so there is no snapshot file.
type State struct {
	models map[string]*ModelState // by label
}

// NewState returns a state with no models, as before the first migration.
func NewState() *State { return &State{models: map[string]*ModelState{}} }

// Model returns the model with the given app and name, or nil.
func (s *State) Model(app, name string) *ModelState { return s.models[app+"."+name] }

// Models returns every model, sorted by label.
func (s *State) Models() []*ModelState {
	labels := make([]string, 0, len(s.models))
	for l := range s.models {
		labels = append(labels, l)
	}
	slices.Sort(labels)
	models := make([]*ModelState, len(labels))
	for i, l := range labels {
		models[i] = s.models[l]
	}
	return models
}

// Clone returns a deep copy, so changing one leaves the other as it was.
func (s *State) Clone() *State {
	c := NewState()
	for l, m := range s.models {
		c.models[l] = m.clone()
	}
	return c
}

// target returns the model a relation points to, or nil.
func (s *State) target(to string) *ModelState { return s.models[to] }

// references lists the relation fields of other models that point to the
// model with this label, such as catalog.Product.category.
func (s *State) references(label string) []string {
	var refs []string
	for _, m := range s.Models() {
		if m.Label() == label {
			continue
		}
		for _, f := range m.Fields {
			if f.To == label {
				refs = append(refs, m.Label()+"."+f.Name)
			}
		}
	}
	return refs
}

// tableOwner names the model or many-to-many field that uses a table, or "".
func (s *State) tableOwner(table string) string {
	for _, m := range s.Models() {
		if m.Table == table {
			return m.Label()
		}
		for _, f := range m.Fields {
			if f.Type == ManyToMany && f.JoinTable == table {
				return m.Label() + "." + f.Name
			}
		}
	}
	return ""
}

// indexOwner names the model with an index of this name, or "". Postgres
// index names are unique per schema, not per table.
func (s *State) indexOwner(name string) string {
	for _, m := range s.Models() {
		for _, idx := range m.Indexes {
			if idx.Name == name {
				return m.Label()
			}
		}
	}
	return ""
}

// FromRegistry returns the state the registered models describe: what
// makemigrations compares the replayed migrations against.
func FromRegistry(r *schema.Registry) *State {
	s := NewState()
	for _, m := range r.Models() {
		ms := FromModel(m)
		s.models[ms.Label()] = ms
	}
	return s
}

// FromModel returns the state of one registered model, with every name
// resolved.
func FromModel(m *schema.ModelInfo) *ModelState {
	ms := &ModelState{App: m.App, Name: m.Name, Table: m.Table}
	for _, f := range m.Fields {
		mf := Field{
			Name: f.Name, Type: f.Type, Column: f.Column, MaxLength: f.MaxLength,
			Null: f.Null, Unique: f.Unique, Index: f.DBIndex && !f.Unique, Default: f.Default,
			OnDelete: f.OnDelete, JoinTable: f.JoinTable,
		}
		if f.Related != nil {
			mf.To = f.Related.Label()
		}
		if d, ok := f.Default.(schema.Date); ok {
			// A migration file writes a date default as its YYYY-MM-DD string.
			mf.Default = d.String()
		}
		ms.Fields = append(ms.Fields, mf)
	}
	for _, idx := range m.Indexes {
		ms.Indexes = append(ms.Indexes, Index{Name: idx.Name, Fields: slices.Clone(idx.Fields)})
	}
	ms.UniqueTogether = cloneGroups(m.UniqueTogether)
	return ms
}

// defaultColumn is the column a field gets when Column is empty.
func defaultColumn(f Field) string {
	switch f.Type {
	case ManyToMany:
		return ""
	case ForeignKey:
		return f.Name + "_id"
	default:
		return f.Name
	}
}

// hasColumn reports whether the field is stored in its model's table.
func (f Field) hasColumn() bool { return f.Type != ManyToMany }

// indexed reports whether the field has its own non-unique index. A unique
// field is already indexed by its constraint.
func (f Field) indexed() bool { return f.Index && !f.Unique }

// joinColumns returns the two columns of a many-to-many join table: the one
// pointing to model m and the one pointing to the target, named as Django
// names them.
func joinColumns(m *ModelState, f Field) (from, to string) {
	_, targetName, _ := strings.Cut(f.To, ".")
	from, to = strings.ToLower(m.Name)+"_id", strings.ToLower(targetName)+"_id"
	if from == to {
		from, to = "from_"+from, "to_"+to
	}
	return from, to
}

// resolveField checks a field given in an operation on model m (whose Table
// is set) and fills in its default column and join table.
func resolveField(s *State, m *ModelState, f Field) (Field, error) {
	if f.Name == "" {
		return f, fmt.Errorf("a field needs a Name")
	}
	if f.Column == "" {
		f.Column = defaultColumn(f)
	}
	if f.Type == ManyToMany && f.JoinTable == "" {
		f.JoinTable = schema.JoinTableName(m.Table, f.Name)
	}
	if err := checkField(f); err != nil {
		return f, fmt.Errorf("field %s: %w", f.Name, err)
	}
	def, err := normalizeValue(f.Type, f.Default)
	if err != nil {
		return f, fmt.Errorf("field %s: default %w", f.Name, err)
	}
	f.Default = def
	if f.To != "" && f.To != m.Label() && s.target(f.To) == nil {
		return f, fmt.Errorf("field %s points to %s, which does not exist at this point in the migrations", f.Name, f.To)
	}
	return f, nil
}

var knownTypes = map[FieldType]bool{
	Auto: true, Varchar: true, Text: true, BigInt: true, Integer: true, SmallInt: true, Double: true,
	Real: true, Boolean: true, Timestamp: true, Date: true, ForeignKey: true, ManyToMany: true,
}

var onDeleteChoices = map[OnDelete]bool{
	Cascade: true, Protect: true, SetNull: true, Restrict: true, DoNothing: true,
}

// checkField reports a field definition that no model could produce.
func checkField(f Field) error {
	if !knownTypes[f.Type] {
		return fmt.Errorf("unknown type %q", f.Type)
	}
	if f.Type == Varchar && f.MaxLength <= 0 {
		return fmt.Errorf("a Varchar needs a positive MaxLength")
	}
	if len(f.Column) > schema.MaxIdentifierLength || len(f.JoinTable) > schema.MaxIdentifierLength {
		return fmt.Errorf("names must fit Postgres's %d-character limit", schema.MaxIdentifierLength)
	}
	isRelation := f.Type == ForeignKey || f.Type == ManyToMany
	if isRelation != (f.To != "") {
		return fmt.Errorf("To is required on ForeignKey and ManyToMany, and only there")
	}
	if app, name, ok := strings.Cut(f.To, "."); f.To != "" && (!ok || app == "" || name == "") {
		return fmt.Errorf("To must be app.Model, such as catalog.Category, not %q", f.To)
	}
	switch f.Type {
	case Auto:
		if f.Null || f.Unique || f.Index || f.Default != nil {
			return fmt.Errorf("the Auto primary key takes no options")
		}
	case ForeignKey:
		if !onDeleteChoices[f.OnDelete] {
			return fmt.Errorf("OnDelete must be one of cascade, protect, set_null, restrict, do_nothing")
		}
		if f.OnDelete == SetNull && !f.Null {
			return fmt.Errorf("OnDelete set_null needs Null")
		}
		if f.Default != nil {
			return fmt.Errorf("a ForeignKey can't have a Default")
		}
	case ManyToMany:
		if f.Null || f.Unique || f.Index || f.Default != nil || f.OnDelete != "" {
			return fmt.Errorf("a ManyToMany takes only To and JoinTable")
		}
	case Timestamp:
		if f.Default != nil {
			return fmt.Errorf("a Timestamp can't have a Default")
		}
	case Date:
		if f.Default == TimestampNow {
			return fmt.Errorf("a Date's Default must be a date such as 2026-01-02; %q is only a OneOffDefault", TimestampNow)
		}
	}
	if f.OnDelete != "" && f.Type != ForeignKey {
		return fmt.Errorf("OnDelete is only for ForeignKey")
	}
	return nil
}

// TimestampNow as the OneOffDefault of a Timestamp field fills existing rows
// with the time the migration runs, and of a Date field with its date.
const TimestampNow = "now"

// normalizeValue converts a value for a column of type t, as written in a
// migration file, to the type painless uses for it: string, int64, float64
// or bool. A Timestamp one-off default stays a string: TimestampNow or an RFC
// 3339 time. A Date value becomes its YYYY-MM-DD string, and a Date one-off
// default may also be TimestampNow. nil stays nil.
func normalizeValue(t FieldType, v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	switch t {
	case Varchar, Text:
		if s, ok := v.(string); ok {
			return s, nil
		}
	case BigInt, Integer, SmallInt, ForeignKey:
		var n int64
		switch x := v.(type) {
		case int:
			n = int64(x)
		case int64:
			n = x
		case int32:
			n = int64(x)
		case int16:
			n = int64(x)
		default:
			return nil, fmt.Errorf("%v (%T) is not a whole number", v, v)
		}
		limit := map[FieldType]int64{Integer: math.MaxInt32, SmallInt: math.MaxInt16}[t]
		if limit != 0 && (n > limit || n < -limit-1) {
			return nil, fmt.Errorf("%d does not fit a %s column", n, t)
		}
		return n, nil
	case Double, Real:
		switch x := v.(type) {
		case float64:
			return x, nil
		case float32:
			return float64(x), nil
		case int:
			return float64(x), nil
		case int64:
			return float64(x), nil
		}
	case Boolean:
		if b, ok := v.(bool); ok {
			return b, nil
		}
	case Timestamp:
		// Only a OneOffDefault reaches here, since checkField refuses a
		// Timestamp Default. Postgres reads 'now' once, when the statement
		// runs, so every existing row gets the time of the migration.
		if s, ok := v.(string); ok {
			if s == TimestampNow {
				return s, nil
			}
			if _, err := time.Parse(time.RFC3339, s); err == nil {
				return s, nil
			}
		}
		return nil, fmt.Errorf("%v (%T) is not %q or an RFC 3339 time such as 2026-01-02T15:04:05Z", v, v, TimestampNow)
	case Date:
		switch x := v.(type) {
		case schema.Date:
			if x.IsValid() {
				return x.String(), nil
			}
		case string:
			if _, err := schema.ParseDate(x); err == nil || x == TimestampNow {
				return x, nil
			}
		}
		return nil, fmt.Errorf("%v (%T) is not a date such as 2026-01-02", v, v)
	default:
		return nil, fmt.Errorf("is not supported on %s fields", t)
	}
	return nil, fmt.Errorf("%v (%T) does not suit a %s column", v, v, t)
}

// checkFieldRefs reports an index or unique_together entry naming a field
// the model does not have, or one without a column.
func checkFieldRefs(m *ModelState, indexes []Index, groups [][]string) error {
	check := func(where, name string) error {
		f := m.Field(name)
		if f == nil || !f.hasColumn() {
			return fmt.Errorf("%s refers to %q, which is not a field with a column on %s", where, name, m.Label())
		}
		return nil
	}
	for _, idx := range indexes {
		if idx.Name == "" || len(idx.Fields) == 0 {
			return fmt.Errorf("an index needs a Name and at least one field")
		}
		if len(idx.Name) > schema.MaxIdentifierLength {
			return fmt.Errorf("index name %q is longer than Postgres's %d-character limit", idx.Name, schema.MaxIdentifierLength)
		}
		for _, name := range idx.Fields {
			if err := check("index "+idx.Name, strings.TrimPrefix(name, "-")); err != nil {
				return err
			}
		}
	}
	for _, g := range groups {
		if len(g) == 0 {
			return fmt.Errorf("a unique_together set needs at least one field")
		}
		for _, name := range g {
			if err := check("unique_together", name); err != nil {
				return err
			}
		}
	}
	return nil
}
