package schema

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// Model is embedded in every model struct and gives it Django's automatic
// primary key: an id bigserial column. painless.Model is an alias of it.
type Model struct {
	ID int64
}

// Meta holds a model's options, returned by an optional Meta() method:
//
//	func (Product) Meta() painless.Meta { return painless.Meta{Ordering: []string{"-created_at"}} }
//
// Field names are model field names (category, not category_id). A leading
// "-" in Ordering and Index.Fields means descending.
type Meta struct {
	Table          string     // overrides the default <app>_<model> table name
	Ordering       []string   // default order of query results
	Indexes        []Index    // extra indexes, over one or more fields
	UniqueTogether [][]string // sets of fields whose values must be unique together
}

// Index is an index over one or more fields, such as
// {Fields: []string{"category", "-created_at"}}. Without a Name, it gets
// Django's generated name, such as catalog_pro_categor_3f2a1b_idx.
type Index struct {
	Fields []string
	Name   string
}

type metaProvider interface{ Meta() Meta }

var (
	modelType = reflect.TypeFor[Model]()
	metaType  = reflect.TypeFor[metaProvider]()
)

// ModelInfo is everything go-painless knows about a registered model.
type ModelInfo struct {
	App            string       // app label, such as catalog
	Name           string       // Go type name, such as Product
	Type           reflect.Type // the model struct type
	Table          string
	Fields         []*Field // id first, then fields in declaration order
	Ordering       []string
	Indexes        []Index // every index has its Name filled in
	UniqueTogether [][]string
	meta           Meta
}

// Label is the model's name with its app, such as catalog.Product.
func (m *ModelInfo) Label() string { return m.App + "." + m.Name }

// ModelName is Django's model_name: the lowercased type name, such as
// orderitem.
func (m *ModelInfo) ModelName() string { return strings.ToLower(m.Name) }

// Field returns the field with the given name, or nil.
func (m *ModelInfo) Field(name string) *Field {
	for _, f := range m.Fields {
		if f.Name == name {
			return f
		}
	}
	return nil
}

// FieldNames returns every field name, sorted, as listed in "Choices are"
// errors.
func (m *ModelInfo) FieldNames() []string {
	names := make([]string, len(m.Fields))
	for i, f := range m.Fields {
		names[i] = f.Name
	}
	slices.Sort(names)
	return names
}

// Field describes one model field and its column.
type Field struct {
	Name        string // Django field name: snake_case of the Go name
	GoName      string
	Index       []int // reflect field index within the model struct
	Type        FieldType
	Column      string // "" for a many-to-many field
	MaxLength   int
	PrimaryKey  bool
	Null        bool
	Unique      bool
	DBIndex     bool
	Default     any // string, int64, float64 or bool; nil when there is none
	AutoNow     bool
	AutoNowAdd  bool
	Blank       bool
	VerboseName string
	OnDelete    OnDelete

	// Relations only.
	Target  reflect.Type // the Go type the relation points to
	Related *ModelInfo   // the registered model it points to

	// Many-to-many only: the join table and its two columns.
	JoinTable      string
	JoinFromColumn string // points to this model, such as product_id
	JoinToColumn   string // points to the related model, such as tag_id
	dbTable        string
}

// ColumnType returns the field's Postgres column type, such as varchar(200).
func (f *Field) ColumnType() string { return ColumnType(f.Type, f.MaxLength) }

// IsRelation reports whether the field is a ForeignKey or ManyToMany.
func (f *Field) IsRelation() bool { return f.Type == TypeForeignKey || f.Type == TypeManyToMany }

// HasColumn reports whether the field is stored in a column of the model's
// table; a many-to-many field lives in its join table instead.
func (f *Field) HasColumn() bool { return f.Type != TypeManyToMany }

