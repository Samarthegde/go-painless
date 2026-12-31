package painless

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Samarthegde/go-painless/internal/pgtest"
	"github.com/Samarthegde/go-painless/migrate"
	"github.com/Samarthegde/go-painless/schema"
)

func library() AppConfig { return App("library", Author{}, Book{}) }

// newManager returns a manager for options with its own migrations, reading
// stdin and using databaseURL as DATABASE_URL.
func newManager(t *testing.T, migrations *migrate.Registry, stdin, databaseURL string, options ...ManageOption) *manager {
	t.Helper()
	t.Cleanup(func() { registry.Store(nil) })
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	m := &manager{
		migrations: migrations, stdin: strings.NewReader(stdin),
		getenv: func(key string) string {
			if key == DatabaseURLEnv {
				return databaseURL
			}
			return ""
		},
		workDir: wd,
	}
	m.install(options)
	return m
}

func runManager(m *manager, args ...string) (code int, stdout, stderr string) {
	var out, errOut strings.Builder
	m.stdout, m.stderr = &out, &errOut
	code = m.run(context.Background(), args)
	return code, out.String(), errOut.String()
}

// initialMigrations returns a registry holding the migrations that
// makemigrations would write first for apps.
func initialMigrations(t *testing.T, apps ...AppConfig) *migrate.Registry {
	t.Helper()
	specs := make([]schema.AppSpec, len(apps))
	for i, a := range apps {
		specs[i] = a.spec
	}
	reg, err := schema.Build(specs...)
	if err != nil {
		t.Fatal(err)
	}
	empty, err := migrate.NewRegistry().Graph()
	if err != nil {
		t.Fatal(err)
	}
	a := &migrate.Autodetector{Graph: empty, Models: migrate.FromRegistry(reg), Apps: reg.Apps(), Questioner: migrate.NonInteractiveQuestioner{}}
	changes, err := a.Changes(nil, "")
	if err != nil {
		t.Fatal(err)
	}
	r := migrate.NewRegistry()
	for _, m := range changes {
		r.Register(m.App(), *m)
	}
	return r
}

func TestManageUsage(t *testing.T) {
	m := newManager(t, migrate.NewRegistry(), "", "")
	if code, out, _ := runManager(m); code != 0 || !strings.Contains(out, "makemigrations [app...]") {
		t.Errorf("no arguments: status %d, output %q; want usage and 0", code, out)
	}
	if code, _, errOut := runManager(m, "runserver"); code != 2 || !strings.Contains(errOut, `Unknown command: "runserver"`) {
		t.Errorf("unknown command: status %d, stderr %q; want 2", code, errOut)
	}
	if code, _, errOut := runManager(m, "migrate", "--fake"); code != 2 || !strings.Contains(errOut, "flag provided but not defined: -fake") {
		t.Errorf("unknown flag: status %d, stderr %q; want 2", code, errOut)
	}
	if code, _, errOut := runManager(m, "sqlmigrate", "library"); code != 2 || !strings.Contains(errOut, "sqlmigrate takes an app and a migration name") {
		t.Errorf("sqlmigrate without a migration: status %d, stderr %q; want 2", code, errOut)
	}
}

func TestManageHelpListsAddedCommands(t *testing.T) {
	noop := func(context.Context, CommandEnv, []string) error { return nil }
	m := newManager(t, migrate.NewRegistry(), "", "")
	if _, out, _ := runManager(m, "help"); strings.Contains(out, "runserver") || strings.Contains(out, "startapp") {
		t.Errorf("help without added commands lists runserver or startapp:\n%s", out)
	}
	m = newManager(t, migrate.NewRegistry(), "", "", library(),
		Commands{
			{Name: "startapp", Args: "<name>", Help: "Write a new app's starter files.", Run: noop},
			{Name: "runserver", Args: "[addr]", Help: "Serve the API.", Run: noop},
		},
		Command{Name: "check", Help: "Run the startup checks.", Run: noop},
	)
	code, out, _ := runManager(m, "help")
	if code != 0 {
		t.Fatalf("help: status %d", code)
	}
	for _, want := range []string{
		"  runserver [addr]\n      Serve the API.\n",
		"  startapp <name>\n      Write a new app's starter files.\n",
		"  check\n      Run the startup checks.\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("help lacks %q:\n%s", want, out)
		}
	}
	var order []int
	for _, name := range []string{"check", "makemigrations", "migrate ", "runserver", "showmigrations", "sqlmigrate", "startapp"} {
		order = append(order, strings.Index(out, "\n  "+name))
	}
	if slices.Contains(order, -1) || !slices.IsSorted(order) {
		t.Errorf("help is not every command in alphabetical order (positions %v):\n%s", order, out)
	}
}

