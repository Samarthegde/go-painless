package painless

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Samarthegde/go-painless/schema"
)

type Shelf struct {
	Model
	Name string `painless:"max_length=50,unique"`
}

type Box struct {
	Model
	Label string            `painless:"max_length=50"`
	Code  string            `painless:"max_length=10,unique"`
	Shelf ForeignKey[Shelf] `painless:"on_delete=protect"`
}

func (Box) Meta() Meta { return Meta{UniqueTogether: [][]string{{"shelf", "label"}}} }

// errorTables creates the tables for Shelf and Box by hand, as the
// migrations would, and inserts one shelf with one box.
func errorTables(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := connect(t)
	ctx := context.Background()
	_, err := pool.Exec(ctx, `
		DROP TABLE IF EXISTS errtest_label, errtest_box, errtest_shelf;
		CREATE TABLE errtest_shelf (id bigserial PRIMARY KEY, name varchar(50) NOT NULL UNIQUE);
		CREATE TABLE errtest_box (
			id bigserial PRIMARY KEY,
			label varchar(50) NOT NULL,
			code varchar(10) NOT NULL UNIQUE,
			shelf_id bigint NOT NULL REFERENCES errtest_shelf (id) ON DELETE RESTRICT,
			CONSTRAINT errtest_box_shelf_id_label_uniq UNIQUE (shelf_id, label)
		);
		INSERT INTO errtest_shelf (id, name) VALUES (1, 'top');
		INSERT INTO errtest_box (label, code, shelf_id) VALUES ('tools', 'A1', 1);`)
	if err != nil {
		t.Fatal(err)
	}
	return pool
}

func setupErrtest(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { registry.Store(nil) })
	if err := Setup(App("errtest", Shelf{}, Box{})); err != nil {
		t.Fatal(err)
	}
}

func execErr(t *testing.T, db DB, sql string) error {
	t.Helper()
	_, err := db.Exec(context.Background(), sql)
	if err == nil {
		t.Fatalf("%s succeeded, want a database error", sql)
	}
	return translateError(err)
}

func wantIntegrity(t *testing.T, err error, code, table string, fields ...string) *IntegrityError {
	t.Helper()
	var ie *IntegrityError
	if !errors.As(err, &ie) {
		t.Fatalf("error = %v (%T), want *IntegrityError", err, err)
	}
	if ie.Err.Code != code || ie.Table != table || !reflect.DeepEqual(ie.Fields, fields) {
		t.Errorf("IntegrityError = code %s table %s fields %v, want %s %s %v", ie.Err.Code, ie.Table, ie.Fields, code, table, fields)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Error("IntegrityError does not unwrap to the *pgconn.PgError")
	}
	return ie
}

func TestUniqueViolationNamesTheField(t *testing.T) {
	setupErrtest(t)
	pool := errorTables(t)
	err := execErr(t, pool, "INSERT INTO errtest_box (label, code, shelf_id) VALUES ('paint', 'A1', 1)")
	ie := wantIntegrity(t, err, "23505", "errtest_box", "code")
	if ie.Constraint != "errtest_box_code_key" {
		t.Errorf("Constraint = %q, want errtest_box_code_key", ie.Constraint)
	}
	if msg := ie.Error(); !strings.Contains(msg, "unique constraint on errtest_box(code)") || !strings.Contains(msg, "already exists") {
		t.Errorf("Error() = %q, want it to name the unique constraint, field and detail", msg)
	}
}

func TestUniqueTogetherViolationNamesBothFields(t *testing.T) {
	setupErrtest(t)
	pool := errorTables(t)
	err := execErr(t, pool, "INSERT INTO errtest_box (label, code, shelf_id) VALUES ('tools', 'B2', 1)")
	ie := wantIntegrity(t, err, "23505", "errtest_box", "shelf", "label")
	if ie.Constraint != "errtest_box_shelf_id_label_uniq" {
		t.Errorf("Constraint = %q", ie.Constraint)
	}
}

func TestWithoutRegisteredModelsFieldsAreColumns(t *testing.T) {
	pool := errorTables(t)
	err := execErr(t, pool, "INSERT INTO errtest_box (label, code, shelf_id) VALUES ('tools', 'B2', 1)")
	wantIntegrity(t, err, "23505", "errtest_box", "shelf_id", "label")
}

