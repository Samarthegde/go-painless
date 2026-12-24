package migrate_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Samarthegde/go-painless/migrate"
)

func TestDescribe(t *testing.T) {
	tests := []struct {
		op   migrate.Operation
		want string
	}{
		{migrate.CreateModel{Name: "Product"}, "Create model Product"},
		{migrate.DeleteModel{Name: "Product"}, "Delete model Product"},
		{migrate.RenameModel{OldName: "Item", NewName: "Product"}, "Rename model Item to Product"},
		{migrate.AlterModelTable{Name: "Product", Table: "products"}, "Rename table for Product to products"},
		{migrate.AlterModelTable{Name: "Product"}, "Rename table for Product to (default)"},
		{migrate.AddField{Model: "Product", Field: migrate.Field{Name: "title"}}, "Add field title to Product"},
		{migrate.RemoveField{Model: "Product", Name: "title"}, "Remove field title from Product"},
		{migrate.AlterField{Model: "Product", Field: migrate.Field{Name: "title"}}, "Alter field title on Product"},
		{migrate.RenameField{Model: "Product", OldName: "name", NewName: "title"}, "Rename field name on Product to title"},
		{migrate.AddIndex{Model: "Product", Index: migrate.Index{Name: "p_idx", Fields: []string{"category", "-created_at"}}},
			"Create index p_idx on field(s) category, -created_at of model Product"},
		{migrate.RemoveIndex{Model: "Product", Name: "p_idx"}, "Remove index p_idx from Product"},
		{migrate.AlterUniqueTogether{Model: "Product", UniqueTogether: [][]string{{"a", "b"}}},
			"Alter unique_together for Product (1 constraint(s))"},
		{migrate.RunSQL{SQL: "SELECT 1"}, "Raw SQL operation"},
		{migrate.RunGo{}, "Raw Go operation"},
	}
	for _, tt := range tests {
		if got := tt.op.Describe(); got != tt.want {
			t.Errorf("Describe() = %q, want %q", got, tt.want)
		}
	}
}

func noop(context.Context, pgx.Tx) error { return nil }

// registered returns the migration as Register stores it, with its app set.
func registered(t *testing.T, app string, before []migrate.Operation, m migrate.Migration) (*migrate.Migration, *migrate.State) {
	t.Helper()
	r := migrate.NewRegistry()
	r.Register(app, migrate.Migration{Name: "0001_initial", Operations: before})
	m.Dependencies = []migrate.Dep{{App: app, Name: "0001_initial"}}
	r.Register(app, m)
	g, err := r.Graph()
	if err != nil {
		t.Fatal(err)
	}
	s, err := g.State([]migrate.Dep{{App: app, Name: "0001_initial"}})
	if err != nil {
		t.Fatal(err)
	}
	return g.Migration(migrate.Dep{App: app, Name: m.Name}), s
}

func TestBackwardsStopsAtIrreversibleOperation(t *testing.T) {
	tests := []struct {
		op   migrate.Operation
		want string
	}{
		{migrate.RunSQL{SQL: "UPDATE shop_item SET title = upper(title)"}, "Operation RunSQL in shop.0003_x is not reversible"},
		{migrate.RunGo{Code: noop}, "Operation RunGo in shop.0003_x is not reversible"},
	}
	for _, tt := range tests {
		m, before := registered(t, "shop", baseOps(), migrate.Migration{
			Name: "0003_x",
			Operations: []migrate.Operation{
				migrate.AddField{Model: "Item", Field: migrate.Field{Name: "note", Type: migrate.Text, Null: true}},
				tt.op,
			},
		})
		_, err := m.Backwards(before)
		var irreversible *migrate.IrreversibleError
		if !errors.As(err, &irreversible) || err.Error() != tt.want {
			t.Errorf("Backwards error = %v, want %q", err, tt.want)
		}
	}
}

func TestBackwardsReversesOperations(t *testing.T) {
	reverseRan := false
	m, before := registered(t, "shop", baseOps(), migrate.Migration{
		Name: "0002_x",
		Operations: []migrate.Operation{
			migrate.AddField{Model: "Item", Field: migrate.Field{Name: "note", Type: migrate.Text, Null: true}},
			migrate.RunSQL{SQL: "  UPDATE shop_item SET note = 'x';\n", ReverseSQL: "UPDATE shop_item SET note = NULL;"},
			migrate.RunGo{Code: noop, ReverseCode: func(context.Context, pgx.Tx) error { reverseRan = true; return nil }},
		},
	})
	plans, err := m.Backwards(before)
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 3 {
		t.Fatalf("got %d operation plans, want 3", len(plans))
	}
	if _, ok := plans[0].Operation.(migrate.RunGo); !ok || plans[0].Steps[0].Code == nil {
		t.Errorf("first reverse step = %+v, want RunGo's reverse code", plans[0])
	}
	if err := plans[0].Steps[0].Code(context.Background(), nil); err != nil || !reverseRan {
		t.Errorf("reverse code: err %v, ran %v", err, reverseRan)
	}
	if got := plans[1].Steps[0].SQL; got != "UPDATE shop_item SET note = NULL" {
		t.Errorf("RunSQL reverse = %q", got)
	}
	if got := plans[2].Steps[0].SQL; got != `ALTER TABLE "shop_item" DROP COLUMN "note"` {
		t.Errorf("AddField reverse = %q", got)
	}

	forward, after, err := m.Forwards(before)
	if err != nil {
		t.Fatal(err)
	}
	if got := forward[1].Steps[0].SQL; got != "UPDATE shop_item SET note = 'x'" {
		t.Errorf("RunSQL forwards = %q, want it trimmed", got)
	}
	if step := forward[2].Steps[0]; step.Code == nil || step.SQL != "" {
		t.Errorf("RunGo forwards step = %+v, want code only", step)
	}
	if before.Model("shop", "Item").Field("note") != nil {
		t.Error("Forwards changed the state it was given")
	}
	if after.Model("shop", "Item").Field("note") == nil {
		t.Error("state after Forwards lacks the new field")
	}
}

func TestValuesAreNormalized(t *testing.T) {
	s := replay(t, "shop", append(baseOps(),
		migrate.AddField{Model: "Item", Field: migrate.Field{Name: "a", Type: migrate.BigInt, Default: 5}},
		migrate.AddField{Model: "Item", Field: migrate.Field{Name: "b", Type: migrate.Integer, Default: int32(-2)}},
		migrate.AddField{Model: "Item", Field: migrate.Field{Name: "c", Type: migrate.Real, Default: float32(0.5)}},
		migrate.AddField{Model: "Item", Field: migrate.Field{Name: "d", Type: migrate.Double, Default: 3}},
	)...)
	item := s.Model("shop", "Item")
	for name, want := range map[string]any{"a": int64(5), "b": int64(-2), "c": 0.5, "d": 3.0} {
		if got := item.Field(name).Default; got != want {
			t.Errorf("%s default = %#v, want %#v", name, got, want)
		}
	}
}
