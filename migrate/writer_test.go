package migrate_test

import (
	"context"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Samarthegde/go-painless/migrate"
)

// registeredAs returns m as Register stores it for app, with its app set,
// after a 0001_initial it depends on.
func registeredAs(t *testing.T, app string, m migrate.Migration) *migrate.Migration {
	t.Helper()
	r := migrate.NewRegistry()
	r.Register(app, migrate.Migration{Name: "0001_initial"})
	r.Register(app, m)
	g, err := r.Graph()
	if err != nil {
		t.Fatal(err)
	}
	return g.Migration(migrate.Dep{App: app, Name: m.Name})
}

func everyOperation() migrate.Migration {
	return migrate.Migration{
		Name:         "0002_everything",
		Dependencies: []migrate.Dep{{App: "shop", Name: "0001_initial"}},
		Operations: []migrate.Operation{
			migrate.CreateModel{
				Name:  "Box",
				Table: "boxes",
				Fields: []migrate.Field{
					{Name: "id", Type: migrate.Auto},
					{Name: "size", Type: migrate.Real, Default: float64(float32(0.1))},
					{Name: "ratio", Type: migrate.Double, Default: 0.1},
					{Name: "odd", Type: migrate.Double, Null: true, Default: math.NaN()},
					{Name: "label", Type: migrate.Varchar, Column: "lbl", MaxLength: 20, Unique: true, Default: `a "b"`},
					{Name: "open", Type: migrate.Boolean, Index: true, Default: true},
					{Name: "shelf", Type: migrate.SmallInt, Default: int64(-3)},
				},
				Indexes:        []migrate.Index{{Name: "box_size_idx", Fields: []string{"-size"}}},
				UniqueTogether: [][]string{{"size", "label"}},
			},
			migrate.DeleteModel{Name: "Old"},
			migrate.RenameModel{OldName: "Item", NewName: "Product"},
			migrate.AlterModelTable{Name: "Product", Table: "products"},
			migrate.AlterModelTable{Name: "Tag"},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "note", Type: migrate.Text, Null: true}},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "stock", Type: migrate.BigInt}, OneOffDefault: int64(0)},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "seen_at", Type: migrate.Timestamp}, OneOffDefault: migrate.TimestampNow},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "listed_on", Type: migrate.Date}, OneOffDefault: migrate.TimestampNow},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "opens_on", Type: migrate.Date, Default: "2026-01-01"}},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "tags", Type: migrate.ManyToMany, To: "shop.Tag", JoinTable: "product_tags"}},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "category", Type: migrate.ForeignKey, Column: "cat",
				Null: true, Index: true, To: "shop.Category", OnDelete: migrate.SetNull}},
			migrate.RemoveField{Model: "Product", Name: "legacy"},
			migrate.AlterField{Model: "Product", Field: migrate.Field{Name: "title", Type: migrate.Varchar, MaxLength: 200}, OneOffDefault: ""},
			migrate.RenameField{Model: "Product", OldName: "body", NewName: "content"},
			migrate.AddIndex{Model: "Product", Index: migrate.Index{Name: "product_title_idx", Fields: []string{"title", "-stock"}}},
			migrate.RemoveIndex{Model: "Product", Name: "old_idx"},
			migrate.AlterUniqueTogether{Model: "Product", UniqueTogether: [][]string{{"title", "stock"}, {"note"}}},
			migrate.AlterUniqueTogether{Model: "Tag"},
			migrate.RunSQL{SQL: "UPDATE products SET note = 'it''s'", ReverseSQL: "UPDATE products SET note = NULL"},
		},
	}
}