func TestManageRunsAddedCommand(t *testing.T) {
	migrations := migrate.NewRegistry()
	var gotArgs []string
	var gotEnv CommandEnv
	var registered bool
	cmd := Command{Name: "greet", Run: func(_ context.Context, env CommandEnv, args []string) error {
		gotArgs, gotEnv, registered = args, env, registry.Load() != nil
		fmt.Fprintln(env.Stdout, "hello")
		return nil
	}}
	m := newManager(t, migrations, "", "postgres://example", library(), cmd)
	code, out, errOut := runManager(m, "greet", "a", "--b")
	if code != 0 || out != "hello\n" || errOut != "" {
		t.Fatalf("status %d, stdout %q, stderr %q; want 0 and hello", code, out, errOut)
	}
	if !slices.Equal(gotArgs, []string{"a", "--b"}) {
		t.Errorf("args %q, want [a --b]", gotArgs)
	}
	if !registered {
		t.Error("the command ran before the models were registered")
	}
	if gotEnv.Dir != m.workDir || gotEnv.Migrations != migrations || gotEnv.Getenv(DatabaseURLEnv) != "postgres://example" || gotEnv.Stdin == nil || gotEnv.Stderr == nil {
		t.Errorf("env %+v: want the manager's directory, migrations, environment and input", gotEnv)
	}

	ran := false
	cmd.Run = func(context.Context, CommandEnv, []string) error { ran = true; return nil }
	m = newManager(t, migrations, "", "", App("library", Typo{}), cmd)
	if code, _, errOut := runManager(m, "greet"); code != 1 || ran || !strings.Contains(errOut, "max_lenght") {
		t.Errorf("failing startup checks: status %d, ran %v, stderr %q; want 1 without running", code, ran, errOut)
	}
}

func TestManageAddedCommandErrors(t *testing.T) {
	fail := func(err error) Command {
		return Command{Name: "fail", Run: func(context.Context, CommandEnv, []string) error { return err }}
	}
	m := newManager(t, migrate.NewRegistry(), "", "", fail(UsageError{"fail takes no arguments"}))
	if code, _, errOut := runManager(m, "fail", "x"); code != 2 || !strings.HasPrefix(errOut, "fail takes no arguments\n\nUsage:") || !strings.Contains(errOut, "  fail\n") {
		t.Errorf("usage error: status %d, stderr %q; want 2, the message and the help", code, errOut)
	}
	m = newManager(t, migrate.NewRegistry(), "", "", fail(errors.New("Error: That port is already in use.")))
	if code, _, errOut := runManager(m, "fail"); code != 1 || errOut != "Error: That port is already in use.\n" {
		t.Errorf("error: status %d, stderr %q; want 1 and the message alone", code, errOut)
	}

	noop := func(context.Context, CommandEnv, []string) error { return nil }
	for _, tc := range []struct {
		name  string
		added Commands
		want  string
	}{
		{"twice", Commands{{Name: "x", Run: noop}, {Name: "x", Run: noop}}, `painless: the command "x" is added twice`},
		{"built in", Commands{{Name: "migrate", Run: noop}}, `painless: the command "migrate" is built in and can't be added`},
		{"no run", Commands{{Name: "x"}}, `painless: an added command needs a Name and a Run; got "x"`},
		{"no name", Commands{{Run: noop}}, `painless: an added command needs a Name and a Run; got ""`},
	} {
		m := newManager(t, migrate.NewRegistry(), "", "", tc.added)
		if code, _, errOut := runManager(m, "help"); code != 1 || errOut != tc.want+"\n" {
			t.Errorf("%s: status %d, stderr %q; want 1 and %q", tc.name, code, errOut, tc.want)
		}
	}
}

