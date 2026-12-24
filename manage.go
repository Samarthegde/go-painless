package painless

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Samarthegde/go-painless/migrate"
	"github.com/Samarthegde/go-painless/schema"
)

// DatabaseURLEnv names the environment variable holding the postgres:// URL
// of the database that migrate and showmigrations work on. makemigrations
// and sqlmigrate read only the migration files, so they need no database.
const DatabaseURLEnv = "DATABASE_URL"

// Manage runs the management command named by the program's arguments, like
// Django's manage.py, and exits with its status. Call it from your project's
// cmd/manage/main.go with every app. That file also needs a blank import of
// each app's migrations package, such as _ "shop/catalog/migrations", so
// migrate can find its migrations; makemigrations prints the line to add.
//
//	func main() {
//	    painless.Manage(painless.App("catalog", catalog.Category{}, catalog.Product{}))
//	}
//
// It runs the startup checks first. The commands are makemigrations,
// migrate, showmigrations and sqlmigrate; run it without arguments for help.
// migrate and showmigrations use the database at the DATABASE_URL
// environment variable (see DatabaseURLEnv); makemigrations and sqlmigrate
// need no database.
func Manage(apps ...AppConfig) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	m := &manager{
		apps: apps, migrations: migrate.DefaultRegistry(),
		stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr, getenv: os.Getenv,
	}
	code := m.run(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}

// manager runs one management command. Tests fill it with their own
// migrations, input and output.
type manager struct {
	apps           []AppConfig
	migrations     *migrate.Registry
	stdin          io.Reader
	stdout, stderr io.Writer
	getenv         func(string) string
	workDir        string // where makemigrations looks for go.mod; "" means the current directory
}

const usage = `Usage: go run ./cmd/manage <command> [arguments]

Commands:
  makemigrations [app...] [--name x] [--dry-run] [--check] [--noinput]
      Write new migrations for model changes.
  migrate [app] [migration or zero] [--plan]
      Apply or roll back migrations.
  showmigrations [app...]
      List migrations, with [X] for applied ones.
  sqlmigrate <app> <migration> [--backwards]
      Print a migration's SQL without running it.

migrate and showmigrations use the database at $DATABASE_URL.
makemigrations and sqlmigrate need no database.
`

// exitStatus ends a command with a status and no further message, as
// makemigrations --check does when changes are pending.
type exitStatus int

func (e exitStatus) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

// usageError reports arguments a command does not accept.
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

type command func(m *manager, ctx context.Context, args []string) error

var commands = map[string]command{
	"makemigrations": (*manager).makemigrations,
	"migrate":        (*manager).migrate,
	"showmigrations": (*manager).showmigrations,
	"sqlmigrate":     (*manager).sqlmigrate,
}

// run runs the command in args and returns the exit status: 0 on success, 1
// on failure, 2 for wrong arguments.
func (m *manager) run(ctx context.Context, args []string) int {
	if len(args) == 0 || slices.Contains([]string{"help", "-h", "-help", "--help"}, args[0]) {
		fmt.Fprint(m.stdout, usage)
		return 0
	}
	cmd, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(m.stderr, "Unknown command: %q\n\n%s", args[0], usage)
		return 2
	}
	if err := Setup(m.apps...); err != nil {
		fmt.Fprintln(m.stderr, err)
		return 1
	}
	err := cmd(m, ctx, args[1:])
	var status exitStatus
	var bad usageError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &status):
		return int(status)
	case errors.Is(err, flag.ErrHelp):
		return 0
	case errors.As(err, &bad):
		fmt.Fprintf(m.stderr, "%s\n\n%s", bad.msg, usage)
		return 2
	default:
		fmt.Fprintln(m.stderr, err)
		return 1
	}
}

// parseArgs parses args with fs, allowing flags after positional arguments
// as Django's commands do, and returns the positional ones.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if len(arg) < 2 || arg[0] != '-' {
			positional = append(positional, arg)
			continue
		}
		flags = append(flags, arg)
		name, _, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		f := fs.Lookup(name)
		if f == nil || hasValue {
			continue
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			continue
		}
		if i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	if err := fs.Parse(flags); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, err
		}
		return nil, usageError{err.Error()}
	}
	return positional, nil
}

func (m *manager) newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(m.stderr)
	return fs
}

// checkLabels reports an app label that is not registered.
func checkLabels(reg *schema.Registry, labels []string) error {
	for _, l := range labels {
		if !slices.Contains(reg.Apps(), l) {
			return fmt.Errorf("No installed app with label '%s'.", l)
		}
	}
	return nil
}

var migrationNamePattern = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

