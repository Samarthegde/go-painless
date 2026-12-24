package migrate

import (
	"fmt"
	"sync"
)

// Registry collects migrations as their files' init functions register them.
type Registry struct {
	mu         sync.Mutex
	migrations []*Migration
	seen       map[Dep]bool
	problems   []string
}

var defaultRegistry = NewRegistry()

// NewRegistry returns an empty registry. Programs use the default one, which
// Register fills; tests make their own.
func NewRegistry() *Registry { return &Registry{seen: map[Dep]bool{}} }

// DefaultRegistry returns the registry Register adds to.
func DefaultRegistry() *Registry { return defaultRegistry }

// Register adds a migration of app to the default registry. Generated
// migration files call it from init, so importing an app's migrations
// package registers them all.
func Register(app string, m Migration) { defaultRegistry.Register(app, m) }

// Register adds a migration of app. A problem such as a duplicate name is
// reported by Graph, since init functions can't return errors.
func (r *Registry) Register(app string, m Migration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m.app = app
	key := m.Key()
	switch {
	case app == "":
		r.problems = append(r.problems, fmt.Sprintf("migration %q is registered without an app label", m.Name))
	case m.Name == "":
		r.problems = append(r.problems, fmt.Sprintf("a migration of app %s is registered without a Name", app))
	case r.seen[key]:
		r.problems = append(r.problems, fmt.Sprintf("migration %s is registered twice", key))
	default:
		r.seen[key] = true
		r.migrations = append(r.migrations, &m)
	}
}

// Graph checks the registered migrations and returns their dependency graph.
// It reports registration problems, dependencies on migrations that don't
// exist, and circular dependencies. Conflicts (two leaf migrations in one
// app) are not an error here: see Graph.CheckConflicts.
func (r *Registry) Graph() (*Graph, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return newGraph(r.migrations, r.problems)
}
