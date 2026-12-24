package migrate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
)

// Zero as a target's migration name means before the app's first migration:
// migrate catalog zero rolls back all of catalog's migrations.
const Zero = "zero"

// lockKey identifies migrate's advisory lock (the bytes of "painless"), so
// two migrate runs against one database take turns.
const lockKey int64 = 0x7061696e6c657373

// Targets returns the targets for migrate's arguments: every app's latest
// migrations when app is empty, app's latest when name is empty, the app's
// zero target for "zero", and otherwise the migration name resolves to, such
// as 0002 for 0002_product_note.
func Targets(g *Graph, app, name string) ([]Dep, error) {
	if app == "" {
		var targets []Dep
		for _, a := range g.Apps() {
			targets = append(targets, g.Leaves(a)...)
		}
		return targets, nil
	}
	if len(g.Nodes(app)) == 0 {
		return nil, fmt.Errorf("App '%s' does not have migrations.", app)
	}
	switch name {
	case "":
		return g.Leaves(app), nil
	case Zero:
		return []Dep{{App: app, Name: Zero}}, nil
	}
	d, err := g.Resolve(app, name)
	if err != nil {
		return nil, err
	}
	return []Dep{d}, nil
}

// PlanItem is one migration to apply, or to roll back when Backwards is set.
type PlanItem struct {
	Migration *Migration
	Backwards bool
}

// Executor applies and rolls back the migrations of a graph.
type Executor struct {
	Graph *Graph
	Out   io.Writer // progress, as in "  Applying catalog.0001_initial... OK"
}

// Plan returns what reaching the targets takes, given the applied
// migrations. A target not yet applied is migrated forwards to, with
// everything it depends on. An applied target means rolling back every later
// migration of its app, and everything depending on those. A Zero target
// rolls back all of its app's migrations.
func (e *Executor) Plan(applied map[Dep]bool, targets []Dep) ([]PlanItem, error) {
	var plan []PlanItem
	seen := map[Dep]bool{}
	add := func(deps []Dep, backwards bool) {
		for _, d := range deps {
			if applied[d] == backwards && !seen[d] {
				seen[d] = true
				plan = append(plan, PlanItem{Migration: e.Graph.Migration(d), Backwards: backwards})
			}
		}
	}
	for _, t := range targets {
		switch {
		case t.Name == Zero:
			add(e.Graph.BackwardsPlan(e.Graph.Nodes(t.App)...), true)
		case e.Graph.Migration(t) == nil:
			return nil, fmt.Errorf("migration %s does not exist", t)
		case applied[t]:
			var later []Dep
			for _, c := range e.Graph.Children(t) {
				if c.App == t.App {
					later = append(later, c)
				}
			}
			add(e.Graph.BackwardsPlan(later...), true)
		default:
			add(e.Graph.ForwardsPlan(t), false)
		}
	}
	if slices.ContainsFunc(plan, func(p PlanItem) bool { return p.Backwards != plan[0].Backwards }) {
		return nil, errors.New("migration plans with both forwards and backwards migrations are not supported; " +
			"migrate one app at a time")
	}
	return plan, nil
}

// Migrate brings the database to the targets (see Targets and Plan). It
// holds an advisory lock while it works, so a second migrate waits and then
// finds nothing left to do. Each migration runs in its own transaction,
// together with its record in painless_migrations, so a failing migration
// leaves no trace. Rollbacks are checked for irreversible operations before
// anything runs. With planOnly it prints the plan and changes nothing.
func (e *Executor) Migrate(ctx context.Context, conn Conn, targets []Dep, planOnly bool) (err error) {
	if err := e.Graph.CheckConflicts(); err != nil {
		return err
	}
	if err := e.lock(ctx, conn); err != nil {
		return err
	}
	defer func() {
		if _, unlockErr := conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", lockKey); unlockErr != nil {
			err = errors.Join(err, fmt.Errorf("releasing the migration lock: %w", unlockErr))
		}
	}()

	applied, err := e.applied(ctx, conn)
	if err != nil {
		return err
	}
	plan, err := e.Plan(applied, targets)
	if err != nil {
		return err
	}
	if planOnly {
		e.printPlan(plan)
		return nil
	}
	steps, err := e.prepare(plan, applied)
	if err != nil {
		return err
	}
	if err := ensureMigrationsTable(ctx, conn); err != nil {
		return err
	}
	fmt.Fprintln(e.Out, "Running migrations:")
	if len(plan) == 0 {
		fmt.Fprintln(e.Out, "  No migrations to apply.")
	}
	for i, item := range plan {
		if err := e.run(ctx, conn, item, steps[i]); err != nil {
			return err
		}
	}
	return nil
}

