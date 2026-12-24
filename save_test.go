package painless

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNewFillsDefaults(t *testing.T) {
	t.Cleanup(func() { registry.Store(nil) })
	if err := Setup(catalogApp()); err != nil {
		t.Fatal(err)
	}
	p := New[Product]()
	if !p.InStock || p.Stock != 1 || p.Label != "new" || p.Price != 0 || p.ID != 0 || p.Note != nil || p.Title != "" {
		t.Errorf("New[Product]() = %+v, want in_stock true, stock 1, label \"new\" and the rest zero", p)
	}
	defer func() {
		if r := recover(); r == nil || !strings.Contains(r.(string), "painless.New: painless.Author is not a registered model") {
			t.Errorf("New of an unregistered model: recovered %v", r)
		}
	}()
	New[Author]()
}

func TestSaveInsertsAndUpdates(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()

	p := New[Product]()
	p.Title, p.Price, p.Category.ID = "Lamp", 12.5, d.lamps
	start := time.Now()
	if err := Save(ctx, db, &p); err != nil {
		t.Fatal(err)
	}
	if p.ID == 0 {
		t.Fatal("Save did not set the ID")
	}
	if p.CreatedAt.Before(start.Add(-time.Second)) || !p.UpdatedAt.Equal(p.CreatedAt) || p.CreatedAt.Location() != time.UTC {
		t.Errorf("after insert created_at %v, updated_at %v; want both now, equal, in UTC", p.CreatedAt, p.UpdatedAt)
	}
	got, err := Objects[Product](db).Get(ctx, "id", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, p) {
		t.Errorf("read back %+v\nsaved     %+v", got, p)
	}

	// Saving again updates the row; of the timestamps only updated_at moves.
	created := p.CreatedAt
	time.Sleep(2 * time.Millisecond)
	p.Price = 15
	if err := Save(ctx, db, &p); err != nil {
		t.Fatal(err)
	}
	got, err = Objects[Product](db).Get(ctx, "id", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Price != 15 || !got.CreatedAt.Equal(created) || !got.UpdatedAt.After(created) {
		t.Errorf("after update price %v, created_at %v (was %v), updated_at %v", got.Price, got.CreatedAt, created, got.UpdatedAt)
	}
	if n, err := Objects[Product](db).Count(ctx); err != nil || n != 6 {
		t.Errorf("Count = %d, %v; want 6 (the update added no row)", n, err)
	}
}

func TestSaveStoresFieldsAsTheyAre(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()

	off := New[Product]()
	off.Title, off.InStock, off.Category.ID = "Off", false, d.lamps
	literal := Product{Title: "Literal", Category: ForeignKey[Category]{ID: d.chairs}}
	for _, p := range []*Product{&off, &literal} {
		if err := Save(ctx, db, p); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Objects[Product](db).Get(ctx, "title", "Off")
	if err != nil || got.InStock {
		t.Errorf("explicit in_stock false saved as %v (%v); want false", got.InStock, err)
	}
	got, err = Objects[Product](db).Get(ctx, "title", "Literal")
	if err != nil || got.InStock || got.Stock != 0 || got.Label != "" {
		t.Errorf("struct literal saved as in_stock %v, stock %d, label %q (%v); want no defaults", got.InStock, got.Stock, got.Label, err)
	}

	// A nullable foreign key stores 0 as NULL and an id as itself.
	child := Category{Name: "Desk lamps", Parent: ForeignKey[Category]{ID: d.lamps}}
	orphan := Category{Name: "Misc"}
	for _, c := range []*Category{&child, &orphan} {
		if err := Save(ctx, db, c); err != nil {
			t.Fatal(err)
		}
	}
	got2, err := Objects[Category](db).Filter("parent__isnull", true).Filter("name", "Misc").Count(ctx)
	if err != nil || got2 != 1 {
		t.Errorf("parent 0 saved as NULL: count %d, %v", got2, err)
	}
	if c, err := Objects[Category](db).Get(ctx, "parent", d.lamps, "name", "Desk lamps"); err != nil || c.ID != child.ID {
		t.Errorf("parent id saved: %+v, %v", c, err)
	}
}

func TestSaveIntegrityErrors(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()

	dup := New[Product]()
	dup.Title, dup.Label, dup.Category.ID = "Stool", "z", d.lamps
	err := Save(ctx, db, &dup)
	if !isIntegrityError(err, "title") {
		t.Errorf("duplicate title: %v, want an *IntegrityError with Fields [title]", err)
	}
	together := New[Product]()
	together.Title, together.Label, together.Category.ID = "Another", "a", d.lamps
	if err := Save(ctx, db, &together); !isIntegrityError(err, "category", "label") {
		t.Errorf("duplicate (category, label): %v, want an *IntegrityError with Fields [category label]", err)
	}
	missing := New[Product]()
	missing.Title, missing.Category.ID = "Orphan", 999999
	if err := Save(ctx, db, &missing); !isIntegrityError(err, "category") {
		t.Errorf("foreign key to a missing row: %v, want an *IntegrityError with Fields [category]", err)
	}
	if dup.ID != 0 || together.ID != 0 {
		t.Error("a failed insert set the ID")
	}
}

func TestDelete(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()

	p, err := Objects[Product](db).Get(ctx, "title", "Stool")
	if err != nil {
		t.Fatal(err)
	}
	deleted := p
	if err := Delete(ctx, db, &deleted); err != nil {
		t.Fatal(err)
	}
	if deleted.ID != 0 {
		t.Errorf("after Delete ID = %d, want 0", deleted.ID)
	}
	if _, err := Objects[Product](db).Get(ctx, "title", "Stool"); !errors.Is(err, ErrDoesNotExist) {
		t.Errorf("Get after Delete: %v, want ErrDoesNotExist", err)
	}

	// p still has the deleted row's ID.
	if err := Save(ctx, db, &p); !errors.Is(err, ErrDoesNotExist) {
		t.Errorf("Save of a deleted object: %v, want ErrDoesNotExist", err)
	}
	if err := Delete(ctx, db, &p); !errors.Is(err, ErrDoesNotExist) {
		t.Errorf("Delete of a deleted object: %v, want ErrDoesNotExist", err)
	}
	if err := Delete(ctx, db, &deleted); err == nil || !strings.Contains(err.Error(), "has no ID") {
		t.Errorf("Delete without an ID: %v", err)
	}
	lamps := Category{Model: Model{ID: d.lamps}}
	if err := Delete(ctx, db, &lamps); !errors.Is(err, ErrProtected) || lamps.ID != d.lamps {
		t.Errorf("Delete of a protected category: %v, ID %d; want ErrProtected and the ID kept", err, lamps.ID)
	}
}

// TestSaveModelWithOnlyAnID saves a model that has no column but id: the
// insert uses the defaults, and an update only checks the row still exists.
func TestSaveModelWithOnlyAnID(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	var b Bundle
	if err := Save(ctx, db, &b); err != nil || b.ID == 0 {
		t.Fatalf("insert: %v, ID %d; want a new ID", err, b.ID)
	}
	if err := Save(ctx, db, &b); err != nil {
		t.Fatalf("update: %v", err)
	}
	tag := Tag{Name: "red"}
	if err := Save(ctx, db, &tag); err != nil {
		t.Fatal(err)
	}
	if err := b.Tags.Set(ctx, db, tag.ID); err != nil {
		t.Fatalf("Set on a saved bundle: %v", err)
	}
	stale := b
	if err := Delete(ctx, db, &b); err != nil {
		t.Fatal(err)
	}
	if err := Save(ctx, db, &stale); !errors.Is(err, ErrDoesNotExist) {
		t.Errorf("Save of a deleted bundle: %v, want ErrDoesNotExist", err)
	}
}
