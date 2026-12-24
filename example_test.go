package painless_test

import (
	"context"
	"log"
	"os"

	painless "github.com/Samarthegde/go-painless"
)

// Order and Invoice are the models of the examples, in an app named shop.
type Order struct {
	painless.Model
	Number string `painless:"max_length=20,unique"`
}

type Invoice struct {
	painless.Model
	Order painless.ForeignKey[Order] `painless:"on_delete=cascade"`
}

// ExampleAtomic saves an order and its invoice in one transaction. The
// invoice is saved in a nested Atomic, which uses a savepoint, so failing to
// save it rolls back only the invoice, and the order is still committed.
func ExampleAtomic() {
	ctx := context.Background()
	if err := painless.Setup(painless.App("shop", Order{}, Invoice{})); err != nil {
		log.Fatal(err)
	}
	db, err := painless.Connect(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	err = painless.Atomic(ctx, db, func(tx painless.DB) error {
		order := painless.New[Order]()
		order.Number = "A-1001"
		if err := painless.Save(ctx, tx, &order); err != nil {
			return err
		}
		invoiceErr := painless.Atomic(ctx, tx, func(tx painless.DB) error {
			invoice := Invoice{Order: painless.ForeignKey[Order]{ID: order.ID}}
			return painless.Save(ctx, tx, &invoice)
		})
		if invoiceErr != nil {
			log.Printf("order %s saved without an invoice: %v", order.Number, invoiceErr)
		}
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
}
