package painless

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// newProduct returns a product in category, ready to save.
func newProduct(title, label string, category int64) Product {
	p := New[Product]()
	p.Title, p.Label, p.Category.ID = title, label, category
	return p
}

func TestAtomicCommitsAndRollsBack(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()

	err := Atomic(ctx, db, func(tx DB) error {
		p := newProduct("Kept", "k", d.lamps)
		if err := Save(ctx, tx, &p); err != nil {
			return err
		}
		// Queries inside the transaction see its changes.
		n, err := Objects[Product](tx).Filter("title", "Kept").Count(ctx)
		if err != nil || n != 1 {
			t.Errorf("inside the transaction Count = %d, %v; want 1", n, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	errBoom := errors.New("boom")
	err = Atomic(ctx, db, func(tx DB) error {
		p := newProduct("Dropped", "x", d.lamps)
		if err := Save(ctx, tx, &p); err != nil {
			return err
		}
		if _, err := Objects[Product](tx).Filter("title", "Stool").Delete(ctx); err != nil {
			return err
		}
		return errBoom
	})
	if err != errBoom {
		t.Errorf("Atomic error = %v, want fn's error itself", err)
	}
	got := sortedTitles(t, Objects[Product](db).Filter("title__in", []string{"Kept", "Dropped", "Stool"}))
	if want := []string{"Kept", "Stool"}; !slices.Equal(got, want) {
		t.Errorf("after a commit and a rollback: %q, want %q", got, want)
	}
}

func TestNestedAtomicUsesASavepoint(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()

	err := Atomic(ctx, db, func(tx DB) error {
		outer := newProduct("Outer", "o", d.lamps)
		if err := Save(ctx, tx, &outer); err != nil {
			return err
		}
		innerErr := Atomic(ctx, tx, func(tx DB) error {
			inner := newProduct("Inner", "i", d.lamps)
			if err := Save(ctx, tx, &inner); err != nil {
				return err
			}
			// A duplicate title fails the inner part, as a real error would.
			dup := newProduct("Outer", "d", d.chairs)
			return Save(ctx, tx, &dup)
		})
		if !isIntegrityError(innerErr, "title") {
			t.Errorf("inner Atomic error = %v, want the duplicate title", innerErr)
		}
		// After the inner rollback the outer transaction carries on.
		after := newProduct("After", "a2", d.chairs)
		return Save(ctx, tx, &after)
	})
	if err != nil {
		t.Fatal(err)
	}
	got := sortedTitles(t, Objects[Product](db).Filter("title__in", []string{"Outer", "Inner", "After"}))
	if want := []string{"After", "Outer"}; !slices.Equal(got, want) {
		t.Errorf("after a failed nested Atomic: %q, want %q", got, want)
	}
}

func TestAtomicRollsBackOnPanic(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()

	func() {
		defer func() {
			if r := recover(); r != "boom" {
				t.Errorf("recovered %v, want the panic to go on as \"boom\"", r)
			}
		}()
		err := Atomic(ctx, db, func(tx DB) error {
			p := newProduct("Panicked", "p", d.lamps)
			if err := Save(ctx, tx, &p); err != nil {
				t.Fatal(err)
			}
			panic("boom")
		})
		t.Errorf("Atomic returned %v instead of letting the panic go on", err)
	}()
	if n, err := Objects[Product](db).Filter("title", "Panicked").Count(ctx); err != nil || n != 0 {
		t.Errorf("after a panic Count = %d, %v; want 0", n, err)
	}
	// The pool is still usable: the connection was returned after rollback.
	if n, err := Objects[Product](db).Count(ctx); err != nil || n != 5 {
		t.Errorf("Count = %d, %v; want 5", n, err)
	}
}

var errRollback = errors.New("rollback failed")

// failingRollbackDB is a DB whose transactions can't be rolled back. It
// implements only Begin, and its transaction only Rollback: Atomic calls
// nothing else when fn fails, and any other call panics.
type failingRollbackDB struct{ DB }

func (failingRollbackDB) Begin(context.Context) (pgx.Tx, error) { return failingRollbackTx{}, nil }

type failingRollbackTx struct{ pgx.Tx }

func (failingRollbackTx) Rollback(context.Context) error { return errRollback }

// TestAtomicReportsAFailedRollback checks that when the rollback after a
// failed fn also fails, Atomic returns both errors, and that a panic still
// goes on as it was.
func TestAtomicReportsAFailedRollback(t *testing.T) {
	ctx := context.Background()
	errBoom := errors.New("boom")
	err := Atomic(ctx, failingRollbackDB{}, func(DB) error { return errBoom })
	if !errors.Is(err, errBoom) || !errors.Is(err, errRollback) {
		t.Errorf("Atomic error = %v, want both fn's error and the rollback's", err)
	}

	func() {
		defer func() {
			if r := recover(); r != "boom" {
				t.Errorf("recovered %v, want the panic to go on as \"boom\"", r)
			}
		}()
		err := Atomic(ctx, failingRollbackDB{}, func(DB) error { panic("boom") })
		t.Errorf("Atomic returned %v instead of letting the panic go on", err)
	}()
}