func TestManageRunsStartupChecks(t *testing.T) {
	m := newManager(t, migrate.NewRegistry(), "", "", App("library", Typo{}))
	code, _, errOut := runManager(m, "makemigrations")
	if code != 1 || !strings.Contains(errOut, `library.Typo.title: unknown tag option "max_lenght"`) {
		t.Errorf("status %d, stderr %q; want 1 and the problem", code, errOut)
	}
}

func TestParseArgsAllowsFlagsAfterPositionals(t *testing.T) {
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	name := fs.String("name", "", "")
	dry := fs.Bool("dry-run", false, "")
	pos, err := parseArgs(fs, []string{"catalog", "--name", "x", "blog", "--dry-run", "--", "-odd"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pos, []string{"catalog", "blog", "-odd"}) || *name != "x" || !*dry {
		t.Errorf("positional %q, name %q, dry-run %v", pos, *name, *dry)
	}
	fs = flag.NewFlagSet("x", flag.ContinueOnError)
	name = fs.String("name", "", "")
	if _, err := parseArgs(fs, []string{"--name=y"}); err != nil || *name != "y" {
		t.Errorf("--name=y: name %q, err %v", *name, err)
	}
}

func TestMakemigrationsCheckAndDryRunWriteNothing(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, flagName := range []string{"--check", "--dry-run"} {
		m := newManager(t, migrate.NewRegistry(), "", "", library())
		code, out, errOut := runManager(m, "makemigrations", flagName)
		want := map[string]int{"--check": 1, "--dry-run": 0}[flagName]
		if code != want {
			t.Errorf("%s: status %d, want %d (stderr %q)", flagName, code, want, errOut)
		}
		for _, line := range []string{
			"Migrations for 'library':\n  migrations/0001_initial.go\n",
			"    - Create model Author\n",
			"    - Create model Book\n",
		} {
			if !strings.Contains(out, line) {
				t.Errorf("%s: output %q lacks %q", flagName, out, line)
			}
		}
		if _, err := os.Stat(filepath.Join(wd, "migrations")); !os.IsNotExist(err) {
			t.Fatalf("%s wrote the migrations package (stat: %v)", flagName, err)
		}
	}
}

func TestMakemigrationsWithNoChanges(t *testing.T) {
	m := newManager(t, initialMigrations(t, library()), "", "", library())
	for _, args := range [][]string{{"makemigrations"}, {"makemigrations", "--check"}} {
		if code, out, errOut := runManager(m, args...); code != 0 || out != "No changes detected\n" {
			t.Errorf("%v: status %d, output %q, stderr %q", args, code, out, errOut)
		}
	}
	if _, out, _ := runManager(m, "makemigrations", "library"); out != "No changes detected in app 'library'\n" {
		t.Errorf("makemigrations library: output %q", out)
	}
}

func TestMakemigrationsArgumentErrors(t *testing.T) {
	m := newManager(t, migrate.NewRegistry(), "", "", library())
	if code, _, errOut := runManager(m, "makemigrations", "nope"); code != 1 || errOut != "No installed app with label 'nope'.\n" {
		t.Errorf("unknown app: status %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runManager(m, "makemigrations", "--name", "bad name"); code != 1 || !strings.Contains(errOut, "only letters, digits and _") {
		t.Errorf("bad name: status %d, stderr %q", code, errOut)
	}
}

func TestMakemigrationsRefusesUnimportedPackage(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module github.com/Samarthegde/go-painless\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "migrations")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "0001_initial.go"), []byte("package migrations\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newManager(t, migrate.NewRegistry(), "", "", library())
	m.workDir = root
	code, _, errOut := runManager(m, "makemigrations")
	if code != 1 || !strings.Contains(errOut, `_ "github.com/Samarthegde/go-painless/migrations"`) {
		t.Errorf("status %d, stderr %q; want an error giving the import line", code, errOut)
	}
}

func noteMigrations(t *testing.T) *migrate.Registry {
	t.Helper()
	r := migrate.NewRegistry()
	r.Register("library", migrate.Migration{Name: "0001_initial", Operations: []migrate.Operation{
		migrate.CreateModel{Name: "Author", Fields: []migrate.Field{
			{Name: "id", Type: migrate.Auto}, {Name: "name", Type: migrate.Varchar, MaxLength: 100},
		}},
	}})
	r.Register("library", migrate.Migration{
		Name:         "0002_note",
		Dependencies: []migrate.Dep{{App: "library", Name: "0001_initial"}},
		Operations: []migrate.Operation{
			migrate.AddField{Model: "Author", Field: migrate.Field{Name: "note", Type: migrate.Text, Null: true}},
			migrate.RunSQL{SQL: "UPDATE library_author SET note = 'x';", ReverseSQL: "UPDATE library_author SET note = NULL"},
			migrate.RunGo{Code: func(context.Context, pgx.Tx) error { return nil }},
		},
	})
	return r
}

func TestManageCommandsOnDateFields(t *testing.T) {
	m := newManager(t, initialMigrations(t, catalogApp()), "", "", catalogApp())
	code, out, errOut := runManager(m, "sqlmigrate", "catalog", "0001")
	if code != 0 {
		t.Fatalf("sqlmigrate: status %d, stderr %q", code, errOut)
	}
	for _, col := range []string{`"listed_on" date NOT NULL`, `"ends" date NULL`, `"opens" date DEFAULT '2026-01-01' NOT NULL`, `"added_on" date NOT NULL`} {
		if !strings.Contains(out, col) {
			t.Errorf("sqlmigrate lacks %s:\n%s", col, out)
		}
	}

	// Migrations where listed_on was a time.Time: makemigrations alters it
	// to the painless.Date the model now has.
	g, err := initialMigrations(t, catalogApp()).Graph()
	if err != nil {
		t.Fatal(err)
	}
	initial := *g.Migration(migrate.Dep{App: "catalog", Name: "0001_initial"})
	initial.Operations = slices.Clone(initial.Operations)
	for i, op := range initial.Operations {
		if cm, ok := op.(migrate.CreateModel); ok && cm.Name == "Event" {
			cm.Fields = slices.Clone(cm.Fields)
			for j := range cm.Fields {
				if cm.Fields[j].Name == "listed_on" {
					cm.Fields[j].Type = migrate.Timestamp
				}
			}
			initial.Operations[i] = cm
		}
	}
	timestamps := migrate.NewRegistry()
	timestamps.Register("catalog", initial)
	m = newManager(t, timestamps, "", "", catalogApp())
	code, out, errOut = runManager(m, "makemigrations", "--dry-run", "catalog")
	if code != 0 || !strings.Contains(out, "0002_alter_event_listed_on.go\n    - Alter field listed_on on event\n") {
		t.Errorf("makemigrations after time.Time became painless.Date: status %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestSqlmigrate(t *testing.T) {
	m := newManager(t, noteMigrations(t), "", "", App("library", Author{}))
	code, out, errOut := runManager(m, "sqlmigrate", "library", "0002")
	want := `BEGIN;
--
-- Add field note to author
--
ALTER TABLE "library_author" ADD COLUMN "note" text NULL;
--
-- Raw SQL operation
--
UPDATE library_author SET note = 'x';
--
-- Raw Go operation
--
-- THIS OPERATION CANNOT BE WRITTEN AS SQL
COMMIT;
`
	if code != 0 || out != want {
		t.Errorf("status %d (stderr %q), output:\n%s\nwant:\n%s", code, errOut, out, want)
	}

	code, out, errOut = runManager(m, "sqlmigrate", "library", "0001_initial")
	want = `BEGIN;
--
-- Create model Author
--
CREATE TABLE "library_author" (
    "id" bigserial NOT NULL PRIMARY KEY,
    "name" varchar(100) NOT NULL
);
COMMIT;
`
	if code != 0 || out != want {
		t.Errorf("0001: status %d (stderr %q), output:\n%s\nwant:\n%s", code, errOut, out, want)
	}

	code, out, errOut = runManager(m, "sqlmigrate", "--backwards", "library", "0001")
	want = "BEGIN;\n--\n-- Undo Create model Author\n--\nDROP TABLE \"library_author\";\nCOMMIT;\n"
	if code != 0 || out != want {
		t.Errorf("--backwards: status %d (stderr %q), output %q, want %q", code, errOut, out, want)
	}

	code, _, errOut = runManager(m, "sqlmigrate", "library", "0002", "--backwards")
	if code != 1 || errOut != "Operation RunGo in library.0002_note is not reversible\n" {
		t.Errorf("irreversible --backwards: status %d, stderr %q", code, errOut)
	}
	code, _, errOut = runManager(m, "sqlmigrate", "library", "0009")
	if code != 1 || errOut != "Cannot find a migration matching '0009' from app 'library'.\n" {
		t.Errorf("unknown migration: status %d, stderr %q", code, errOut)
	}
}

func TestDatabaseCommandsNeedDatabaseURL(t *testing.T) {
	m := newManager(t, noteMigrations(t), "", "", App("library", Author{}))
	for _, cmd := range []string{"migrate", "showmigrations"} {
		code, _, errOut := runManager(m, cmd)
		if code != 1 || !strings.Contains(errOut, "DATABASE_URL is not set") {
			t.Errorf("%s: status %d, stderr %q", cmd, code, errOut)
		}
	}
}

// schemaURL returns the test database's URL with a fresh schema of its own
// as the search_path.
func schemaURL(t *testing.T, name string) string {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(ctx); err != nil {
			t.Errorf("closing connection: %v", err)
		}
	}()
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", name)
	u.RawQuery = q.Encode()
	return u.String()
}

func TestMigrateAndShowmigrations(t *testing.T) {
	m := newManager(t, noteMigrations(t), "", schemaURL(t, "manage_test"), App("library", Author{}))
	check := func(args []string, wantCode int, want string) {
		t.Helper()
		code, out, errOut := runManager(m, args...)
		if code != wantCode || out != want {
			t.Errorf("%v: status %d (stderr %q), output:\n%s\nwant:\n%s", args, code, errOut, out, want)
		}
	}
	check([]string{"showmigrations"}, 0, "library\n [ ] 0001_initial\n [ ] 0002_note\n")
	check([]string{"migrate", "library", "0001"}, 0, "Operations to perform:\n  Target specific migration: 0001_initial, from library\n"+
		"Running migrations:\n  Applying library.0001_initial... OK\n")
	check([]string{"showmigrations", "library"}, 0, "library\n [X] 0001_initial\n [ ] 0002_note\n")
	check([]string{"migrate", "--plan"}, 0, "Planned operations:\nlibrary.0002_note\n"+
		"    Add field note to author\n    Raw SQL operation\n    Raw Go operation\n")
	check([]string{"migrate"}, 0, "Operations to perform:\n  Apply all migrations: library\n"+
		"Running migrations:\n  Applying library.0002_note... OK\n")
	check([]string{"migrate"}, 0, "Operations to perform:\n  Apply all migrations: library\n"+
		"Running migrations:\n  No migrations to apply.\n")
	check([]string{"showmigrations"}, 0, "library\n [X] 0001_initial\n [X] 0002_note\n")
	check([]string{"migrate", "library", "zero"}, 1, "Operations to perform:\n  Unapply all migrations: library\n")

	code, _, errOut := runManager(m, "migrate", "nope")
	if code != 1 || errOut != "No installed app with label 'nope'.\n" {
		t.Errorf("migrate nope: status %d, stderr %q", code, errOut)
	}
	code, _, errOut = runManager(m, "migrate", "library", "zero")
	if code != 1 || errOut != fmt.Sprintln("Operation RunGo in library.0002_note is not reversible") {
		t.Errorf("migrate library zero: status %d, stderr %q", code, errOut)
	}
}