func (m *manager) makemigrations(_ context.Context, args []string) error {
	fs := m.newFlagSet("makemigrations")
	name := fs.String("name", "", "use this `name` instead of an automatic one, as in 0003_name")
	dryRun := fs.Bool("dry-run", false, "show the migrations without writing them")
	check := fs.Bool("check", false, "exit with status 1 if model changes have no migration, without writing any")
	noinput := fs.Bool("noinput", false, "ask nothing: no renames, and no one-off defaults")
	labels, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	reg := registry.Load()
	if err := checkLabels(reg, labels); err != nil {
		return err
	}
	if *name != "" && !migrationNamePattern.MatchString(*name) {
		return fmt.Errorf("The migration name must contain only letters, digits and _, not %q.", *name)
	}
	g, err := m.migrations.Graph()
	if err != nil {
		return err
	}
	var q migrate.Questioner = migrate.NewInteractiveQuestioner(m.stdin, m.stdout)
	if *noinput {
		q = migrate.NonInteractiveQuestioner{Out: m.stdout}
	}
	a := &migrate.Autodetector{Graph: g, Models: migrate.FromRegistry(reg), Apps: reg.Apps(), Questioner: q}
	changes, err := a.Changes(labels, *name)
	if err != nil {
		return err
	}
	if len(changes) == 0 {
		fmt.Fprintln(m.stdout, noChanges(labels))
		return nil
	}
	workDir, err := m.dir()
	if err != nil {
		return err
	}
	dirs := map[string]string{}
	imports := map[string]string{}
	for _, mig := range changes {
		dir, importPath, err := migrationsPackage(reg, workDir, mig.App())
		if err != nil {
			return err
		}
		if len(g.Nodes(mig.App())) == 0 {
			if err := checkNotImported(dir, importPath, mig.App()); err != nil {
				return err
			}
		}
		dirs[mig.App()], imports[mig.App()] = dir, importPath
		fmt.Fprintf(m.stdout, "Migrations for '%s':\n  %s\n", mig.App(), relative(workDir, filepath.Join(dir, mig.Name+".go")))
		for _, op := range mig.Operations {
			fmt.Fprintf(m.stdout, "    - %s\n", op.Describe())
		}
	}
	if *check {
		return exitStatus(1)
	}
	if *dryRun {
		return nil
	}
	for _, mig := range changes {
		_, created, err := migrate.WriteMigration(dirs[mig.App()], mig)
		if err != nil {
			return err
		}
		if created {
			fmt.Fprintf(m.stdout, "Created the migrations package %s. Add this import to manage.go, so migrate can find its migrations:\n\n\t_ %q\n\n",
				relative(workDir, dirs[mig.App()]), imports[mig.App()])
		}
	}
	return nil
}

func noChanges(labels []string) string {
	quoted := make([]string, len(labels))
	for i, l := range labels {
		quoted[i] = "'" + l + "'"
	}
	switch len(labels) {
	case 0:
		return "No changes detected"
	case 1:
		return "No changes detected in app " + quoted[0]
	default:
		return "No changes detected in apps " + strings.Join(quoted, ", ")
	}
}

func (m *manager) dir() (string, error) {
	if m.workDir != "" {
		return m.workDir, nil
	}
	return os.Getwd()
}

func relative(base, path string) string {
	if rel, err := filepath.Rel(base, path); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return path
}

// migrationsPackage finds the migrations package of app: a migrations
// directory beside the Go package of its first model.
func migrationsPackage(reg *schema.Registry, workDir, app string) (dir, importPath string, err error) {
	for _, mi := range reg.Models() {
		if mi.App == app {
			return migrate.MigrationsPackage(workDir, mi.Type.PkgPath())
		}
	}
	return "", "", fmt.Errorf("app %s has no models, so makemigrations can't tell where its migrations package belongs", app)
}

// checkNotImported reports migration files in dir that the program did not
// register, which happens when manage.go lacks the package's import.
func checkNotImported(dir, importPath, app string) error {
	files, err := filepath.Glob(filepath.Join(dir, "[0-9]*.go"))
	if err != nil {
		return err
	}
	if len(files) > 0 {
		return fmt.Errorf("%s holds migrations of app %s that this program does not know: add this import to manage.go and run makemigrations again:\n\n\t_ %q",
			dir, app, importPath)
	}
	return nil
}

// connect opens one connection to the database at DATABASE_URL. migrate
// holds an advisory lock for its whole run, which needs a single session.
func (m *manager) connect(ctx context.Context) (*pgx.Conn, error) {
	url := m.getenv(DatabaseURLEnv)
	if url == "" {
		return nil, fmt.Errorf("%s is not set: set it to your database's postgres:// URL", DatabaseURLEnv)
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("connecting to the database at %s: %w", DatabaseURLEnv, err)
	}
	return conn, nil
}

