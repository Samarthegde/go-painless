package migrate_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Samarthegde/go-painless/migrate"
)

func dep(app, name string) migrate.Dep { return migrate.Dep{App: app, Name: name} }

func mig(name string, deps ...migrate.Dep) migrate.Migration {
	return migrate.Migration{Name: name, Dependencies: deps}
}

// twoApps is catalog 0001 ← 0002 → blog 0001 ← blog 0002: catalog's second
// migration adds a foreign key into blog.
func twoApps(t *testing.T) *migrate.Graph {
	t.Helper()
	r := migrate.NewRegistry()
	r.Register("catalog", mig("0002_post", dep("catalog", "0001_initial"), dep("blog", "0001_initial")))
	r.Register("blog", mig("0002_more", dep("blog", "0001_initial")))
	r.Register("catalog", mig("0001_initial"))
	r.Register("blog", mig("0001_initial"))
	g, err := r.Graph()
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestGraphPlans(t *testing.T) {
	g := twoApps(t)
	check := func(what string, got, want []migrate.Dep) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", what, got, want)
		}
	}
	check("Order", g.Order(), []migrate.Dep{
		dep("blog", "0001_initial"), dep("blog", "0002_more"), dep("catalog", "0001_initial"), dep("catalog", "0002_post"),
	})
	check("ForwardsPlan(catalog.0002)", g.ForwardsPlan(dep("catalog", "0002_post")), []migrate.Dep{
		dep("blog", "0001_initial"), dep("catalog", "0001_initial"), dep("catalog", "0002_post"),
	})
	// catalog.0001 doesn't depend on blog, so rolling blog back leaves it.
	check("BackwardsPlan(blog.0001)", g.BackwardsPlan(dep("blog", "0001_initial")), []migrate.Dep{
		dep("catalog", "0002_post"), dep("blog", "0002_more"), dep("blog", "0001_initial"),
	})
	check("BackwardsPlan(catalog.0001)", g.BackwardsPlan(dep("catalog", "0001_initial")), []migrate.Dep{
		dep("catalog", "0002_post"), dep("catalog", "0001_initial"),
	})
	check("Nodes(catalog)", g.Nodes("catalog"), []migrate.Dep{dep("catalog", "0001_initial"), dep("catalog", "0002_post")})
	check("Leaves(blog)", g.Leaves("blog"), []migrate.Dep{dep("blog", "0002_more")})
	check("Children(blog.0001)", g.Children(dep("blog", "0001_initial")), []migrate.Dep{
		dep("blog", "0002_more"), dep("catalog", "0002_post"),
	})
	if got := g.Apps(); !reflect.DeepEqual(got, []string{"blog", "catalog"}) {
		t.Errorf("Apps = %v", got)
	}
	if err := g.CheckConflicts(); err != nil {
		t.Errorf("CheckConflicts = %v, want nil", err)
	}
	if m := g.Migration(dep("catalog", "0002_post")); m == nil || m.App() != "catalog" || m.Key() != dep("catalog", "0002_post") {
		t.Errorf("Migration(catalog.0002_post) = %+v", m)
	}
}

func TestGraphConflict(t *testing.T) {
	r := migrate.NewRegistry()
	r.Register("catalog", mig("0001_initial"))
	r.Register("catalog", mig("0002_a", dep("catalog", "0001_initial")))
	r.Register("catalog", mig("0003_b", dep("catalog", "0002_a")))
	r.Register("catalog", mig("0003_a", dep("catalog", "0002_a")))
	r.Register("blog", mig("0001_initial"))
	g, err := r.Graph()
	if err != nil {
		t.Fatal(err)
	}
	err = g.CheckConflicts()
	var conflict *migrate.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("CheckConflicts = %v, want a *ConflictError", err)
	}
	want := "Conflicting migrations detected; multiple leaf nodes in the migration graph: (0003_a, 0003_b in catalog)."
	if !strings.HasPrefix(err.Error(), want) {
		t.Errorf("error = %q\nwant it to start with %q", err, want)
	}
}

