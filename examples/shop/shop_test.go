package shop_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Samarthegde/go-painless/internal/pgtest"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

// repoRoot is the module root, where the README's commands run.
const repoRoot = "../.."

// wantDemo is what cmd/demo prints after the seed data, written by hand from
// the rows it saves.
const wantDemo = `Seeded 2 categories, 2 tags and 4 products.

In stock under 20, cheapest first: Filter("price__lt", 20).Filter("in_stock", true).OrderBy("price")
  Dune  9.99
  The Hobbit  12.50

Products without "old" in the title: 3

Fiction with its parent category, in one query: SelectRelated("category__parent")
  Dune: Fiction, in Books
  The Hobbit: Fiction, in Books

Every product with its tags, in two queries: PrefetchRelated("tags")
  Dune: sale, new
  Learning Go: new
  Old Atlas: (none)
  The Hobbit: sale

Get(ctx, "title", "Dune"): Dune costs 9.99, in Fiction
Get(ctx, "title", "Neuromancer"): ErrDoesNotExist

Marked 2 products under 10 as sold out; 2 still in stock

Deleting the Books category: ErrProtected, since products still use it

Saving a second "Dune": IntegrityError on title
`

// TestShop follows the README: it builds the example's manage.go and demo,
// checks the committed migrations match the models, migrates a fresh
// database, and runs the demo twice, since it must work again on a
// database it has already filled.
func TestShop(t *testing.T) {
	dbURL := pgtest.URL(t)
	bin := t.TempDir()
	manage := filepath.Join(bin, "manage")
	demo := filepath.Join(bin, "demo")
	run(t, nil, "go", "build", "-o", manage, "./examples/shop/cmd/manage")
	run(t, nil, "go", "build", "-o", demo, "./examples/shop/cmd/demo")

	if out := run(t, nil, manage, "makemigrations", "--check"); out != "No changes detected\n" {
		t.Errorf("makemigrations --check printed %q, want \"No changes detected\\n\"", out)
	}

	env := []string{"DATABASE_URL=" + dbURL}
	wantMigrate := "Operations to perform:\n  Apply all migrations: catalog\nRunning migrations:\n" +
		"  Applying catalog.0001_initial... OK\n"
	if out := run(t, env, manage, "migrate"); out != wantMigrate {
		t.Errorf("migrate printed:\n%s\nwant:\n%s", out, wantMigrate)
	}
	if out := run(t, env, manage, "showmigrations"); out != "catalog\n [X] 0001_initial\n" {
		t.Errorf("showmigrations printed %q, want \"catalog\\n [X] 0001_initial\\n\"", out)
	}

	for i := range 2 {
		if out := run(t, env, demo); out != wantDemo {
			t.Errorf("demo run %d printed:\n%s\nwant:\n%s", i+1, out, wantDemo)
		}
	}
}

// run runs a command in the module root with env added to the environment,
// and returns its standard output. It fails the test if the command fails.
func run(t *testing.T, env []string, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Fatalf("%s %s: %v\nstdout:\n%s\nstderr:\n%s", filepath.Base(name), strings.Join(args, " "), err, stdout.String(), stderr.String())
		}
		t.Fatal(err)
	}
	return stdout.String()
}
