package migrate

import (
	"bufio"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// migratePackage is the import path generated migration files use.
const migratePackage = "github.com/Samarthegde/go-painless/migrate"

// PackageName is the name of every app's migrations package.
const PackageName = "migrations"

// fileHeader starts every migration file. It is deliberately not Go's
// "Code generated ... DO NOT EDIT." line: like Django's, migration files are
// meant to be reviewed and may be edited.
const fileHeader = "// Written by go-painless makemigrations. Review it before running migrate; you may edit it.\n\n"

// Render returns the Go source of a migration file that registers m, gofmt
// formatted. m must have its app set, as the autodetector's migrations do.
// RunGo operations can't be rendered, since their code is not data.
func Render(m *Migration) ([]byte, error) {
	if m.app == "" {
		return nil, fmt.Errorf("migration %s has no app", m.Name)
	}
	r := &renderer{}
	r.printf("func init() {\nmigrate.Register(%s, migrate.Migration{\n", strconv.Quote(m.app))
	r.printf("Name: %s,\n", strconv.Quote(m.Name))
	if len(m.Dependencies) > 0 {
		r.printf("Dependencies: []migrate.Dep{\n")
		for _, d := range m.Dependencies {
			r.printf("{App: %s, Name: %s},\n", strconv.Quote(d.App), strconv.Quote(d.Name))
		}
		r.printf("},\n")
	}
	r.printf("Operations: []migrate.Operation{\n")
	for _, op := range m.Operations {
		if err := r.operation(op); err != nil {
			return nil, fmt.Errorf("migration %s: %w", m.Key(), err)
		}
	}
	r.printf("},\n})\n}\n")
	imports := strconv.Quote(migratePackage)
	if r.usesMath {
		imports = "(\n" + strconv.Quote("math") + "\n\n" + imports + "\n)"
	}
	src := fileHeader + "package " + PackageName + "\n\nimport " + imports + "\n\n" + r.b.String()
	out, err := format.Source([]byte(src))
	if err != nil {
		return nil, fmt.Errorf("migration %s: formatting the generated code: %w", m.Key(), err)
	}
	return out, nil
}

type renderer struct {
	b        strings.Builder
	usesMath bool
}

func (r *renderer) printf(format string, args ...any) { fmt.Fprintf(&r.b, format, args...) }

// fieldList writes "Key: value" pairs as a composite literal body, leaving
// out empty values.
type fieldList []string

func (l *fieldList) add(key, value string) { *l = append(*l, key+": "+value) }

func (l *fieldList) str(key, value string) {
	if value != "" {
		l.add(key, strconv.Quote(value))
	}
}

func (l fieldList) String() string { return strings.Join(l, ", ") }

func (r *renderer) operation(op Operation) error {
	switch o := op.(type) {
	case CreateModel:
		r.printf("migrate.CreateModel{\nName: %s,\n", strconv.Quote(o.Name))
		if o.Table != "" {
			r.printf("Table: %s,\n", strconv.Quote(o.Table))
		}
		r.printf("Fields: []migrate.Field{\n")
		for _, f := range o.Fields {
			body, err := r.field(f)
			if err != nil {
				return err
			}
			r.printf("{%s},\n", body)
		}
		r.printf("},\n")
		if len(o.Indexes) > 0 {
			r.printf("Indexes: []migrate.Index{\n")
			for _, idx := range o.Indexes {
				r.printf("{%s},\n", index(idx))
			}
			r.printf("},\n")
		}
		if len(o.UniqueTogether) > 0 {
			r.printf("UniqueTogether: %s,\n", groups(o.UniqueTogether))
		}
		r.printf("},\n")
	case DeleteModel:
		r.simple("DeleteModel", "Name", o.Name)
	case RenameModel:
		r.simple("RenameModel", "OldName", o.OldName, "NewName", o.NewName)
	case AlterModelTable:
		r.simple("AlterModelTable", "Name", o.Name, "Table", o.Table)
	case AddField:
		return r.fieldOperation("AddField", o.Model, o.Field, o.OneOffDefault)
	case AlterField:
		return r.fieldOperation("AlterField", o.Model, o.Field, o.OneOffDefault)
	case RemoveField:
		r.simple("RemoveField", "Model", o.Model, "Name", o.Name)
	case RenameField:
		r.simple("RenameField", "Model", o.Model, "OldName", o.OldName, "NewName", o.NewName)
	case AddIndex:
		r.printf("migrate.AddIndex{Model: %s, Index: migrate.Index{%s}},\n", strconv.Quote(o.Model), index(o.Index))
	case RemoveIndex:
		r.simple("RemoveIndex", "Model", o.Model, "Name", o.Name)
	case AlterUniqueTogether:
		var l fieldList
		l.str("Model", o.Model)
		if len(o.UniqueTogether) > 0 {
			l.add("UniqueTogether", groups(o.UniqueTogether))
		}
		r.printf("migrate.AlterUniqueTogether{%s},\n", l)
	case RunSQL:
		r.simple("RunSQL", "SQL", o.SQL, "ReverseSQL", o.ReverseSQL)
	default:
		return fmt.Errorf("%s can't be written to a migration file", op.Describe())
	}
	return nil
}

// simple writes an operation whose fields are all strings, given as key and
// value pairs.
func (r *renderer) simple(name string, pairs ...string) {
	var l fieldList
	for i := 0; i < len(pairs); i += 2 {
		l.str(pairs[i], pairs[i+1])
	}
	r.printf("migrate.%s{%s},\n", name, l)
}

func (r *renderer) fieldOperation(name, model string, f Field, oneOff any) error {
	body, err := r.field(f)
	if err != nil {
		return err
	}
	var l fieldList
	l.str("Model", model)
	l.add("Field", "migrate.Field{"+body+"}")
	if oneOff != nil {
		v, err := r.value(oneOff)
		if err != nil {
			return fmt.Errorf("field %s: OneOffDefault: %w", f.Name, err)
		}
		l.add("OneOffDefault", v)
	}
	r.printf("migrate.%s{%s},\n", name, l)
	return nil
}

var typeNames = map[FieldType]string{
	Auto: "Auto", Varchar: "Varchar", Text: "Text", BigInt: "BigInt", Integer: "Integer",
	SmallInt: "SmallInt", Double: "Double", Real: "Real", Boolean: "Boolean",
	Timestamp: "Timestamp", Date: "Date", ForeignKey: "ForeignKey", ManyToMany: "ManyToMany",
}

var onDeleteNames = map[OnDelete]string{
	Cascade: "Cascade", Protect: "Protect", SetNull: "SetNull", Restrict: "Restrict", DoNothing: "DoNothing",
}

// field returns the body of a Field literal, leaving out empty values.
func (r *renderer) field(f Field) (string, error) {
	typeName, ok := typeNames[f.Type]
	if !ok {
		return "", fmt.Errorf("field %s has unknown type %q", f.Name, f.Type)
	}
	var l fieldList
	l.str("Name", f.Name)
	l.add("Type", "migrate."+typeName)
	l.str("Column", f.Column)
	if f.MaxLength != 0 {
		l.add("MaxLength", strconv.Itoa(f.MaxLength))
	}
	for _, flag := range []struct {
		key string
		on  bool
	}{{"Null", f.Null}, {"Unique", f.Unique}, {"Index", f.Index}} {
		if flag.on {
			l.add(flag.key, "true")
		}
	}
	if f.Default != nil {
		v, err := r.value(f.Default)
		if err != nil {
			return "", fmt.Errorf("field %s: Default: %w", f.Name, err)
		}
		if x, ok := f.Default.(float64); ok && f.Type == Real && !math.IsNaN(x) && !math.IsInf(x, 0) {
			// A real column's default was rounded to float32, so its shortest
			// float32 spelling reads back as exactly the same value.
			v = "float32(" + strconv.FormatFloat(x, 'g', -1, 32) + ")"
		}
		l.add("Default", v)
	}
	l.str("To", f.To)
	if f.OnDelete != "" {
		name, ok := onDeleteNames[f.OnDelete]
		if !ok {
			return "", fmt.Errorf("field %s has unknown OnDelete %q", f.Name, f.OnDelete)
		}
		l.add("OnDelete", "migrate."+name)
	}
	l.str("JoinTable", f.JoinTable)
	return l.String(), nil
}

// value writes a normalized value as a Go expression that normalizes back to
// the same value. Floats keep every digit, so a default read back from the
// file compares equal to the model's.
func (r *renderer) value(v any) (string, error) {
	switch x := v.(type) {
	case string:
		return strconv.Quote(x), nil
	case int64:
		return strconv.FormatInt(x, 10), nil
	case bool:
		return strconv.FormatBool(x), nil
	case float64:
		switch {
		case math.IsNaN(x):
			r.usesMath = true
			return "math.NaN()", nil
		case math.IsInf(x, 1):
			r.usesMath = true
			return "math.Inf(1)", nil
		case math.IsInf(x, -1):
			r.usesMath = true
			return "math.Inf(-1)", nil
		}
		return strconv.FormatFloat(x, 'g', -1, 64), nil
	default:
		return "", fmt.Errorf("%v (%T) can't be written to a migration file", v, v)
	}
}

func index(idx Index) string {
	return "Name: " + strconv.Quote(idx.Name) + ", Fields: " + stringSlice(idx.Fields)
}

func stringSlice(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = strconv.Quote(n)
	}
	return "[]string{" + strings.Join(quoted, ", ") + "}"
}

