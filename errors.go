package painless

import (
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Samarthegde/go-painless/schema"
)

// ErrDoesNotExist is returned when Get or First finds no row, like Django's
// Model.DoesNotExist.
var ErrDoesNotExist = errors.New("painless: object does not exist")

// ErrMultipleObjectsReturned is returned when Get finds more than one row,
// like Django's MultipleObjectsReturned.
var ErrMultipleObjectsReturned = errors.New("painless: get() returned more than one object")

// ErrProtected is returned when a delete is refused because other rows
// still point to the row through a protect (or restrict) foreign key, like
// Django's ProtectedError. Test for it with errors.Is.
var ErrProtected = errors.New("painless: cannot delete: other rows still refer to it")

// Postgres error codes (SQLSTATE) mapped to painless errors.
const (
	codeNotNullViolation    = "23502"
	codeForeignKeyViolation = "23503"
	codeUniqueViolation     = "23505"
	codeCheckViolation      = "23514"
	codeRestrictViolation   = "23001"
)

// IntegrityError is returned when the database refuses a write because it
// breaks a constraint: a unique field or unique_together set, a foreign key
// to a missing row, or a missing required value.
type IntegrityError struct {
	Table      string
	Fields     []string // the model fields the constraint covers, such as ["title"]
	Constraint string   // the constraint's name in the database
	Err        *pgconn.PgError
}

func (e *IntegrityError) Error() string {
	what := map[string]string{
		codeUniqueViolation:     "unique constraint",
		codeForeignKeyViolation: "foreign key constraint",
		codeNotNullViolation:    "not-null constraint",
		codeCheckViolation:      "check constraint",
	}[e.Err.Code]
	return fmt.Sprintf("painless: %s on %s(%s) failed: %s", what, e.Table, strings.Join(e.Fields, ", "), e.Err.Detail)
}

func (e *IntegrityError) Unwrap() error { return e.Err }

// translateError turns Postgres constraint errors into painless errors:
// IntegrityError, or ErrProtected for a delete refused by ON DELETE
// RESTRICT. Other errors are returned unchanged.
func translateError(err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}
	switch pgErr.Code {
	case codeRestrictViolation:
		// Postgres 18 reports a delete refused by ON DELETE RESTRICT this way.
		return fmt.Errorf("%w: %w", ErrProtected, pgErr)
	case codeUniqueViolation, codeForeignKeyViolation, codeNotNullViolation, codeCheckViolation:
		return newIntegrityError(pgErr)
	default:
		return err
	}
}

// translateDeleteError is translateError for the error of a DELETE. There a
// foreign key violation can only mean other rows still point to a deleted
// row through ON DELETE NO ACTION (do_nothing), so it is ErrProtected. The
// statement tells this apart from writing a reference to a missing row, which
// has the same code, without reading the server's message.
func translateDeleteError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == codeForeignKeyViolation {
		return fmt.Errorf("%w: %w", ErrProtected, pgErr)
	}
	return translateError(err)
}

func newIntegrityError(pgErr *pgconn.PgError) *IntegrityError {
	columns := constraintColumns(pgErr.TableName, pgErr.ConstraintName)
	if len(columns) == 0 {
		// A constraint migrations did not name, such as one made by hand:
		// read the columns from the detail, which is in English unless the
		// server's lc_messages says otherwise.
		columns = keyColumns(pgErr.Detail)
	}
	if len(columns) == 0 && pgErr.ColumnName != "" {
		columns = []string{pgErr.ColumnName}
	}
	return &IntegrityError{
		Table:      pgErr.TableName,
		Fields:     fieldNames(pgErr.TableName, columns),
		Constraint: pgErr.ConstraintName,
		Err:        pgErr,
	}
}

// constraintColumns finds the columns of the unique or foreign key constraint
// named constraint on table, by working out the names migrations give the
// registered models' constraints (schema.UniqueName and the others). Unlike
// the error's detail, the name does not depend on the language of the
// server's messages. It returns nil for a name it does not know.
func constraintColumns(table, constraint string) []string {
	r := registry.Load()
	if r == nil || constraint == "" {
		return nil
	}
	for _, m := range r.Models() {
		for _, f := range m.Fields {
			switch {
			case f.Type == schema.TypeManyToMany && f.JoinTable == table:
				pair := []string{f.JoinFromColumn, f.JoinToColumn}
				if schema.UniqueTogetherName(table, pair) == constraint {
					return pair
				}
				for _, c := range pair {
					if schema.ForeignKeyName(table, c) == constraint {
						return []string{c}
					}
				}
			case m.Table == table && f.HasColumn():
				if schema.UniqueName(table, f.Column) == constraint || schema.ForeignKeyName(table, f.Column) == constraint {
					return []string{f.Column}
				}
			}
		}
		if m.Table != table {
			continue
		}
		for _, group := range m.UniqueTogether {
			columns := make([]string, len(group))
			for i, name := range group {
				columns[i] = m.Field(name).Column
			}
			if schema.UniqueTogetherName(table, columns) == constraint {
				return columns
			}
		}
	}
	return nil
}

// keyColumns reads the columns from a constraint error's detail, such as
// `Key (category_id, title)=(1, Lamp) already exists.`
func keyColumns(detail string) []string {
	rest, ok := strings.CutPrefix(detail, "Key (")
	if !ok {
		return nil
	}
	list, _, ok := strings.Cut(rest, ")=(")
	if !ok {
		return nil
	}
	columns := strings.Split(list, ", ")
	for i, c := range columns {
		columns[i] = strings.Trim(c, `"`)
	}
	return columns
}

// fieldNames maps a table's columns to the registered model's field names,
// so category_id becomes category. Columns of unknown tables, such as join
// tables, keep their column names.
func fieldNames(table string, columns []string) []string {
	r := registry.Load()
	if r == nil {
		return columns
	}
	names := make([]string, len(columns))
	copy(names, columns)
	for _, m := range r.Models() {
		if m.Table != table {
			continue
		}
		for i, c := range columns {
			for _, f := range m.Fields {
				if f.HasColumn() && f.Column == c {
					names[i] = f.Name
				}
			}
		}
	}
	return names
}
