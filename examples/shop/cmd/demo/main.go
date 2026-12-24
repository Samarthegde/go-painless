// Command demo fills the example shop with a few products and runs the
// QuerySet API against them: filters, lookups, ordering, select_related,
// prefetch_related, get, bulk update, protected deletes and unique errors.
//
// Run migrate first, then:
//
//	DATABASE_URL=postgres://... go run ./examples/shop/cmd/demo
//
// It deletes the shop's rows before it starts, so it can run again and
// again.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	painless "github.com/Samarthegde/go-painless"

	"github.com/Samarthegde/go-painless/examples/shop/catalog"
)

func main() {
	if err := run(context.Background(), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "demo:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, out io.Writer) error {
	if err := painless.Setup(painless.App("catalog", catalog.Models()...)); err != nil {
		return err
	}
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return errors.New("set DATABASE_URL to the database you migrated, such as postgres://postgres:secret@localhost:5432/shop")
	}
	db, err := painless.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer db.Close()

	if err := reset(ctx, db); err != nil {
		return err
	}
	if err := painless.Atomic(ctx, db, func(tx painless.DB) error { return seed(ctx, tx) }); err != nil {
		return err
	}
	fmt.Fprintln(out, "Seeded 2 categories, 2 tags and 4 products.")
	for _, step := range []func(context.Context, painless.DB, io.Writer) error{
		cheapInStock, countWithoutOld, withCategories, withTags, getOne, bulkUpdate, protectedDelete, duplicateTitle,
	} {
		fmt.Fprintln(out)
		if err := step(ctx, db, out); err != nil {
			return err
		}
	}
	return nil
}

// reset deletes every row of the shop. Products go first, since categories
// with products are protected.
func reset(ctx context.Context, db painless.DB) error {
	if _, err := painless.Objects[catalog.Product](db).Delete(ctx); err != nil {
		return err
	}
	if _, err := painless.Objects[catalog.Category](db).Delete(ctx); err != nil {
		return err
	}
	_, err := painless.Objects[catalog.Tag](db).Delete(ctx)
	return err
}

// seed adds the demo's rows. It runs inside Atomic, so a failure leaves
// nothing half-written.
func seed(ctx context.Context, tx painless.DB) error {
	books := catalog.Category{Name: "Books"}
	if err := painless.Save(ctx, tx, &books); err != nil {
		return err
	}
	fiction := catalog.Category{Name: "Fiction", Parent: painless.ForeignKey[catalog.Category]{ID: books.ID}}
	if err := painless.Save(ctx, tx, &fiction); err != nil {
		return err
	}
	sale := catalog.Tag{Name: "sale"}
	if err := painless.Save(ctx, tx, &sale); err != nil {
		return err
	}
	fresh := catalog.Tag{Name: "new"}
	if err := painless.Save(ctx, tx, &fresh); err != nil {
		return err
	}

	note := "Some pages are missing."
	products := []struct {
		title    string
		price    float64
		category int64
		inStock  bool
		note     *string
		tags     []int64
	}{
		{"Learning Go", 35, books.ID, true, nil, []int64{fresh.ID}},
		{"The Hobbit", 12.5, fiction.ID, true, nil, []int64{sale.ID}},
		{"Dune", 9.99, fiction.ID, true, nil, []int64{sale.ID, fresh.ID}},
		{"Old Atlas", 5, books.ID, false, &note, nil},
	}
	for _, p := range products {
		product := painless.New[catalog.Product]() // InStock starts true, from default=true
		product.Title = p.title
		product.Price = p.price
		product.Category.ID = p.category
		product.InStock = p.inStock
		product.Note = p.note
		if err := painless.Save(ctx, tx, &product); err != nil {
			return err
		}
		if err := product.Tags.Set(ctx, tx, p.tags...); err != nil {
			return err
		}
	}
	return nil
}

func cheapInStock(ctx context.Context, db painless.DB, out io.Writer) error {
	fmt.Fprintln(out, `In stock under 20, cheapest first: Filter("price__lt", 20).Filter("in_stock", true).OrderBy("price")`)
	products, err := painless.Objects[catalog.Product](db).
		Filter("price__lt", 20).
		Filter("in_stock", true).
		OrderBy("price").
		All(ctx)
	if err != nil {
		return err
	}
	for _, p := range products {
		fmt.Fprintf(out, "  %s  %.2f\n", p.Title, p.Price)
	}
	return nil
}