func TestGraphErrors(t *testing.T) {
	tests := []struct {
		name     string
		register func(r *migrate.Registry)
		want     string
	}{
		{
			name: "missing dependency",
			register: func(r *migrate.Registry) {
				r.Register("catalog", mig("0002_b", dep("catalog", "0001_x")))
			},
			want: "migration catalog.0002_b depends on catalog.0001_x, which does not exist",
		},
		{
			name: "cycle",
			register: func(r *migrate.Registry) {
				r.Register("catalog", mig("0001_a", dep("blog", "0001_a")))
				r.Register("blog", mig("0001_a", dep("catalog", "0001_a")))
			},
			want: "circular dependency between migrations: blog.0001_a -> catalog.0001_a -> blog.0001_a",
		},
		{
			name: "registered twice",
			register: func(r *migrate.Registry) {
				r.Register("catalog", mig("0001_initial"))
				r.Register("catalog", mig("0001_initial"))
			},
			want: "migration catalog.0001_initial is registered twice",
		},
		{
			name:     "no name",
			register: func(r *migrate.Registry) { r.Register("catalog", mig("")) },
			want:     "a migration of app catalog is registered without a Name",
		},
		{
			name:     "no app",
			register: func(r *migrate.Registry) { r.Register("", mig("0001_initial")) },
			want:     `migration "0001_initial" is registered without an app label`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := migrate.NewRegistry()
			tt.register(r)
			_, err := r.Graph()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v\nwant it to contain %q", err, tt.want)
			}
		})
	}
}

func TestResolve(t *testing.T) {
	r := migrate.NewRegistry()
	r.Register("catalog", mig("0001_initial"))
	r.Register("catalog", mig("0002_note", dep("catalog", "0001_initial")))
	r.Register("catalog", mig("0002", dep("catalog", "0002_note")))
	r.Register("catalog", mig("0010_x", dep("catalog", "0002")))
	g, err := r.Graph()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		app, name string
		want      migrate.Dep
		err       string
	}{
		{app: "catalog", name: "0001", want: dep("catalog", "0001_initial")},
		{app: "catalog", name: "0002", want: dep("catalog", "0002")},
		{app: "catalog", name: "0002_note", want: dep("catalog", "0002_note")},
		{app: "catalog", name: "00", err: "More than one migration matches '00' in app 'catalog'. Please be more specific."},
		{app: "catalog", name: "0009", err: "Cannot find a migration matching '0009' from app 'catalog'."},
		{app: "blog", name: "0001", err: "App 'blog' does not have migrations."},
	}
	for _, tt := range tests {
		got, err := g.Resolve(tt.app, tt.name)
		switch {
		case tt.err != "" && (err == nil || err.Error() != tt.err):
			t.Errorf("Resolve(%s, %s) error = %v, want %q", tt.app, tt.name, err, tt.err)
		case tt.err == "" && (err != nil || got != tt.want):
			t.Errorf("Resolve(%s, %s) = %v, %v; want %v", tt.app, tt.name, got, err, tt.want)
		}
	}
}

func TestGraphStateReplaysInDependencyOrder(t *testing.T) {
	r := migrate.NewRegistry()
	r.Register("shop", migrate.Migration{Name: "0001_initial", Operations: baseOps()})
	r.Register("shop", migrate.Migration{
		Name:         "0002_price",
		Dependencies: []migrate.Dep{dep("shop", "0001_initial")},
		Operations:   []migrate.Operation{migrate.AddField{Model: "Item", Field: migrate.Field{Name: "price", Type: migrate.Double}}},
	})
	g, err := r.Graph()
	if err != nil {
		t.Fatal(err)
	}
	// Given newest first, State still replays 0001 before 0002.
	s, err := g.State([]migrate.Dep{dep("shop", "0002_price"), dep("shop", "0001_initial")})
	if err != nil {
		t.Fatal(err)
	}
	if s.Model("shop", "Item").Field("price") == nil {
		t.Error("price missing after replaying both migrations")
	}
	s, err = g.State([]migrate.Dep{dep("shop", "0001_initial")})
	if err != nil {
		t.Fatal(err)
	}
	if s.Model("shop", "Item").Field("price") != nil {
		t.Error("price present before 0002 is applied")
	}
	if _, err := g.State([]migrate.Dep{dep("shop", "0003_nope")}); err == nil ||
		err.Error() != "migration shop.0003_nope does not exist" {
		t.Errorf("unknown migration: error = %v", err)
	}
}