// everyOperationSource is the file everyOperation should give, written by
// hand; only its layout is left to gofmt.
const everyOperationSource = `// Written by go-painless makemigrations. Review it before running migrate; you may edit it.

package migrations

import (
	"math"

	"github.com/Samarthegde/go-painless/migrate"
)

func init() {
	migrate.Register("shop", migrate.Migration{
		Name: "0002_everything",
		Dependencies: []migrate.Dep{
			{App: "shop", Name: "0001_initial"},
		},
		Operations: []migrate.Operation{
			migrate.CreateModel{
				Name: "Box",
				Table: "boxes",
				Fields: []migrate.Field{
					{Name: "id", Type: migrate.Auto},
					{Name: "size", Type: migrate.Real, Default: float32(0.1)},
					{Name: "ratio", Type: migrate.Double, Default: 0.1},
					{Name: "odd", Type: migrate.Double, Null: true, Default: math.NaN()},
					{Name: "label", Type: migrate.Varchar, Column: "lbl", MaxLength: 20, Unique: true, Default: "a \"b\""},
					{Name: "open", Type: migrate.Boolean, Index: true, Default: true},
					{Name: "shelf", Type: migrate.SmallInt, Default: -3},
				},
				Indexes: []migrate.Index{
					{Name: "box_size_idx", Fields: []string{"-size"}},
				},
				UniqueTogether: [][]string{{"size", "label"}},
			},
			migrate.DeleteModel{Name: "Old"},
			migrate.RenameModel{OldName: "Item", NewName: "Product"},
			migrate.AlterModelTable{Name: "Product", Table: "products"},
			migrate.AlterModelTable{Name: "Tag"},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "note", Type: migrate.Text, Null: true}},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "stock", Type: migrate.BigInt}, OneOffDefault: 0},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "seen_at", Type: migrate.Timestamp}, OneOffDefault: "now"},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "listed_on", Type: migrate.Date}, OneOffDefault: "now"},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "opens_on", Type: migrate.Date, Default: "2026-01-01"}},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "tags", Type: migrate.ManyToMany, To: "shop.Tag", JoinTable: "product_tags"}},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "category", Type: migrate.ForeignKey, Column: "cat", Null: true, Index: true, To: "shop.Category", OnDelete: migrate.SetNull}},
			migrate.RemoveField{Model: "Product", Name: "legacy"},
			migrate.AlterField{Model: "Product", Field: migrate.Field{Name: "title", Type: migrate.Varchar, MaxLength: 200}, OneOffDefault: ""},
			migrate.RenameField{Model: "Product", OldName: "body", NewName: "content"},
			migrate.AddIndex{Model: "Product", Index: migrate.Index{Name: "product_title_idx", Fields: []string{"title", "-stock"}}},
			migrate.RemoveIndex{Model: "Product", Name: "old_idx"},
			migrate.AlterUniqueTogether{Model: "Product", UniqueTogether: [][]string{{"title", "stock"}, {"note"}}},
			migrate.AlterUniqueTogether{Model: "Tag"},
			migrate.RunSQL{SQL: "UPDATE products SET note = 'it''s'", ReverseSQL: "UPDATE products SET note = NULL"},
		},
	})
}
`

func TestRenderEveryOperation(t *testing.T) {
	got, err := migrate.Render(registeredAs(t, "shop", everyOperation()))
	if err != nil {
		t.Fatal(err)
	}
	want, err := format.Source([]byte(everyOperationSource))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("rendered:\n%s\nwant:\n%s", got, want)
	}
	formatted, err := format.Source(got)
	if err != nil || string(formatted) != string(got) {
		t.Errorf("rendered file is not gofmt-clean (err %v)", err)
	}
}

