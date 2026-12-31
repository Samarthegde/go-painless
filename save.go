package painless

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/Samarthegde/go-painless/schema"
)

// New returns a new T with every tag default filled in, as Django's
// Product() does:
//
//	p := painless.New[catalog.Product]() // p.InStock is true for default=true
//
// A struct literal gets no defaults, since Go can't tell a field left unset
// from one set to its zero value. New panics if T is not registered with
// Setup, which is a mistake in the program, not a runtime condition.
func New[T any]() T {
	m, err := model[T]()
	if err != nil {
		panic("painless.New: " + strings.TrimPrefix(err.Error(), "painless: "))
	}
	var v T
	rv := reflect.ValueOf(&v).Elem()
	for _, f := range m.Fields {
		if f.Default == nil {
			continue
		}
		fv := rv.FieldByIndex(f.Index)
		if fv.Kind() == reflect.Pointer {
			fv.Set(reflect.New(fv.Type().Elem()))
			fv = fv.Elem()
		}
		fv.Set(reflect.ValueOf(f.Default).Convert(fv.Type()))
	}
	return v
}

// now is the time auto_now and auto_now_add fields get: UTC, to the
// microsecond Postgres keeps, so the struct holds what reading it back
// gives.
func now() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }

// Save writes obj to its table: an INSERT when its ID is 0, which then sets
// the ID, or else an UPDATE of every field. auto_now fields are set to the
// current time on every save, and auto_now_add fields on insert. Other fields
// are saved as they are; New fills in tag defaults. Updating a row that no
// longer exists returns an error wrapping ErrDoesNotExist, and a broken
// constraint an *IntegrityError.
func Save[T any](ctx context.Context, db DB, obj *T) error {
	m, err := model[T]()
	if err != nil {
		return err
	}
	v := reflect.ValueOf(obj).Elem()
	id := v.FieldByIndex(m.Field("id").Index)
	insert := id.Int() == 0
	t := now()
	b := &builder{}
	var columns, params []string
	for _, f := range columnFields(m) {
		if f.PrimaryKey {
			continue
		}
		fv := v.FieldByIndex(f.Index)
		if f.AutoNow || f.AutoNowAdd && insert {
			setTime(f, fv, t)
		}
		stored := storedValue(f, fv)
		if d, ok := stored.(Date); ok && !d.IsValid() {
			return fmt.Errorf("painless: %s.%s is %s, which is not a valid date; set it, or make the field a *painless.Date to store NULL", m.Label(), f.Name, d)
		}
		columns = append(columns, quote(f.Column))
		params = append(params, b.arg(stored))
	}
	if insert {
		values := " (" + strings.Join(columns, ", ") + ") VALUES (" + strings.Join(params, ", ") + ")"
		if len(columns) == 0 {
			// A model whose only column is id, such as one holding just a
			// ManyToMany.
			values = " DEFAULT VALUES"
		}
		sql := "INSERT INTO " + quote(m.Table) + values + " RETURNING " + quote("id")
		var newID int64
		if err := db.QueryRow(ctx, sql, b.args...).Scan(&newID); err != nil {
			return translateError(err)
		}
		id.SetInt(newID)
		bindManyToMany(m, v)
		return nil
	}
	found, err := update(ctx, db, m, columns, params, b, id.Int())
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("painless: saving %s with id %d: %w", m.Label(), id.Int(), doesNotExist(m))
	}
	bindManyToMany(m, v)
	return nil
}

// update writes params to columns in the row of m's table with the given id,
// whose parameters b holds, and reports whether the row exists. With no
// columns to write it only checks that, as Django does.
func update(ctx context.Context, db DB, m *schema.ModelInfo, columns, params []string, b *builder, id int64) (bool, error) {
	where := " WHERE " + quote("id") + " = " + b.arg(id)
	if len(columns) == 0 {
		var found bool
		sql := "SELECT EXISTS (SELECT 1 FROM " + quote(m.Table) + where + ")"
		if err := db.QueryRow(ctx, sql, b.args...).Scan(&found); err != nil {
			return false, translateError(err)
		}
		return found, nil
	}
	assignments := make([]string, len(columns))
	for i := range columns {
		assignments[i] = columns[i] + " = " + params[i]
	}
	tag, err := db.Exec(ctx, "UPDATE "+quote(m.Table)+" SET "+strings.Join(assignments, ", ")+where, b.args...)
	if err != nil {
		return false, translateError(err)
	}
	return tag.RowsAffected() > 0, nil
}

// setTime sets an auto_now or auto_now_add field to t, or to t's date for a
// Date field.
func setTime(f *schema.Field, fv reflect.Value, t time.Time) {
	v := reflect.ValueOf(t)
	if f.Type == schema.TypeDate {
		v = reflect.ValueOf(DateOf(t))
	}
	if fv.Kind() == reflect.Pointer {
		p := reflect.New(v.Type())
		p.Elem().Set(v)
		fv.Set(p)
		return
	}
	fv.Set(v)
}

// storedValue is what field f, held in fv, is written to its column as: a
// plain string, int64, float64, bool, UTC time or Date, or nil for NULL. A
// ForeignKey writes its ID, with 0 meaning NULL when the key is nullable.
func storedValue(f *schema.Field, fv reflect.Value) any {
	if f.Type == schema.TypeForeignKey {
		id := fv.FieldByName("ID").Int()
		if id == 0 && f.Null {
			return nil
		}
		return id
	}
	if fv.Kind() == reflect.Pointer {
		if fv.IsNil() {
			return nil
		}
		fv = fv.Elem()
	}
	switch fv.Kind() {
	case reflect.String:
		return fv.String()
	case reflect.Int, reflect.Int16, reflect.Int32, reflect.Int64:
		return fv.Int()
	case reflect.Float32, reflect.Float64:
		return fv.Float()
	case reflect.Bool:
		return fv.Bool()
	}
	if t, ok := fv.Interface().(time.Time); ok {
		return t.UTC()
	}
	return fv.Interface()
}

// Delete deletes obj's row and sets its ID to 0. It returns an error
// wrapping ErrDoesNotExist when the row is already gone, one wrapping
// ErrProtected when other rows still point to it through a protect or
// restrict foreign key, and an error when obj has no ID.
func Delete[T any](ctx context.Context, db DB, obj *T) error {
	m, err := model[T]()
	if err != nil {
		return err
	}
	id := reflect.ValueOf(obj).Elem().FieldByIndex(m.Field("id").Index)
	if id.Int() == 0 {
		return fmt.Errorf("painless: can't delete a %s that has no ID, since it was never saved", m.Label())
	}
	tag, err := db.Exec(ctx, "DELETE FROM "+quote(m.Table)+" WHERE "+quote("id")+" = $1", id.Int())
	if err != nil {
		return translateDeleteError(err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("painless: deleting %s with id %d: %w", m.Label(), id.Int(), doesNotExist(m))
	}
	id.SetInt(0)
	bindManyToMany(m, reflect.ValueOf(obj).Elem())
	return nil
}
