// Package migrate holds go-painless's migrations: the operations generated
// migration files are made of, the dependency graph between migrations, the
// model state rebuilt by replaying them, and the Postgres SQL each operation
// runs forwards and backwards.
//
// A migration file registers itself from init, like this:
//
//	func init() {
//	    migrate.Register("catalog", migrate.Migration{
//	        Name:         "0002_product_note",
//	        Dependencies: []migrate.Dep{{App: "catalog", Name: "0001_initial"}},
//	        Operations: []migrate.Operation{
//	            migrate.AddField{Model: "Product", Field: migrate.Field{Name: "note", Type: migrate.Text, Null: true}},
//	        },
//	    })
//	}
package migrate

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/jackc/pgx/v5"
)

// Migration is one numbered set of changes to an app's models.
type Migration struct {
	Name         string // such as 0002_product_note; unique within its app
	Dependencies []Dep  // migrations that must be applied first
	Operations   []Operation
	app          string // set by Register
}

// Dep names a migration: an app label and a migration name.
type Dep struct {
	App  string
	Name string
}

func (d Dep) String() string { return d.App + "." + d.Name }

// App is the label of the app the migration belongs to.
func (m *Migration) App() string { return m.app }

// Key names the migration as dependencies name it.
func (m *Migration) Key() Dep { return Dep{App: m.app, Name: m.Name} }

// Step is one thing a migration runs: a SQL statement, or the Go function of
// a RunGo operation, which runs inside the migration's transaction.
type Step struct {
	SQL  string
	Code func(ctx context.Context, tx pgx.Tx) error
}

// OperationPlan is what one operation runs in one direction.
type OperationPlan struct {
	Operation Operation
	Steps     []Step
}

// IrreversibleError says a rollback can't pass an operation that has no
// reverse, such as RunSQL without ReverseSQL.
type IrreversibleError struct {
	Migration string // such as catalog.0003_backfill
	Operation string // such as RunSQL
}

func (e *IrreversibleError) Error() string {
	return fmt.Sprintf("Operation %s in %s is not reversible", e.Operation, e.Migration)
}

// apply makes every operation's change to s, which may be partly changed on
// error.
func (m *Migration) apply(s *State) error {
	for i, op := range m.Operations {
		if err := op.apply(m.app, s); err != nil {
			return m.opError(i, op, err)
		}
	}
	return nil
}

func (m *Migration) opError(i int, op Operation, err error) error {
	return fmt.Errorf("%s: operation %d (%s): %w", m.Key(), i+1, op.Describe(), err)
}

// Forwards returns what applying the migration runs on a database whose
// models stand as in before, and the state afterwards. before is not changed.
func (m *Migration) Forwards(before *State) ([]OperationPlan, *State, error) {
	s := before.Clone()
	plans := make([]OperationPlan, 0, len(m.Operations))
	for i, op := range m.Operations {
		prev := s.Clone()
		if err := op.apply(m.app, s); err != nil {
			return nil, nil, m.opError(i, op, err)
		}
		steps, err := op.forwards(change{app: m.app, before: prev, after: s})
		if err != nil {
			return nil, nil, m.opError(i, op, err)
		}
		plans = append(plans, OperationPlan{Operation: op, Steps: steps})
	}
	return plans, s, nil
}

// Backwards returns what rolling the migration back runs, given the state
// before it was applied: each operation's reverse, last operation first. It
// returns an *IrreversibleError when an operation has no reverse.
func (m *Migration) Backwards(before *State) ([]OperationPlan, error) {
	states := []*State{before.Clone()}
	for i, op := range m.Operations {
		next := states[i].Clone()
		if err := op.apply(m.app, next); err != nil {
			return nil, m.opError(i, op, err)
		}
		states = append(states, next)
	}
	plans := make([]OperationPlan, 0, len(m.Operations))
	for i := len(m.Operations) - 1; i >= 0; i-- {
		op := m.Operations[i]
		steps, err := op.backwards(change{app: m.app, before: states[i], after: states[i+1]})
		if errors.Is(err, errIrreversible) {
			return nil, &IrreversibleError{Migration: m.Key().String(), Operation: reflect.TypeOf(op).Name()}
		}
		if err != nil {
			return nil, m.opError(i, op, err)
		}
		plans = append(plans, OperationPlan{Operation: op, Steps: steps})
	}
	return plans, nil
}
