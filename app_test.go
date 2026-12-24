package painless

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Samarthegde/go-painless/schema"
)

type Author struct {
	Model
	Name string `painless:"max_length=100"`
}

type Book struct {
	Model
	Title  string             `painless:"max_length=200,unique"`
	Author ForeignKey[Author] `painless:"on_delete=cascade"`
	Fans   ManyToMany[Author]
}

func (Book) Meta() Meta {
	return Meta{Ordering: []string{"title"}, Indexes: []Index{{Fields: []string{"author", "-title"}}}}
}

type Typo struct {
	Model
	Title string `painless:"max_lenght=20"`
}

func TestSetupRegistersModels(t *testing.T) {
	t.Cleanup(func() { registry.Store(nil) })
	if err := Setup(App("library", Author{}, Book{})); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	m, ok := registry.Load().Model(reflect.TypeFor[Book]())
	if !ok {
		t.Fatal("Book is not registered after Setup")
	}
	if m.Table != "library_book" || m.Field("author").Column != "author_id" || m.Field("fans").JoinTable != "library_book_fans" {
		t.Errorf("Book = table %s, author column %s, fans table %s; want library_book, author_id, library_book_fans",
			m.Table, m.Field("author").Column, m.Field("fans").JoinTable)
	}
}

func TestSetupReportsEveryProblemAndRegistersNothing(t *testing.T) {
	t.Cleanup(func() { registry.Store(nil) })
	if err := Setup(App("library", Author{})); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	before := registry.Load()

	err := Setup(App("library", Author{}, Typo{}, Book{}), App("shop", Author{}))
	var ce *schema.CheckError
	if !errors.As(err, &ce) {
		t.Fatalf("Setup error = %v, want a *schema.CheckError", err)
	}
	msg := err.Error()
	for _, want := range []string{
		`library.Typo.title: unknown tag option "max_lenght"`,
		"library.Typo.title: string fields need max_length or text",
		"shop.Author: duplicate table",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("Setup error is missing %q:\n%s", want, msg)
		}
	}
	if registry.Load() != before {
		t.Error("a failed Setup replaced the registered models")
	}
}

func TestRelationTypesNameTheirTarget(t *testing.T) {
	if got := (ForeignKey[Author]{}).ForeignKeyTarget(); got != reflect.TypeFor[Author]() {
		t.Errorf("ForeignKey[Author] target = %v", got)
	}
	if got := (ManyToMany[Book]{}).ManyToManyTarget(); got != reflect.TypeFor[Book]() {
		t.Errorf("ManyToMany[Book] target = %v", got)
	}
}