func TestForeignKeyToAMissingRowIsAnIntegrityError(t *testing.T) {
	setupErrtest(t)
	pool := errorTables(t)
	err := execErr(t, pool, "INSERT INTO errtest_box (label, code, shelf_id) VALUES ('x', 'C3', 999)")
	wantIntegrity(t, err, "23503", "errtest_box", "shelf")
	if errors.Is(err, ErrProtected) {
		t.Error("a write to a missing row is reported as ErrProtected")
	}
}

func TestNotNullViolationNamesTheField(t *testing.T) {
	setupErrtest(t)
	pool := errorTables(t)
	err := execErr(t, pool, "INSERT INTO errtest_box (label, code, shelf_id) VALUES (NULL, 'D4', 1)")
	wantIntegrity(t, err, "23502", "errtest_box", "label")
}

// Postgres reports a refused delete as 23001 under ON DELETE RESTRICT
// (protect, restrict) and as 23503 under NO ACTION (do_nothing). Both are
// ErrProtected.
func TestDeletingAReferencedRowIsErrProtected(t *testing.T) {
	setupErrtest(t)
	pool := errorTables(t)
	if _, err := pool.Exec(context.Background(), `
		CREATE TABLE errtest_label (id bigserial PRIMARY KEY, shelf_id bigint NOT NULL REFERENCES errtest_shelf (id));
		INSERT INTO errtest_shelf (id, name) VALUES (2, 'bottom');
		INSERT INTO errtest_label (shelf_id) VALUES (2);`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DROP TABLE errtest_label"); err != nil {
			t.Error(err)
		}
	})
	tests := []struct{ sql, code string }{
		{"DELETE FROM errtest_shelf WHERE id = 1", "23001"},
		{"DELETE FROM errtest_shelf WHERE id = 2", "23503"},
	}
	for _, tt := range tests {
		_, err := pool.Exec(context.Background(), tt.sql)
		if err == nil {
			t.Fatalf("%s succeeded, want a database error", tt.sql)
		}
		err = translateDeleteError(err)
		if !errors.Is(err, ErrProtected) {
			t.Errorf("%s: error = %v, want ErrProtected", tt.sql, err)
			continue
		}
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != tt.code {
			t.Errorf("%s: ErrProtected does not carry the %s PgError: %v", tt.sql, tt.code, err)
		}
		var ie *IntegrityError
		if errors.As(err, &ie) {
			t.Errorf("%s: a refused delete is also an IntegrityError", tt.sql)
		}
	}
}

// TestFieldsComeFromTheConstraintName gives errors whose detail is in German,
// as from a server with lc_messages set to de_DE, and checks the fields are
// still found from the names migrations give constraints.
func TestFieldsComeFromTheConstraintName(t *testing.T) {
	t.Cleanup(func() { registry.Store(nil) })
	if err := Setup(App("errtest", Shelf{}, Box{}), catalogApp()); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		code, table, constraint string
		want                    []string
	}{
		{codeUniqueViolation, "errtest_box", schema.UniqueName("errtest_box", "code"), []string{"code"}},
		{codeUniqueViolation, "errtest_box", schema.UniqueTogetherName("errtest_box", []string{"shelf_id", "label"}), []string{"shelf", "label"}},
		{codeForeignKeyViolation, "errtest_box", schema.ForeignKeyName("errtest_box", "shelf_id"), []string{"shelf"}},
		{codeUniqueViolation, "catalog_product_tags", schema.UniqueTogetherName("catalog_product_tags", []string{"product_id", "tag_id"}), []string{"product_id", "tag_id"}},
		{codeForeignKeyViolation, "catalog_product_tags", schema.ForeignKeyName("catalog_product_tags", "tag_id"), []string{"tag_id"}},
	}
	for _, tt := range tests {
		pgErr := &pgconn.PgError{
			Code:           tt.code,
			TableName:      tt.table,
			ConstraintName: tt.constraint,
			Detail:         "Schlüssel »(x)=(1)« existiert bereits.",
		}
		wantIntegrity(t, translateError(pgErr), tt.code, tt.table, tt.want...)
	}
}

