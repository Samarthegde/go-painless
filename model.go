package painless

import (
	"reflect"

	"github.com/Samarthegde/go-painless/schema"
)

// Model is embedded in every model and gives it Django's automatic primary
// key, an id bigserial column:
//
//	type Tag struct {
//	    painless.Model
//	    Name string `painless:"max_length=50,unique"`
//	}
type Model = schema.Model

// Meta holds a model's table name, default ordering, indexes and
// unique_together. Return it from a Meta() method on the model.
type Meta = schema.Meta

// Index is an extra index over one or more fields, listed in Meta.Indexes.
type Index = schema.Index

// ForeignKey is a many-to-one relation to model T, stored in a <name>_id
// column. ID holds the related row's id; with the null option, 0 means NULL.
// The related object itself is loaded only when asked: by SelectRelated on
// the query, or by Fetch.
//
//	Category painless.ForeignKey[Category] `painless:"on_delete=protect"`
type ForeignKey[T any] struct {
	ID  int64
	obj *T // the related object, once SelectRelated or Fetch loaded it
}

// ForeignKeyTarget returns the type of T. The schema package uses it to
// recognise ForeignKey fields.
func (ForeignKey[T]) ForeignKeyTarget() reflect.Type { return reflect.TypeFor[T]() }

// ManyToMany is a many-to-many relation to model T, stored in a join table
// named <table>_<field>, such as catalog_product_tags. Its methods need the
// object that holds it to have been read from or saved to the database.
//
//	Tags painless.ManyToMany[Tag]
type ManyToMany[T any] struct {
	link       *manyToManyLink // set when the owner is read or saved
	ids        []int64         // sorted
	idsLoaded  bool
	objs       []T
	objsLoaded bool
}

// manyToManyLink ties a ManyToMany to its owner's row and field.
type manyToManyLink struct {
	ownerID int64
	field   *schema.Field
}

// ManyToManyTarget returns the type of T. The schema package uses it to
// recognise ManyToMany fields.
func (ManyToMany[T]) ManyToManyTarget() reflect.Type { return reflect.TypeFor[T]() }