// lock takes the advisory lock, saying so when another migrate holds it.
func (e *Executor) lock(ctx context.Context, conn Conn) error {
	var got bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", lockKey).Scan(&got); err != nil {
		return fmt.Errorf("taking the migration lock: %w", err)
	}
	if got {
		return nil
	}
	fmt.Fprintln(e.Out, "Waiting for another migrate to finish...")
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", lockKey); err != nil {
		return fmt.Errorf("taking the migration lock: %w", err)
	}
	return nil
}

// applied reads the applied migrations the graph knows, and checks that
// none was applied before one it depends on. Records of migrations whose
// files are gone are ignored, as in Django.
func (e *Executor) applied(ctx context.Context, conn Conn) (map[Dep]bool, error) {
	recorded, err := Applied(ctx, conn)
	if err != nil {
		return nil, err
	}
	applied := map[Dep]bool{}
	for d := range recorded {
		if e.Graph.Migration(d) != nil {
			applied[d] = true
		}
	}
	for _, d := range e.Graph.Order() {
		if !applied[d] {
			continue
		}
		for _, dep := range e.Graph.Migration(d).Dependencies {
			if !applied[dep] {
				return nil, fmt.Errorf("inconsistent migration history: %s is applied before its dependency %s", d, dep)
			}
		}
	}
	return applied, nil
}

// prepare works out every step of the plan before anything runs, so an
// irreversible operation or a broken migration stops the run untouched.
func (e *Executor) prepare(plan []PlanItem, applied map[Dep]bool) ([][]OperationPlan, error) {
	current := maps.Clone(applied)
	state, err := e.Graph.State(slices.Collect(maps.Keys(current)))
	if err != nil {
		return nil, err
	}
	steps := make([][]OperationPlan, len(plan))
	for i, item := range plan {
		m := item.Migration
		if item.Backwards {
			delete(current, m.Key())
			before, err := e.Graph.State(slices.Collect(maps.Keys(current)))
			if err != nil {
				return nil, err
			}
			if steps[i], err = m.Backwards(before); err != nil {
				return nil, err
			}
			continue
		}
		if steps[i], state, err = m.Forwards(state); err != nil {
			return nil, err
		}
		current[m.Key()] = true
	}
	return steps, nil
}

// run applies or rolls back one migration in a transaction of its own, with
// its record in painless_migrations.
func (e *Executor) run(ctx context.Context, conn Conn, item PlanItem, ops []OperationPlan) error {
	key := item.Migration.Key()
	verb := "Applying"
	if item.Backwards {
		verb = "Unapplying"
	}
	fmt.Fprintf(e.Out, "  %s %s...", verb, key)
	if err := runInTransaction(ctx, conn, item, ops); err != nil {
		fmt.Fprintln(e.Out, " FAILED")
		return fmt.Errorf("%s %s: %w", verb, key, err)
	}
	fmt.Fprintln(e.Out, " OK")
	return nil
}

func runInTransaction(ctx context.Context, conn Conn, item PlanItem, ops []OperationPlan) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	fail := func(err error) error {
		return errors.Join(err, tx.Rollback(context.WithoutCancel(ctx)))
	}
	for _, op := range ops {
		for _, step := range op.Steps {
			if step.Code != nil {
				err = step.Code(ctx, tx)
			} else {
				_, err = tx.Exec(ctx, step.SQL)
			}
			if err != nil {
				return fail(fmt.Errorf("%s: %w", op.Operation.Describe(), err))
			}
		}
	}
	if item.Backwards {
		err = recordUnapplied(ctx, tx, item.Migration.Key())
	} else {
		err = recordApplied(ctx, tx, item.Migration.Key())
	}
	if err != nil {
		return fail(err)
	}
	return tx.Commit(ctx)
}

// printPlan prints what a run would do, as migrate --plan shows it.
func (e *Executor) printPlan(plan []PlanItem) {
	fmt.Fprintln(e.Out, "Planned operations:")
	if len(plan) == 0 {
		fmt.Fprintln(e.Out, "  No planned migration operations.")
	}
	for _, item := range plan {
		fmt.Fprintln(e.Out, item.Migration.Key())
		ops := item.Migration.Operations
		if item.Backwards {
			ops = slices.Clone(ops)
			slices.Reverse(ops)
		}
		for _, op := range ops {
			if item.Backwards {
				fmt.Fprintln(e.Out, "    Undo "+op.Describe())
			} else {
				fmt.Fprintln(e.Out, "    "+op.Describe())
			}
		}
	}
}
