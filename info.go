package painless

import "github.com/Samarthegde/go-painless/schema"

// ModelInfo is everything go-painless knows about a registered model: its
// app, table, fields, ordering and unique_together sets, like Django's
// Model._meta. Treat it as read-only: it is shared by every query.
type ModelInfo = schema.ModelInfo

// Field describes one model field: its name, column, type and the options
// from its painless tag (max_length, null, blank, unique, default,
// verbose_name, ...), like a field of Django's Model._meta.
type Field = schema.Field

// Info returns what go-painless knows about model T, which must be
// registered with Setup, like Django's Product._meta. Packages built on the
// ORM, such as rest, read a model's fields and their rules from it.
//
//	info, err := painless.Info[catalog.Product]()
//	title := info.Field("title") // title.MaxLength == 200
func Info[T any]() (*ModelInfo, error) {
	return model[T]()
}
