package painless

import (
	"context"
	"errors"
)

// Atomic runs fn in a transaction and commits it when fn returns nil, like
// Django's transaction.atomic. When fn returns an error, the transaction is
// rolled back and the error returned. When fn panics, it is rolled back and
// the panic goes on. Run every query inside fn on tx, the DB it is given.
//
// Inside fn, a nested Atomic(ctx, tx, ...) uses a savepoint, so its failure
// rolls back only its own changes, as the example shows.
func Atomic(ctx context.Context, db DB, fn func(tx DB) error) (err error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		// Roll back when fn returned an error or panicked. A panic goes on
		// after this, as it was, with no recover; the returned error, and a
		// rollback failure in it, only reach the caller when fn returned.
		if committed {
			return
		}
		if rbErr := tx.Rollback(context.WithoutCancel(ctx)); rbErr != nil {
			err = errors.Join(err, rbErr)
		}
	}()
	if err := fn(tx); err != nil {
		return err
	}
	committed = true
	return translateError(tx.Commit(ctx))
}