// parseModel reads a model struct (or a pointer to one) registered in app.
// It returns nil when v is not a usable model, and a problem for every
// mistake it finds.
func parseModel(app string, v any) (*ModelInfo, []Problem) {
	t := reflect.TypeOf(v)
	if t == nil {
		return nil, []Problem{{app, "nil is not a model; pass a struct value such as Product{}"}}
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	m := &ModelInfo{App: app, Name: t.Name(), Type: t}
	if t.Kind() != reflect.Struct || t.Name() == "" {
		return nil, []Problem{{app + "." + t.String(), "a model must be a named struct type"}}
	}
	var problems []Problem
	var fields []*Field
	hasModel := false
	for i := range t.NumField() {
		sf := t.Field(i)
		if sf.Anonymous && sf.Type == modelType {
			hasModel = true
			continue
		}
		tag, tagged := sf.Tag.Lookup(TagName)
		if tag == "-" {
			continue
		}
		obj := m.Label() + "." + SnakeCase(sf.Name)
		switch {
		case sf.Anonymous:
			problems = append(problems, Problem{obj, "embedded structs other than painless.Model are not supported"})
		case !sf.IsExported():
			if tagged {
				problems = append(problems, Problem{obj, "unexported fields can't be model fields; export it or tag it painless:\"-\""})
			}
		default:
			f, ps := parseField(obj, sf, tag)
			problems = append(problems, ps...)
			if f != nil {
				fields = append(fields, f)
			}
		}
	}
	if !hasModel {
		problems = append(problems, Problem{m.Label(), "models must embed painless.Model"})
	}
	id := &Field{
		Name: "id", GoName: "ID", Index: idIndex(t), Type: TypeAuto, Column: "id",
		PrimaryKey: true, VerboseName: "ID",
	}
	m.Fields = append([]*Field{id}, fields...)

	if t.Implements(metaType) || reflect.PointerTo(t).Implements(metaType) {
		m.meta = reflect.New(t).Interface().(metaProvider).Meta()
	}
	m.Table = TableName(app, m.Name)
	if m.meta.Table != "" {
		m.Table = m.meta.Table
		if len(m.Table) > MaxIdentifierLength {
			problems = append(problems, Problem{m.Label() + ".Meta", fmt.Sprintf(
				"Table %q is longer than Postgres's %d-character limit", m.Table, MaxIdentifierLength)})
		}
	}
	return m, problems
}

// idIndex finds the reflect index of the embedded Model's ID field.
func idIndex(t reflect.Type) []int {
	for i := range t.NumField() {
		if sf := t.Field(i); sf.Anonymous && sf.Type == modelType {
			return []int{i, 0}
		}
	}
	return nil
}

// parseField reads one struct field. obj names it in problems, such as
// catalog.Product.title.
func parseField(obj string, sf reflect.StructField, tag string) (*Field, []Problem) {
	ft, nullable, target := goType(sf.Type)
	if ft == typeUnsupported {
		return nil, []Problem{{obj, fmt.Sprintf("unsupported type %s", sf.Type)}}
	}
	f := &Field{
		Name: SnakeCase(sf.Name), GoName: sf.Name, Index: sf.Index,
		Type: ft, Null: nullable, Target: target,
	}
	var problems []Problem
	add := func(msg string) { problems = append(problems, Problem{obj, msg}) }

	opts, err := ParseTag(tag)
	if err != nil {
		add(err.Error())
	}
	var rawDefault string
	hasDefault := false
	seen := map[string]bool{}  // options written in the tag
	given := map[string]bool{} // options that were valid and applied
	for _, o := range opts {
		if seen[o.Key] {
			add(fmt.Sprintf("option %s is given twice", o.Key))
			continue
		}
		seen[o.Key] = true
		if msg := checkOptionShape(o); msg != "" {
			add(msg)
			continue
		}
		if msg := applyOption(f, o); msg != "" {
			add(msg)
			continue
		}
		given[o.Key] = true
		if o.Key == "default" {
			rawDefault, hasDefault = o.Value, true
		}
	}
	if err == nil {
		// An unreadable tag was reported already; its missing options are not news.
		for _, msg := range combinationProblems(f, seen, given) {
			add(msg)
		}
	}
	if hasDefault {
		def, err := parseDefault(f.Type, rawDefault)
		if err != nil {
			add(err.Error())
		} else {
			f.Default = def
		}
	}

	switch f.Type {
	case TypeForeignKey:
		f.DBIndex = !f.Unique // Django indexes foreign keys unless they are already unique
		if f.Column == "" {
			f.Column = f.Name + "_id"
		}
	case TypeManyToMany:
		f.Column = ""
	default:
		if f.Column == "" {
			f.Column = f.Name
		}
	}
	if f.VerboseName == "" {
		f.VerboseName = strings.ReplaceAll(f.Name, "_", " ")
	}
	return f, problems
}

// applyOption records one well-formed option on f, or says why it does not
// fit the field.
func applyOption(f *Field, o Option) string {
	isString := f.Type == TypeVarchar || f.Type == TypeText
	switch o.Key {
	case "max_length":
		if !isString {
			return "max_length is only for string fields"
		}
		n, err := strconv.Atoi(o.Value)
		if err != nil || n <= 0 {
			return fmt.Sprintf("max_length=%s must be a positive whole number", o.Value)
		}
		f.MaxLength = n
	case "text":
		if !isString {
			return "text is only for string fields"
		}
		f.Type = TypeText
	case "auto_now", "auto_now_add":
		if f.Type != TypeTimestamp && f.Type != TypeDate {
			return o.Key + " is only for time.Time and painless.Date fields"
		}
		f.AutoNow = f.AutoNow || o.Key == "auto_now"
		f.AutoNowAdd = f.AutoNowAdd || o.Key == "auto_now_add"
	case "null":
		if f.Type != TypeForeignKey {
			return "null is only for ForeignKey; use a pointer type such as *string for a nullable field"
		}
		f.Null = true
	case "on_delete":
		if f.Type != TypeForeignKey {
			return "on_delete is only for ForeignKey"
		}
		if !onDeleteChoices[OnDelete(o.Value)] {
			return fmt.Sprintf("on_delete=%s must be one of cascade, protect, set_null, restrict, do_nothing", o.Value)
		}
		f.OnDelete = OnDelete(o.Value)
	case "db_table":
		if f.Type != TypeManyToMany {
			return "db_table is only for ManyToMany"
		}
		f.dbTable = o.Value
	case "blank":
		f.Blank = true
	case "verbose_name":
		f.VerboseName = o.Value
	default:
		return applyColumnOption(f, o)
	}
	return ""
}

// applyColumnOption handles the options that need a column, which a
// many-to-many field does not have.
func applyColumnOption(f *Field, o Option) string {
	if f.Type == TypeManyToMany {
		return o.Key + " is not valid on ManyToMany, which has no column"
	}
	switch o.Key {
	case "unique":
		f.Unique = true
	case "db_index":
		f.DBIndex = true
	case "db_column":
		if len(o.Value) > MaxIdentifierLength {
			return fmt.Sprintf("db_column %q is longer than Postgres's %d-character limit", o.Value, MaxIdentifierLength)
		}
		f.Column = o.Value
	case "default":
		if f.Type == TypeForeignKey {
			return "default is not supported on ForeignKey"
		}
	}
	return ""
}

// combinationProblems reports options a field type requires (judged by
// what the tag says, so a mistyped value is not also reported as missing)
// and applied options that conflict.
func combinationProblems(f *Field, seen, given map[string]bool) []string {
	var msgs []string
	if f.Type == TypeVarchar && !seen["max_length"] && !seen["text"] {
		msgs = append(msgs, "string fields need max_length or text")
	}
	if given["max_length"] && given["text"] {
		msgs = append(msgs, "max_length and text can't be used together")
	}
	if given["auto_now"] && given["auto_now_add"] {
		msgs = append(msgs, "auto_now and auto_now_add can't be used together")
	}
	if given["default"] && (given["auto_now"] || given["auto_now_add"]) {
		msgs = append(msgs, "default can't be used with auto_now or auto_now_add")
	}
	if f.Type == TypeForeignKey && !seen["on_delete"] {
		msgs = append(msgs, "ForeignKey needs on_delete")
	}
	if f.OnDelete == SetNull && !f.Null {
		msgs = append(msgs, "on_delete=set_null needs null")
	}
	return msgs
}
