// Package painless is a Django-style ORM for Go on Postgres.
//
// Models are Go structs that embed painless.Model and describe their fields
// with one `painless` struct tag using Django's option names (max_length,
// unique, db_index, default, auto_now_add, on_delete, ...). Tables and
// columns follow Django's naming, so a Django developer recognises the
// database: catalog_product, category_id, catalog_product_tags.
//
// Schema changes reach the database through Django-style migrations in the
// migrate package, driven by a project's own manage.go (see Manage).
package painless
