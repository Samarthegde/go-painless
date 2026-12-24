package migrate

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Graph is the registered migrations and the dependencies between them.
type Graph struct {
	nodes    map[Dep]*Migration
	parents  map[Dep][]Dep // sorted
	children map[Dep][]Dep // sorted
	order    []Dep         // every migration, each after its dependencies
	position map[Dep]int   // index in order
}

func compareDeps(a, b Dep) int {
	return cmp.Or(cmp.Compare(a.App, b.App), cmp.Compare(a.Name, b.Name))
}

func newGraph(migrations []*Migration, problems []string) (*Graph, error) {
	g := &Graph{
		nodes:    map[Dep]*Migration{},
		parents:  map[Dep][]Dep{},
		children: map[Dep][]Dep{},
		position: map[Dep]int{},
	}
	for _, m := range migrations {
		g.nodes[m.Key()] = m
	}
	for _, m := range migrations {
		key := m.Key()
		for _, d := range m.Dependencies {
			if g.nodes[d] == nil {
				problems = append(problems, fmt.Sprintf("migration %s depends on %s, which does not exist", key, d))
				continue
			}
			if !slices.Contains(g.parents[key], d) {
				g.parents[key] = append(g.parents[key], d)
				g.children[d] = append(g.children[d], key)
			}
		}
	}
	for _, deps := range g.parents {
		slices.SortFunc(deps, compareDeps)
	}
	for _, deps := range g.children {
		slices.SortFunc(deps, compareDeps)
	}
	if len(problems) == 0 {
		if err := g.sort(); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if len(problems) > 0 {
		return nil, errors.New("invalid migrations:\n  " + strings.Join(problems, "\n  "))
	}
	return g, nil
}

// sort fills order with every migration after its dependencies. Ties are
// broken by app and name, so the order is the same on every run.
func (g *Graph) sort() error {
	const (
		visiting = 1
		done     = 2
	)
	mark := map[Dep]int{}
	var path []Dep
	var visit func(d Dep) error
	visit = func(d Dep) error {
		switch mark[d] {
		case done:
			return nil
		case visiting:
			start := slices.Index(path, d)
			cycle := make([]string, 0, len(path)-start+1)
			for _, p := range append(path[start:], d) {
				cycle = append(cycle, p.String())
			}
			return fmt.Errorf("circular dependency between migrations: %s", strings.Join(cycle, " -> "))
		}
		mark[d] = visiting
		path = append(path, d)
		for _, p := range g.parents[d] {
			if err := visit(p); err != nil {
				return err
			}
		}
		path = path[:len(path)-1]
		mark[d] = done
		g.position[d] = len(g.order)
		g.order = append(g.order, d)
		return nil
	}
	keys := make([]Dep, 0, len(g.nodes))
	for k := range g.nodes {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, compareDeps)
	for _, k := range keys {
		if err := visit(k); err != nil {
			return err
		}
	}
	return nil
}

// Migration returns the migration with this key, or nil.
func (g *Graph) Migration(d Dep) *Migration { return g.nodes[d] }

// Order returns every migration, each after its dependencies.
func (g *Graph) Order() []Dep { return slices.Clone(g.order) }

// Apps returns the labels of apps with migrations, sorted.
func (g *Graph) Apps() []string {
	var apps []string
	for _, d := range g.order {
		if !slices.Contains(apps, d.App) {
			apps = append(apps, d.App)
		}
	}
	slices.Sort(apps)
	return apps
}

// Nodes returns app's migrations, each after its dependencies.
func (g *Graph) Nodes(app string) []Dep {
	var nodes []Dep
	for _, d := range g.order {
		if d.App == app {
			nodes = append(nodes, d)
		}
	}
	return nodes
}

// Children returns the migrations that depend directly on d, sorted.
func (g *Graph) Children(d Dep) []Dep { return slices.Clone(g.children[d]) }

// Leaves returns app's latest migrations: those no other migration of the
// same app depends on. More than one means a conflict.
func (g *Graph) Leaves(app string) []Dep {
	var leaves []Dep
	for _, d := range g.Nodes(app) {
		if !slices.ContainsFunc(g.children[d], func(c Dep) bool { return c.App == app }) {
			leaves = append(leaves, d)
		}
	}
	slices.SortFunc(leaves, compareDeps)
	return leaves
}

// ConflictError reports apps with more than one leaf migration, as happens
// when two branches each add a migration.
type ConflictError struct {
	Leaves map[string][]string // migration names by app
}

func (e *ConflictError) Error() string {
	apps := make([]string, 0, len(e.Leaves))
	for app := range e.Leaves {
		apps = append(apps, app)
	}
	slices.Sort(apps)
	parts := make([]string, len(apps))
	for i, app := range apps {
		parts[i] = fmt.Sprintf("(%s in %s)", strings.Join(e.Leaves[app], ", "), app)
	}
	return "Conflicting migrations detected; multiple leaf nodes in the migration graph: " +
		strings.Join(parts, ", ") + ".\nTo fix it, make one of them depend on the other and renumber it."
}

// CheckConflicts returns a *ConflictError if any app has more than one leaf
// migration, and nil otherwise.
func (g *Graph) CheckConflicts() error {
	leaves := map[string][]string{}
	for _, app := range g.Apps() {
		if ls := g.Leaves(app); len(ls) > 1 {
			for _, l := range ls {
				leaves[app] = append(leaves[app], l.Name)
			}
		}
	}
	if len(leaves) > 0 {
		return &ConflictError{Leaves: leaves}
	}
	return nil
}

// ForwardsPlan returns the targets and every migration they depend on,
// directly or not, each after its dependencies.
func (g *Graph) ForwardsPlan(targets ...Dep) []Dep {
	return g.inOrder(g.closure(targets, g.parents), false)
}

// BackwardsPlan returns the targets and every migration depending on them,
// directly or not, each before its dependencies: the order to roll them back.
func (g *Graph) BackwardsPlan(targets ...Dep) []Dep {
	return g.inOrder(g.closure(targets, g.children), true)
}

// closure returns the known targets and everything reachable from them
// through edges.
func (g *Graph) closure(targets []Dep, edges map[Dep][]Dep) map[Dep]bool {
	seen := map[Dep]bool{}
	stack := slices.Clone(targets)
	for len(stack) > 0 {
		d := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[d] || g.nodes[d] == nil {
			continue
		}
		seen[d] = true
		stack = append(stack, edges[d]...)
	}
	return seen
}

func (g *Graph) inOrder(set map[Dep]bool, reverse bool) []Dep {
	var plan []Dep
	for _, d := range g.order {
		if set[d] {
			plan = append(plan, d)
		}
	}
	if reverse {
		slices.Reverse(plan)
	}
	return plan
}

// State returns the models as they stand once the given migrations are
// applied. They are replayed in dependency order, whatever order they are
// given in.
func (g *Graph) State(applied []Dep) (*State, error) {
	set := map[Dep]bool{}
	for _, d := range applied {
		if g.nodes[d] == nil {
			return nil, fmt.Errorf("migration %s does not exist", d)
		}
		set[d] = true
	}
	s := NewState()
	for _, d := range g.inOrder(set, false) {
		if err := g.nodes[d].apply(s); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Resolve finds app's migration named name, or the only one whose name starts
// with it, so "0002" finds 0002_product_note.
func (g *Graph) Resolve(app, name string) (Dep, error) {
	nodes := g.Nodes(app)
	if len(nodes) == 0 {
		return Dep{}, fmt.Errorf("App '%s' does not have migrations.", app)
	}
	var matches []Dep
	for _, d := range nodes {
		if d.Name == name {
			return d, nil
		}
		if strings.HasPrefix(d.Name, name) {
			matches = append(matches, d)
		}
	}
	switch len(matches) {
	case 0:
		return Dep{}, fmt.Errorf("Cannot find a migration matching '%s' from app '%s'.", name, app)
	case 1:
		return matches[0], nil
	default:
		return Dep{}, fmt.Errorf("More than one migration matches '%s' in app '%s'. Please be more specific.", name, app)
	}
}