func groups(gs [][]string) string {
	parts := make([]string, len(gs))
	for i, g := range gs {
		parts[i] = strings.TrimPrefix(stringSlice(g), "[]string")
	}
	return "[][]string{" + strings.Join(parts, ", ") + "}"
}

// FindModule walks up from dir to the nearest go.mod and returns the
// directory holding it and the module path it declares.
func FindModule(dir string) (root, modulePath string, err error) {
	dir, err = filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	for {
		path, err := readModulePath(filepath.Join(dir, "go.mod"))
		if err == nil {
			return dir, path, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", "", errors.New("no go.mod found in this directory or any parent; run makemigrations from inside your Go module")
		}
		dir = parent
	}
}

func readModulePath(goMod string) (string, error) {
	f, err := os.Open(goMod)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if rest, ok := strings.CutPrefix(line, "module"); ok && rest != "" && (rest[0] == ' ' || rest[0] == '\t') {
			rest, _, _ = strings.Cut(rest, "//")
			path := strings.TrimSpace(rest)
			if unquoted, err := strconv.Unquote(path); err == nil {
				path = unquoted
			}
			if path != "" {
				return path, nil
			}
		}
	}
	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("reading %s: %w", goMod, err)
	}
	return "", fmt.Errorf("%s has no module line", goMod)
}