func closeConn(conn *pgx.Conn, err *error) {
	if closeErr := conn.Close(context.Background()); closeErr != nil {
		*err = errors.Join(*err, fmt.Errorf("closing the database connection: %w", closeErr))
	}
}

func (m *manager) migrate(ctx context.Context, args []string) (err error) {
	fs := m.newFlagSet("migrate")
	planOnly := fs.Bool("plan", false, "show the plan without applying it")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 2 {
		return usageError{"migrate takes at most an app and a migration name"}
	}
	var app, name string
	if len(pos) > 0 {
		app = pos[0]
		if err := checkLabels(registry.Load(), pos[:1]); err != nil {
			return err
		}
	}
	if len(pos) > 1 {
		name = pos[1]
	}
	g, err := m.migrations.Graph()
	if err != nil {
		return err
	}
	targets, err := migrate.Targets(g, app, name)
	if err != nil {
		return err
	}
	conn, err := m.connect(ctx)
	if err != nil {
		return err
	}
	defer closeConn(conn, &err)
	if !*planOnly {
		fmt.Fprintln(m.stdout, "Operations to perform:")
		switch {
		case app == "":
			fmt.Fprintf(m.stdout, "  Apply all migrations: %s\n", orNone(strings.Join(g.Apps(), ", ")))
		case name == migrate.Zero:
			fmt.Fprintf(m.stdout, "  Unapply all migrations: %s\n", app)
		case name != "":
			fmt.Fprintf(m.stdout, "  Target specific migration: %s, from %s\n", targets[0].Name, app)
		default:
			fmt.Fprintf(m.stdout, "  Apply all migrations: %s\n", app)
		}
	}
	e := &migrate.Executor{Graph: g, Out: m.stdout}
	return e.Migrate(ctx, conn, targets, *planOnly)
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func (m *manager) showmigrations(ctx context.Context, args []string) (err error) {
	labels, err := parseArgs(m.newFlagSet("showmigrations"), args)
	if err != nil {
		return err
	}
	reg := registry.Load()
	if err := checkLabels(reg, labels); err != nil {
		return err
	}
	g, err := m.migrations.Graph()
	if err != nil {
		return err
	}
	conn, err := m.connect(ctx)
	if err != nil {
		return err
	}
	defer closeConn(conn, &err)
	applied, err := migrate.Applied(ctx, conn)
	if err != nil {
		return err
	}
	apps := labels
	if len(apps) == 0 {
		apps = slices.Clone(reg.Apps())
		for _, a := range g.Apps() {
			if !slices.Contains(apps, a) {
				apps = append(apps, a)
			}
		}
		slices.Sort(apps)
	}
	for _, app := range apps {
		fmt.Fprintln(m.stdout, app)
		nodes := g.Nodes(app)
		if len(nodes) == 0 {
			fmt.Fprintln(m.stdout, " (no migrations)")
		}
		for _, d := range nodes {
			mark := " "
			if _, ok := applied[d]; ok {
				mark = "X"
			}
			fmt.Fprintf(m.stdout, " [%s] %s\n", mark, d.Name)
		}
	}
	return nil
}

func (m *manager) sqlmigrate(_ context.Context, args []string) error {
	fs := m.newFlagSet("sqlmigrate")
	backwards := fs.Bool("backwards", false, "print the SQL that rolls the migration back")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return usageError{"sqlmigrate takes an app and a migration name, such as: sqlmigrate catalog 0002"}
	}
	g, err := m.migrations.Graph()
	if err != nil {
		return err
	}
	d, err := g.Resolve(pos[0], pos[1])
	if err != nil {
		return err
	}
	deps := slices.DeleteFunc(g.ForwardsPlan(d), func(x migrate.Dep) bool { return x == d })
	before, err := g.State(deps)
	if err != nil {
		return err
	}
	mig := g.Migration(d)
	var plans []migrate.OperationPlan
	if *backwards {
		plans, err = mig.Backwards(before)
	} else {
		plans, _, err = mig.Forwards(before)
	}
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("BEGIN;\n")
	for _, p := range plans {
		desc := p.Operation.Describe()
		if *backwards {
			desc = "Undo " + desc
		}
		b.WriteString("--\n-- " + desc + "\n--\n")
		if len(p.Steps) == 0 {
			b.WriteString("-- (no-op)\n")
		}
		for _, s := range p.Steps {
			if s.Code != nil {
				b.WriteString("-- THIS OPERATION CANNOT BE WRITTEN AS SQL\n")
				continue
			}
			b.WriteString(s.SQL + ";\n")
		}
	}
	b.WriteString("COMMIT;\n")
	_, err = io.WriteString(m.stdout, b.String())
	return err
}
