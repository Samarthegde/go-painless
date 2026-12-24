package pgtest

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestMain(m *testing.M) { os.Exit(Main(m)) }

func TestURLGivesAFreshEmptyDatabase(t *testing.T) {
	dbURL := URL(t)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		t.Fatalf("connect to %s: %v", dbURL, err)
	}
	defer conn.Close(ctx)

	var name string
	var tables int
	err = conn.QueryRow(ctx, `SELECT current_database(),
		(SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public')`).Scan(&name, &tables)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(name, "painless_test_pgtest_") {
		t.Errorf("current_database() = %q, want a painless_test_pgtest_ database", name)
	}
	if tables != 0 {
		t.Errorf("fresh database has %d tables in public, want 0", tables)
	}
}

func TestURLIsTheSameDatabaseWithinAPackage(t *testing.T) {
	first := URL(t)
	if second := URL(t); second != first {
		t.Errorf("second URL() = %q, want the package's one database %q", second, first)
	}
}

func TestSkipMessage(t *testing.T) {
	noDocker := errors.New(`exec: "docker": executable file not found in $PATH`)
	tests := []struct {
		name      string
		envURL    string
		dockerErr error
		wantSkip  bool
	}{
		{"url set", "postgres://localhost/postgres", noDocker, false},
		{"docker works", "", nil, false},
		{"url set and docker works", "postgres://localhost/postgres", nil, false},
		{"neither", "", noDocker, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := skipMessage(tt.envURL, tt.dockerErr)
			if !tt.wantSkip {
				if msg != "" {
					t.Errorf("skipMessage() = %q, want no skip", msg)
				}
				return
			}
			for _, want := range []string{"skipped", EnvURL, "Docker", noDocker.Error()} {
				if !strings.Contains(msg, want) {
					t.Errorf("skipMessage() = %q, want it to mention %q", msg, want)
				}
			}
		})
	}
}

func TestDatabaseName(t *testing.T) {
	valid := regexp.MustCompile(`^painless_test_[a-z0-9_]+_[a-z0-9]{10}$`)
	tests := []struct{ binary, wantPrefix string }{
		{"pgtest.test", "painless_test_pgtest_"},
		{"go-painless.test", "painless_test_go_painless_"},
		{"Migrate.Test.test", "painless_test_migrate_test_"},
		{"a_very_long_package_name_indeed.test", "painless_test_a_very_long_package__"},
	}
	for _, tt := range tests {
		name := databaseName(tt.binary)
		if !strings.HasPrefix(name, tt.wantPrefix) {
			t.Errorf("databaseName(%q) = %q, want prefix %q", tt.binary, name, tt.wantPrefix)
		}
		if !valid.MatchString(name) || len(name) > 63 {
			t.Errorf("databaseName(%q) = %q, want lowercase letters, digits and _ within 63 characters", tt.binary, name)
		}
	}
	if a, b := databaseName("x.test"), databaseName("x.test"); a == b {
		t.Errorf("two calls both returned %q, want different names", a)
	}
}

func TestWithDatabase(t *testing.T) {
	got, err := withDatabase("postgres://u:p%40ss@db.local:6543/postgres?sslmode=disable", "painless_test_x")
	if err != nil {
		t.Fatal(err)
	}
	if want := "postgres://u:p%40ss@db.local:6543/painless_test_x?sslmode=disable"; got != want {
		t.Errorf("withDatabase() = %q, want %q", got, want)
	}

	got, err = withDatabase("postgresql://localhost", "d")
	if err != nil {
		t.Fatal(err)
	}
	if want := "postgresql://localhost/d"; got != want {
		t.Errorf("withDatabase() = %q, want %q", got, want)
	}

	for _, bad := range []string{"host=localhost dbname=postgres", "mysql://localhost/x", "postgres:///x", "://"} {
		if _, err := withDatabase(bad, "d"); err == nil || !strings.Contains(err.Error(), EnvURL) {
			t.Errorf("withDatabase(%q) error = %v, want one naming %s", bad, err, EnvURL)
		}
	}
}