// MigrationsPackage returns the directory and import path of the migrations
// package for models in the Go package modelsPkg, such as shop/catalog →
// <module root>/catalog/migrations and shop/catalog/migrations. dir is any
// directory inside the module, usually the working directory.
func MigrationsPackage(dir, modelsPkg string) (pkgDir, importPath string, err error) {
	root, module, err := FindModule(dir)
	if err != nil {
		return "", "", err
	}
	var rel string
	switch {
	case modelsPkg == module:
	case strings.HasPrefix(modelsPkg, module+"/"):
		rel = strings.TrimPrefix(modelsPkg, module+"/")
	default:
		return "", "", fmt.Errorf("the models package %s is not inside module %s (%s); run makemigrations from the module that holds your models",
			modelsPkg, module, root)
	}
	return filepath.Join(root, filepath.FromSlash(rel), PackageName), modelsPkg + "/" + PackageName, nil
}

// docFile is written into a migrations package when makemigrations creates
// it.
const docFile = `// Package migrations holds the %s app's migrations, written by makemigrations.
// Import it from manage.go for its side effects, so they are compiled in.
package migrations
`

// WriteMigration renders m into pkgDir as <name>.go and returns the file's
// path. It creates pkgDir, with a doc.go, when it does not exist yet, and
// reports that it did, since the package then needs importing from
// manage.go. It never overwrites a file.
func WriteMigration(pkgDir string, m *Migration) (path string, created bool, err error) {
	src, err := Render(m)
	if err != nil {
		return "", false, err
	}
	if _, err := os.Stat(pkgDir); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(pkgDir, 0o755); err != nil {
			return "", false, err
		}
		created = true
		doc := filepath.Join(pkgDir, "doc.go")
		if err := os.WriteFile(doc, []byte(fmt.Sprintf(docFile, m.app)), 0o644); err != nil {
			return "", created, err
		}
	} else if err != nil {
		return "", false, err
	}
	path = filepath.Join(pkgDir, m.Name+".go")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", created, fmt.Errorf("writing migration: %w", err)
	}
	if _, err := f.Write(src); err != nil {
		f.Close()
		return "", created, fmt.Errorf("writing %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return "", created, fmt.Errorf("writing %s: %w", path, err)
	}
	return path, created, nil
}
