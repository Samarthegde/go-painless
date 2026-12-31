package migrate_test

import (
	"context"
	"errors"
	"go/format"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Samarthegde/go-painless/internal/pgtest"
)

// project is a temporary Go module that uses go-painless the way a user's
// project does: models packages, cmd/manage/main.go, and the migrations
// makemigrations writes.
type project struct {
	t     *testing.T
	dir   string
	bin   string
	dbURL string
}

func testdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "e2e", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// newProject writes a project with the given catalog models, pointing
// DATABASE_URL at the schema conn uses.
func newProject(t *testing.T, conn *pgx.Conn, models string) *project {
	t.Helper()
	repo, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	sum, err := os.ReadFile(filepath.Join(repo, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	p := &project{t: t, dir: t.TempDir(), dbURL: schemaURL(t, queryOne[string](t, conn, "SELECT current_schema()"))}
	p.bin = filepath.Join(p.dir, "manage.bin")
	goMod := "module example.com/shop\n\ngo 1.27.3\n\nrequire github.com/Samarthegde/go-painless v0.0.0\n\n" +
		"replace github.com/Samarthegde/go-painless => " + repo + "\n"
	p.write("go.mod", []byte(goMod))
	p.write("go.sum", sum)
	p.write("cmd/manage/main.go", testdata(t, "manage.go.txt"))
	p.write("blog/models.go", testdata(t, "blog_models.go.txt"))
	p.setModels(models)
	return p
}

func schemaURL(t *testing.T, schema string) string {
	t.Helper()
	u, err := url.Parse(pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}

func (p *project) write(rel string, content []byte) {
	p.t.Helper()
	path := filepath.Join(p.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		p.t.Fatal(err)
	}
}

func (p *project) read(rel string) string {
	p.t.Helper()
	b, err := os.ReadFile(filepath.Join(p.dir, filepath.FromSlash(rel)))
	if err != nil {
		p.t.Fatal(err)
	}
	return string(b)
}

func (p *project) exists(rel string) bool {
	_, err := os.Stat(filepath.Join(p.dir, filepath.FromSlash(rel)))
	return err == nil
}

func (p *project) setModels(name string) {
	p.t.Helper()
	p.write("catalog/models.go", testdata(p.t, name))
}

// build compiles manage.go with the current models and migrations, after
// checking the whole project with go vet.
func (p *project) build() {
	p.t.Helper()
	goCommand(p.t, p.dir, "vet", "./...")
	goCommand(p.t, p.dir, "build", "-o", p.bin, "./cmd/manage")
}

// manage runs the built manage.go with stdin as its input.
func (p *project) manage(stdin string, args ...string) (code int, stdout, stderr string) {
	p.t.Helper()
	cmd := exec.Command(p.bin, args...)
	cmd.Dir = p.dir
	cmd.Env = append(os.Environ(), "DATABASE_URL="+p.dbURL)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		code = exit.ExitCode()
	case err != nil:
		p.t.Fatal(err)
	}
	return code, out.String(), errOut.String()
}

// mustManage runs manage.go and fails the test unless it exits with 0.
func (p *project) mustManage(stdin string, args ...string) string {
	p.t.Helper()
	code, out, errOut := p.manage(stdin, args...)
	if code != 0 {
		p.t.Fatalf("manage %s: status %d\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), code, out, errOut)
	}
	return out
}

var importLine = regexp.MustCompile(`(?m)^\t(_ "[^"]+")$`)

// addImports adds the import lines makemigrations printed to manage.go, as
// its message asks.
func (p *project) addImports(output string) {
	p.t.Helper()
	lines := importLine.FindAllStringSubmatch(output, -1)
	if len(lines) == 0 {
		p.t.Fatalf("makemigrations printed no import line:\n%s", output)
	}
	src := p.read("cmd/manage/main.go")
	for _, l := range lines {
		src = strings.Replace(src, "import (\n", "import (\n\t"+l[1]+"\n", 1)
	}
	p.write("cmd/manage/main.go", []byte(src))
}

// checkFile compares a generated migration with a hand-written expected
// file, whose layout gofmt settles, and checks the generated one is
// gofmt-clean.
func (p *project) checkFile(rel, expected string) {
	p.t.Helper()
	got := p.read(rel)
	want, err := format.Source(testdata(p.t, "expected/"+expected))
	if err != nil {
		p.t.Fatal(err)
	}
	if got != string(want) {
		p.t.Errorf("%s:\n%s\nwant (%s):\n%s", rel, got, expected, want)
	}
	if formatted, err := format.Source([]byte(got)); err != nil || string(formatted) != got {
		p.t.Errorf("%s is not gofmt-clean (err %v)", rel, err)
	}
}

func checkContains(t *testing.T, what, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s lacks %q; it is:\n%s", what, w, got)
		}
	}
}

func execSQL(t *testing.T, conn *pgx.Conn, sql string) {
	t.Helper()
	if _, err := conn.Exec(context.Background(), sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

const (
	name0002 = "0002_alter_tag_table_rename_name_product_title_and_more"
	file0002 = "catalog/migrations/" + name0002 + ".go"
)

// TestEndToEnd follows a project through three versions of its models with
// makemigrations and migrate, as a user would (AC1, AC3, AC4, AC5, AC6).
func TestEndToEnd(t *testing.T) {
	conn := testConn(t)
	p := newProject(t, conn, "models_v1.go.txt")
	p.build()

	// The first makemigrations creates both apps' packages and says what
	// to import.
	out := p.mustManage("", "makemigrations")
	checkContains(t, "first makemigrations output", out,
		"Migrations for 'blog':\n  blog/migrations/0001_initial.go\n    - Create model Author\n",
		"Migrations for 'catalog':\n  catalog/migrations/0001_initial.go\n    - Create model Category\n"+
			"    - Create model Item\n    - Create model Product\n    - Create model Tag\n",
		"Created the migrations package catalog/migrations. Add this import to manage.go",
		"\t_ \"example.com/shop/catalog/migrations\"\n",
		"\t_ \"example.com/shop/blog/migrations\"\n")
	p.checkFile("catalog/migrations/0001_initial.go", "0001_initial.go.txt")
	if !p.exists("catalog/migrations/doc.go") || !p.exists("blog/migrations/0001_initial.go") {
		t.Fatal("makemigrations did not create catalog/migrations/doc.go and blog/migrations/0001_initial.go")
	}
	p.addImports(out)
	p.build()
	if out := p.mustManage("", "makemigrations"); out != "No changes detected\n" {
		t.Errorf("makemigrations with no edits: %q", out)
	}
	if code, out, _ := p.manage("", "makemigrations", "--check"); code != 0 || out != "No changes detected\n" {
		t.Errorf("makemigrations --check with no edits: status %d, output %q", code, out)
	}

	out = p.mustManage("", "migrate")
	want := "Operations to perform:\n  Apply all migrations: blog, catalog\nRunning migrations:\n" +
		"  Applying blog.0001_initial... OK\n  Applying catalog.0001_initial... OK\n"
	if out != want {
		t.Errorf("first migrate:\n%s\nwant:\n%s", out, want)
	}
	snap0001 := snapshot(t, conn)
	execSQL(t, conn, "INSERT INTO catalog_category (name) VALUES ('c')")
	execSQL(t, conn, "INSERT INTO catalog_product (name, body, created_at, category_id) "+
		"SELECT 'Lamp', 'b', now(), id FROM catalog_category")

	// Version 2: a rename, a field without a default, and other changes.
	p.setModels("models_v2.go.txt")
	p.build()
	if code, _, _ := p.manage("", "makemigrations", "--check"); code != 1 {
		t.Errorf("makemigrations --check with pending changes: status %d, want 1", code)
	}
	// --noinput answers no to the rename, so title is a new field without a
	// default, and that is the first one it refuses.
	code, _, errOut := p.manage("", "makemigrations", "--noinput")
	if code != 1 || !strings.Contains(errOut, "'title' to catalog.Product") || !strings.Contains(errOut, "catalog.Product.title") {
		t.Errorf("makemigrations --noinput: status %d, stderr %q; want a refusal naming catalog.Product.title", code, errOut)
	}
	if p.exists(file0002) {
		t.Fatal("a refused makemigrations wrote a migration")
	}
	out = p.mustManage("n\n\"untitled\"\n0\n", "makemigrations", "--dry-run")
	checkContains(t, "makemigrations --dry-run answering n", out,
		"Was product.name renamed to product.title? [y/N] ",
		"    - Remove field name from product\n", "    - Add field title to product\n")
	if p.exists(file0002) {
		t.Fatal("--dry-run wrote a migration")
	}
	out = p.mustManage("y\n0\n", "makemigrations")
	checkContains(t, "makemigrations answering y", out,
		"Was product.name renamed to product.title? [y/N] ",
		"It is impossible to add a non-nullable field 'quantity' to product without specifying a default.",
		"Migrations for 'catalog':\n  "+file0002+"\n",
		"    - Rename field name on product to title\n")
	p.checkFile(file0002, "0002_auto.go.txt")

	// A hand-edited migration still replays, and the next makemigrations is
	// still right.
	src := p.read(file0002)
	edited := strings.Replace(src, "\n\t\t},\n\t})\n}",
		"\n\t\t\tmigrate.RunSQL{SQL: \"UPDATE catalog_product SET body = 'edited'\", ReverseSQL: \"UPDATE catalog_product SET body = 'b'\"},\n\t\t},\n\t})\n}", 1)
	if edited == src {
		t.Fatal("could not add a RunSQL operation to " + file0002)
	}
	p.write(file0002, []byte(edited))
	p.build()
	if out := p.mustManage("", "makemigrations"); out != "No changes detected\n" {
		t.Errorf("makemigrations after a hand edit: %q", out)
	}

	p.mustManage("", "migrate")
	var title, body string
	var quantity int64
	if err := conn.QueryRow(context.Background(), "SELECT title, quantity, body FROM catalog_product").Scan(&title, &quantity, &body); err != nil {
		t.Fatal(err)
	}
	if title != "Lamp" || quantity != 0 || body != "edited" {
		t.Errorf("after 0002 the product is (%q, %d, %q), want the renamed title kept, quantity 0 and the edited body", title, quantity, body)
	}
	snap0002 := snapshot(t, conn)

	// Version 3: a model rename, a deleted model, and a foreign key into
	// another app.
	p.setModels("models_v3.go.txt")
	p.build()
	out = p.mustManage("", "makemigrations", "--noinput", "--dry-run")
	checkContains(t, "makemigrations --noinput --dry-run", out,
		"    - Create model Box\n", "    - Delete model Item\n", "    - Delete model Tag\n")
	out = p.mustManage("y\n", "makemigrations", "--name", "x")
	checkContains(t, "makemigrations --name x", out,
		"Was the model catalog.Item renamed to Box? [y/N] ", "catalog/migrations/0003_x.go\n")
	p.checkFile("catalog/migrations/0003_x.go", "0003_auto.go.txt")
	p.build()
	if out := p.mustManage("", "makemigrations"); out != "No changes detected\n" {
		t.Errorf("makemigrations after 0003: %q", out)
	}

	before := records(t, conn)
	out = p.mustManage("", "migrate", "--plan")
	want = "Planned operations:\ncatalog.0003_x\n    Rename model Item to Box\n    Remove index product_price_idx from product\n" +
		"    Remove field tags from product\n    Add field author to product\n    Delete model Tag\n"
	if out != want {
		t.Errorf("migrate --plan:\n%s\nwant:\n%s", out, want)
	}
	if got := records(t, conn); !slices.Equal(got, before) {
		t.Errorf("migrate --plan changed the records: %v, was %v", got, before)
	}
	p.mustManage("", "migrate")
	wantRecords := []string{"blog.0001_initial", "catalog.0001_initial", "catalog." + name0002, "catalog.0003_x"}
	if got := records(t, conn); !slices.Equal(got, wantRecords) {
		t.Errorf("painless_migrations = %v, want %v", got, wantRecords)
	}
	if out := p.mustManage("", "migrate"); !strings.HasSuffix(out, "Running migrations:\n  No migrations to apply.\n") {
		t.Errorf("migrate with everything applied: %q", out)
	}

	// The migrated schema equals one made fresh from the final models.
	freshConn := testConn(t)
	fresh := newProject(t, freshConn, "models_v3.go.txt")
	fresh.build()
	fresh.addImports(fresh.mustManage("", "makemigrations"))
	fresh.build()
	fresh.mustManage("", "migrate")
	if got, want := snapshot(t, conn), snapshot(t, freshConn); got != want {
		t.Errorf("schema after all migrations differs from the final models made fresh.\nmigrated:\n%s\n\nfresh:\n%s", got, want)
	}

	// Rolling back restores the earlier schema.
	p.mustManage("", "migrate", "catalog", "0001")
	if got := snapshot(t, conn); got != snap0001 {
		t.Errorf("after migrate catalog 0001 the schema differs from after 0001.\ngot:\n%s\n\nwant:\n%s", got, snap0001)
	}
	out = p.mustManage("", "showmigrations")
	want = "blog\n [X] 0001_initial\ncatalog\n [X] 0001_initial\n [ ] " + name0002 + "\n [ ] 0003_x\n"
	if out != want {
		t.Errorf("showmigrations:\n%s\nwant:\n%s", out, want)
	}

	// sqlmigrate prints the SQL migrate runs: running its output by hand
	// gives the same schema, forwards and backwards.
	sql := p.mustManage("", "sqlmigrate", "catalog", "0002")
	if !strings.HasPrefix(sql, "BEGIN;\n--\n-- Rename table for tag to catalog_tags\n--\nALTER TABLE \"catalog_tag\" RENAME TO \"catalog_tags\";\n") ||
		!strings.HasSuffix(sql, "--\n-- Raw SQL operation\n--\nUPDATE catalog_product SET body = 'edited';\nCOMMIT;\n") {
		t.Errorf("sqlmigrate catalog 0002:\n%s", sql)
	}
	execSQL(t, conn, sql)
	if got := snapshot(t, conn); got != snap0002 {
		t.Errorf("running sqlmigrate's SQL gives a different schema from migrate's.\ngot:\n%s\n\nwant:\n%s", got, snap0002)
	}
	back := p.mustManage("", "sqlmigrate", "catalog", "0002", "--backwards")
	if !strings.HasPrefix(back, "BEGIN;\n--\n-- Undo Raw SQL operation\n--\nUPDATE catalog_product SET body = 'b';\n") {
		t.Errorf("sqlmigrate --backwards:\n%s", back)
	}
	execSQL(t, conn, back)
	if got := snapshot(t, conn); got != snap0001 {
		t.Errorf("running sqlmigrate --backwards gives a different schema from before 0002.\ngot:\n%s\n\nwant:\n%s", got, snap0001)
	}
	if code, _, errOut := p.manage("", "sqlmigrate", "catalog", "0009"); code != 1 ||
		errOut != "Cannot find a migration matching '0009' from app 'catalog'.\n" {
		t.Errorf("sqlmigrate of an unknown migration: status %d, stderr %q", code, errOut)
	}
	if code, _, errOut := p.manage("", "migrate", "catalog", "0009"); code != 1 ||
		errOut != "Cannot find a migration matching '0009' from app 'catalog'.\n" {
		t.Errorf("migrate to an unknown target: status %d, stderr %q", code, errOut)
	}

	p.mustManage("", "migrate", "catalog", "zero")
	tables := queryStrings(t, conn, "SELECT tablename::text FROM pg_tables WHERE schemaname = current_schema() ORDER BY 1")
	if want := []string{"blog_author", "painless_migrations"}; !slices.Equal(tables, want) {
		t.Errorf("tables after migrate catalog zero: %v, want %v", tables, want)
	}

	// Two leaf migrations, as from two branches, stop migrate and
	// makemigrations before anything runs.
	p.write("catalog/migrations/0003_y.go", []byte(strings.Replace(p.read("catalog/migrations/0003_x.go"), `"0003_x"`, `"0003_y"`, 1)))
	p.build()
	before = records(t, conn)
	for _, cmd := range []string{"migrate", "makemigrations"} {
		code, _, errOut := p.manage("", cmd)
		if code != 1 || !strings.Contains(errOut, "Conflicting migrations detected") || !strings.Contains(errOut, "(0003_x, 0003_y in catalog)") {
			t.Errorf("%s with two leaves: status %d, stderr %q", cmd, code, errOut)
		}
	}
	if got := records(t, conn); !slices.Equal(got, before) {
		t.Errorf("a conflicting migrate changed the records: %v, was %v", got, before)
	}
}