// TestFieldsOfMigratedTablesNeedNoDetail breaks the constraints of tables
// made by the real initial migration, then blanks each error's English
// detail before translating it again, so the fields can only come from the
// constraint names migrations gave.
func TestFieldsOfMigratedTablesNeedNoDetail(t *testing.T) {
	db := testDB(t)
	d := seed(t, db)
	ctx := context.Background()
	product := func(title, label string, category int64) func() error {
		return func() error {
			p := newProduct(title, label, category)
			return Save(ctx, db, &p)
		}
	}
	tests := []struct {
		name  string
		write func() error
		table string
		want  []string
	}{
		{"duplicate title", product("Desk Lamp", "z", d.lamps), "catalog_product", []string{"title"}},
		{"duplicate category and label", product("New", "a", d.lamps), "catalog_product", []string{"category", "label"}},
		{"missing category", product("Newer", "q", 999999), "catalog_product", []string{"category"}},
		{"missing tag", func() error {
			p, err := Objects[Product](db).Get(ctx, "title", "Stool")
			if err != nil {
				t.Fatal(err)
			}
			return p.Tags.Set(ctx, db, 999999)
		}, "catalog_product_tags", []string{"tag_id"}},
	}
	for _, tt := range tests {
		var first *IntegrityError
		if err := tt.write(); !errors.As(err, &first) {
			t.Errorf("%s: error = %v, want an IntegrityError", tt.name, err)
			continue
		}
		pgErr := *first.Err
		pgErr.Detail = ""
		var ie *IntegrityError
		if err := translateError(&pgErr); !errors.As(err, &ie) {
			t.Errorf("%s without detail: error = %v, want an IntegrityError", tt.name, err)
			continue
		}
		if ie.Table != tt.table || !reflect.DeepEqual(ie.Fields, tt.want) {
			t.Errorf("%s without detail: table %s fields %v; want %s fields %v", tt.name, ie.Table, ie.Fields, tt.table, tt.want)
		}
	}
}

// TestAForeignKeyErrorIsErrProtectedOnlyForADelete checks that a foreign key
// violation means a refused delete only when a DELETE reports it.
func TestAForeignKeyErrorIsErrProtectedOnlyForADelete(t *testing.T) {
	pgErr := &pgconn.PgError{Code: codeForeignKeyViolation, TableName: "errtest_box"}
	if err := translateDeleteError(pgErr); !errors.Is(err, ErrProtected) {
		t.Errorf("translateDeleteError(23503) = %v, want ErrProtected", err)
	}
	var ie *IntegrityError
	if err := translateError(pgErr); !errors.As(err, &ie) || errors.Is(err, ErrProtected) {
		t.Errorf("translateError(23503) = %v, want an IntegrityError and not ErrProtected", err)
	}
	unique := &pgconn.PgError{Code: codeUniqueViolation, TableName: "errtest_box"}
	if err := translateDeleteError(unique); !errors.As(err, &ie) {
		t.Errorf("translateDeleteError(23505) = %v, want an IntegrityError", err)
	}
}

func TestOtherErrorsPassThrough(t *testing.T) {
	pool := connect(t)
	_, err := pool.Exec(context.Background(), "SELEC 1")
	if got := translateError(err); got != err {
		t.Errorf("translateError(syntax error) = %v, want it unchanged", got)
	}
	if got := translateError(nil); got != nil {
		t.Errorf("translateError(nil) = %v", got)
	}
	plain := errors.New("plain")
	if got := translateError(plain); got != plain {
		t.Errorf("translateError(plain) = %v", got)
	}
}

func TestKeyColumns(t *testing.T) {
	tests := map[string][]string{
		"Key (title)=(Lamp) already exists.":                        {"title"},
		"Key (category_id, title)=(1, Lamp (blue)) already exists.": {"category_id", "title"},
		`Key ("order")=(1) already exists.`:                         {"order"},
		"Failing row contains (1, null).":                           nil,
		"Key (id)":                                                  nil,
	}
	for detail, want := range tests {
		if got := keyColumns(detail); !reflect.DeepEqual(got, want) {
			t.Errorf("keyColumns(%q) = %v, want %v", detail, got, want)
		}
	}
}