func TestRenderInitialMigrationWithoutMath(t *testing.T) {
	got, err := migrate.Render(registeredAs(t, "shop", migrate.Migration{
		Name:       "0002_box",
		Operations: []migrate.Operation{migrate.CreateModel{Name: "Box", Fields: []migrate.Field{{Name: "id", Type: migrate.Auto}}}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	src := string(got)
	if strings.Contains(src, `"math"`) || strings.Contains(src, "Dependencies") || strings.Contains(src, "Table:") {
		t.Errorf("rendered file has more than it needs:\n%s", src)
	}
	if !strings.Contains(src, "\nimport \"github.com/Samarthegde/go-painless/migrate\"\n") {
		t.Errorf("rendered file lacks the single migrate import:\n%s", src)
	}
}

func TestRenderRefusesRunGo(t *testing.T) {
	_, err := migrate.Render(registeredAs(t, "shop", migrate.Migration{
		Name:       "0002_data",
		Operations: []migrate.Operation{migrate.RunGo{Code: func(context.Context, pgx.Tx) error { return nil }}},
	}))
	if err == nil || !strings.Contains(err.Error(), "Raw Go operation can't be written") {
		t.Errorf("error = %v, want RunGo refused", err)
	}
}

func TestMigrationsPackage(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("// shop\nmodule \"example.com/shop\" // the shop\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "cmd", "manage")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	dir, importPath, err := migrate.MigrationsPackage(sub, "example.com/shop/catalog")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "catalog", "migrations"); dir != want || importPath != "example.com/shop/catalog/migrations" {
		t.Errorf("got %s, %s; want %s, example.com/shop/catalog/migrations", dir, importPath, want)
	}
	if dir, _, err := migrate.MigrationsPackage(root, "example.com/shop"); err != nil || dir != filepath.Join(root, "migrations") {
		t.Errorf("models at the module root: got %s, %v", dir, err)
	}
	if _, _, err := migrate.MigrationsPackage(root, "example.com/shopfront/catalog"); err == nil ||
		!strings.Contains(err.Error(), "not inside module example.com/shop") {
		t.Errorf("package outside the module: error = %v", err)
	}
}

func TestWriteMigrationCreatesPackageAndNeverOverwrites(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "catalog", "migrations")
	m := registeredAs(t, "catalog", migrate.Migration{
		Name:       "0002_box",
		Operations: []migrate.Operation{migrate.CreateModel{Name: "Box", Fields: []migrate.Field{{Name: "id", Type: migrate.Auto}}}},
	})
	path, created, err := migrate.WriteMigration(dir, m)
	if err != nil || !created || path != filepath.Join(dir, "0002_box.go") {
		t.Fatalf("first write: %s, created %v, err %v", path, created, err)
	}
	doc, err := os.ReadFile(filepath.Join(dir, "doc.go"))
	if err != nil || !strings.Contains(string(doc), "catalog app's migrations") || !strings.Contains(string(doc), "package migrations") {
		t.Errorf("doc.go = %q, %v", doc, err)
	}
	if _, _, err := migrate.WriteMigration(dir, m); !errors.Is(err, fs.ErrExist) {
		t.Errorf("second write: error = %v, want it refused because the file exists", err)
	}
}

// dumpProgram prints every model of the migrations it imports, in the
// format dumpState uses, so the test can compare the two.
const dumpProgram = `package main

import (
	"fmt"
	"os"

	_ "example.com/shop/catalog/migrations"
	"github.com/Samarthegde/go-painless/migrate"
)

func main() {
	g, err := migrate.DefaultRegistry().Graph()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	s, err := g.State(g.Order())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(g.Order())
	for _, m := range s.Models() {
		fmt.Printf("%#v\n", *m)
		for _, f := range m.Fields {
			fmt.Printf("  %s default %T\n", f.Name, f.Default)
		}
	}
}
`

func dumpState(g *migrate.Graph, s *migrate.State) string {
	var b strings.Builder
	fmt.Fprintln(&b, g.Order())
	for _, m := range s.Models() {
		fmt.Fprintf(&b, "%#v\n", *m)
		for _, f := range m.Fields {
			fmt.Fprintf(&b, "  %s default %T\n", f.Name, f.Default)
		}
	}
	return b.String()
}

func goCommand(t *testing.T, dir string, args ...string) string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("the go command is needed to compile generated migrations: %v", err)
	}
	cmd := exec.Command(goBin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOWORK=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// TestGeneratedMigrationsCompileAndReplay writes the autodetector's
// migrations into a temporary module, compiles them, and checks that the
// compiled program rebuilds exactly the models the autodetector worked from.
func TestGeneratedMigrationsCompileAndReplay(t *testing.T) {
	repo, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	sum, err := os.ReadFile(filepath.Join(repo, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	goMod := "module example.com/shop\n\ngo 1.27.3\n\nrequire github.com/Samarthegde/go-painless v0.0.0\n\n" +
		"replace github.com/Samarthegde/go-painless => " + repo + "\n"
	for name, content := range map[string][]byte{"go.mod": []byte(goMod), "go.sum": sum, "main.go": []byte(dumpProgram)} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pkgDir, importPath, err := migrate.MigrationsPackage(dir, "example.com/shop/catalog")
	if err != nil || importPath != "example.com/shop/catalog/migrations" {
		t.Fatalf("MigrationsPackage: %s, %v", importPath, err)
	}

	// 0001: every test model, from the registry.
	empty, err := migrate.NewRegistry().Graph()
	if err != nil {
		t.Fatal(err)
	}
	a := &migrate.Autodetector{Graph: empty, Models: migrate.FromRegistry(testRegistry(t)),
		Apps: []string{"catalog"}, Questioner: migrate.NonInteractiveQuestioner{}}
	first, err := a.Changes(nil, "")
	if err != nil || len(first) != 1 || first[0].Name != "0001_initial" {
		t.Fatalf("initial changes: %v, %v", first, err)
	}
	if _, created, err := migrate.WriteMigration(pkgDir, first[0]); err != nil || !created {
		t.Fatalf("writing 0001: created %v, err %v", created, err)
	}

	// 0002: changes that need questions answered and values written exactly.
	r := migrate.NewRegistry()
	r.Register("catalog", *first[0])
	r.Register("catalog", migrate.Migration{
		Name:         "x",
		Dependencies: []migrate.Dep{first[0].Key()},
		Operations: []migrate.Operation{
			migrate.RenameField{Model: "Product", OldName: "body", NewName: "content"},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "quantity", Type: migrate.Integer}, OneOffDefault: 0},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "seen_at", Type: migrate.Timestamp}, OneOffDefault: migrate.TimestampNow},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "listed_on", Type: migrate.Date}, OneOffDefault: migrate.TimestampNow},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "opens_on", Type: migrate.Date, Default: "2026-01-01"}},
			migrate.AddField{Model: "Product", Field: migrate.Field{Name: "odd", Type: migrate.Double, Null: true, Default: math.Inf(-1)}},
			migrate.AlterField{Model: "Product", Field: migrate.Field{Name: "weight", Type: migrate.Real, Default: float32(0.1)}},
			migrate.AlterField{Model: "Product", Field: migrate.Field{Name: "note", Type: migrate.Varchar, MaxLength: 500}, OneOffDefault: ""},
			migrate.RemoveField{Model: "OrderItem", Name: "user"},
			migrate.AlterModelTable{Name: "Tag", Table: "tags"},
			migrate.AddIndex{Model: "Tag", Index: migrate.Index{Name: "tag_name_idx", Fields: []string{"-name"}}},
		},
	})
	g, err := r.Graph()
	if err != nil {
		t.Fatal(err)
	}
	target, err := g.State(g.Order())
	if err != nil {
		t.Fatal(err)
	}
	q := &answers{
		renames: map[string]bool{"catalog.Product.body->content": true},
		defaults: map[string]any{
			"add catalog.Product.quantity":  int64(0),
			"add catalog.Product.seen_at":   migrate.TimestampNow,
			"add catalog.Product.listed_on": migrate.TimestampNow,
			"alter catalog.Product.note":    "",
		},
	}
	a = &migrate.Autodetector{Graph: chainOf(t, first...), Models: target, Apps: []string{"catalog"}, Questioner: q}
	second, err := a.Changes(nil, "")
	if err != nil || len(second) != 1 {
		t.Fatalf("second changes: %v, %v", second, err)
	}
	if _, created, err := migrate.WriteMigration(pkgDir, second[0]); err != nil || created {
		t.Fatalf("writing 0002: created %v, err %v", created, err)
	}

	goCommand(t, dir, "vet", "./...")
	got := goCommand(t, dir, "run", ".")
	all := chainOf(t, append(first, second...)...)
	want, err := all.State(all.Order())
	if err != nil {
		t.Fatal(err)
	}
	if wantDump := dumpState(all, want); got != wantDump {
		t.Errorf("the compiled migrations rebuild different models:\n got %s\nwant %s", got, wantDump)
	}
	written, err := os.ReadFile(filepath.Join(pkgDir, second[0].Name+".go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`Field: migrate.Field{Name: "listed_on", Type: migrate.Date}, OneOffDefault: "now"}`,
		`Field: migrate.Field{Name: "opens_on", Type: migrate.Date, Default: "2026-01-01"}}`,
	} {
		if !strings.Contains(string(written), want) {
			t.Errorf("%s lacks %s:\n%s", second[0].Name, want, written)
		}
	}
	for _, name := range []string{"0001_initial.go", second[0].Name + ".go"} {
		src, err := os.ReadFile(filepath.Join(pkgDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if formatted, err := format.Source(src); err != nil || string(formatted) != string(src) {
			t.Errorf("%s is not gofmt-clean (err %v)", name, err)
		}
	}
}

// chainOf registers migrations the autodetector returned, as their files
// would.
func chainOf(t *testing.T, ms ...*migrate.Migration) *migrate.Graph {
	t.Helper()
	r := migrate.NewRegistry()
	for _, m := range ms {
		r.Register(m.App(), *m)
	}
	g, err := r.Graph()
	if err != nil {
		t.Fatal(err)
	}
	return g
}