func countWithoutOld(ctx context.Context, db painless.DB, out io.Writer) error {
	n, err := painless.Objects[catalog.Product](db).Exclude("title__icontains", "old").Count(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Products without \"old\" in the title: %d\n", n)
	return nil
}

func withCategories(ctx context.Context, db painless.DB, out io.Writer) error {
	fmt.Fprintln(out, `Fiction with its parent category, in one query: SelectRelated("category__parent")`)
	products, err := painless.Objects[catalog.Product](db).
		Filter("title__in", []string{"Dune", "The Hobbit"}).
		OrderBy("title").
		SelectRelated("category__parent").
		All(ctx)
	if err != nil {
		return err
	}
	for _, p := range products {
		category, ok := p.Category.Get()
		if !ok {
			return fmt.Errorf("the category of %s was not loaded", p.Title)
		}
		parent, ok := category.Parent.Get()
		if !ok {
			return fmt.Errorf("the parent of category %s was not loaded", category.Name)
		}
		fmt.Fprintf(out, "  %s: %s, in %s\n", p.Title, category.Name, parent.Name)
	}
	return nil
}

func withTags(ctx context.Context, db painless.DB, out io.Writer) error {
	fmt.Fprintln(out, `Every product with its tags, in two queries: PrefetchRelated("tags")`)
	products, err := painless.Objects[catalog.Product](db).OrderBy("title").PrefetchRelated("tags").All(ctx)
	if err != nil {
		return err
	}
	for _, p := range products {
		tags, ok := p.Tags.Objects()
		if !ok {
			return fmt.Errorf("the tags of %s were not loaded", p.Title)
		}
		names := make([]string, len(tags))
		for i, t := range tags {
			names[i] = t.Name
		}
		if len(names) == 0 {
			names = []string{"(none)"}
		}
		fmt.Fprintf(out, "  %s: %s\n", p.Title, strings.Join(names, ", "))
	}
	return nil
}

func getOne(ctx context.Context, db painless.DB, out io.Writer) error {
	products := painless.Objects[catalog.Product](db)
	dune, err := products.Get(ctx, "title", "Dune")
	if err != nil {
		return err
	}
	category, err := dune.Category.Fetch(ctx, db)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Get(ctx, \"title\", \"Dune\"): %s costs %.2f, in %s\n", dune.Title, dune.Price, category.Name)
	_, err = products.Get(ctx, "title", "Neuromancer")
	if !errors.Is(err, painless.ErrDoesNotExist) {
		return fmt.Errorf("getting a missing product returned %v, not ErrDoesNotExist", err)
	}
	fmt.Fprintln(out, "Get(ctx, \"title\", \"Neuromancer\"): ErrDoesNotExist")
	return nil
}

func bulkUpdate(ctx context.Context, db painless.DB, out io.Writer) error {
	n, err := painless.Objects[catalog.Product](db).Filter("price__lt", 10).Update(ctx, painless.Set{"in_stock": false})
	if err != nil {
		return err
	}
	inStock, err := painless.Objects[catalog.Product](db).Filter("in_stock", true).Count(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Marked %d products under 10 as sold out; %d still in stock\n", n, inStock)
	return nil
}

func protectedDelete(ctx context.Context, db painless.DB, out io.Writer) error {
	books, err := painless.Objects[catalog.Category](db).Get(ctx, "name", "Books")
	if err != nil {
		return err
	}
	err = painless.Delete(ctx, db, &books)
	if !errors.Is(err, painless.ErrProtected) {
		return fmt.Errorf("deleting a category with products returned %v, not ErrProtected", err)
	}
	fmt.Fprintln(out, "Deleting the Books category: ErrProtected, since products still use it")
	return nil
}

func duplicateTitle(ctx context.Context, db painless.DB, out io.Writer) error {
	books, err := painless.Objects[catalog.Category](db).Get(ctx, "name", "Books")
	if err != nil {
		return err
	}
	copied := painless.New[catalog.Product]()
	copied.Title = "Dune"
	copied.Category.ID = books.ID
	err = painless.Save(ctx, db, &copied)
	var integrity *painless.IntegrityError
	if !errors.As(err, &integrity) {
		return fmt.Errorf("saving a duplicate title returned %v, not an IntegrityError", err)
	}
	fmt.Fprintf(out, "Saving a second \"Dune\": IntegrityError on %s\n", strings.Join(integrity.Fields, ", "))
	return nil
}
